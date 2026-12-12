package mirror

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/notifications"
)

// SettleAppMoves decides what became of the waiver claims won and the
// free-agent moves made here while the league follows FPL Draft
// (docs/adr/0019), once a sync applied FPL Draft's rosters (Reset, then
// Apply). prior is the league's feed as read before the sync, in the
// sync's transaction: the moves are its entries marked TradeExecutedInApp.
//
// A move is confirmed when its team now holds the player it brought in and
// no longer holds the one it let go: FPL Draft shows the same result, and
// its own entry for it stays while ours goes with the moves made here
// (State.DropLocalMoves). Otherwise it is undone: a feed entry of the same
// move marked TradeUndoneBySync, at now, which the sync's notice lists
// (notifyUndoneMoves). Each move is settled once: the sync that settles it
// drops its entry. It returns the entries it added.
func SettleAppMoves(st *league.State, prior []league.Txn, now time.Time) []league.Txn {
	named := map[string]bool{}
	for k, id := range st.Refs {
		if k.Entity == league.RefTransaction {
			named[id] = true
		}
	}
	var out []league.Txn
	for _, x := range prior {
		if named[x.ID] || x.FollowState != league.TradeExecutedInApp || !x.Approved ||
			(x.Kind != league.TxnWaiver && x.Kind != league.TxnFreeAgent) || x.PlayerIn == "" {
			continue
		}
		if st.Game.Holds(x.TeamID, x.PlayerIn) && (x.PlayerOut == "" || !st.Game.Holds(x.TeamID, x.PlayerOut)) {
			continue
		}
		u := league.Txn{ID: ids.New("txn"), Kind: x.Kind, Gameweek: x.Gameweek, OccurredAt: now, TeamID: x.TeamID,
			PlayerIn: x.PlayerIn, PlayerOut: x.PlayerOut, Approved: true, Priority: x.Priority,
			FollowState: league.TradeUndoneBySync}
		out = append(out, u)
		st.NewTxns = append(st.NewTxns, u)
	}
	return out
}

// ReplacedLineups lists, per team, the gameweek whose lineup saved here
// FPL Draft's lineup replaced in this sync: the newest gameweek FPL's
// lineups cover for the team, when the lineup in force for it before the
// sync (before) was saved here since the league started following FPL
// Draft (not stamped with that gameweek's deadline, as FPL's are) and
// differs from FPL's (the starting XI or the bench order).
func ReplacedLineups(before []league.Lineup, st *league.State, p *Plan, w *league.World, since *time.Time) map[string]int {
	team := Seats(st)
	newest := map[string]int{}
	for _, lu := range p.Lineups {
		newest[team[lu.Seat]] = max(newest[team[lu.Seat]], lu.Gameweek)
	}
	prev := &league.Game{Lineups: before}
	out := map[string]int{}
	for id, gw := range newest {
		b, ok := prev.LineupAt(id, gw)
		if !ok || len(b.Slots) != 15 || (since != nil && b.UpdatedAt.Before(*since)) {
			continue
		}
		if g, ok := w.Gameweeks[b.FromGW]; ok && b.UpdatedAt.Equal(g.DeadlineAt) {
			continue // FPL Draft's own
		}
		a, ok := st.Game.LineupAt(id, gw)
		if !ok || len(a.Slots) != 15 || sameLineup(a.Slots, b.Slots) {
			continue
		}
		out[id] = gw
	}
	return out
}

// sameLineup reports whether two lineups start the same XI with the same
// bench order.
func sameLineup(a, b []string) bool {
	return sameSet(a[:11], b[:11]) && slices.Equal(a[11:], b[11:])
}

// settleAppMoves runs SettleAppMoves for a sync: a panic is logged and
// leaves the feed as it was, never failing the sync.
func (s *Service) settleAppMoves(ctx context.Context, st *league.State, prior []league.Txn, now time.Time) {
	if len(prior) == 0 {
		return
	}
	n := len(st.NewTxns)
	defer func() {
		if r := recover(); r != nil {
			st.NewTxns = st.NewTxns[:n]
			s.log().ErrorContext(ctx, "re-sync: moves made here not checked", "league", st.League.ID, "panic", r)
		}
	}()
	SettleAppMoves(st, prior, now)
}

// replacedLineups runs ReplacedLineups for a sync: a panic is logged and
// sends no lineup notice, never failing the sync. Only a sync of a league
// that follows FPL Draft sends them.
func (s *Service) replacedLineups(ctx context.Context, before []league.Lineup, st *league.State, p *Plan, w *league.World, since *time.Time) (out map[string]int) {
	if !st.League.FollowsFPL() {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			out = nil
			s.log().ErrorContext(ctx, "re-sync: lineups made here not checked", "league", st.League.ID, "panic", r)
		}
	}()
	return ReplacedLineups(before, st, p, w, since)
}

// notifyUndoneMoves sends each manager one notice per sync listing their
// waiver and free-agent moves that sync undid (the feed entries marked
// TradeUndoneBySync in the last notifyWithin), and the lineup notices of
// this sync. A notice's key sends it once, so a later sync sends any an
// earlier one failed to send or died before sending; it never fails.
func (s *Service) notifyUndoneMoves(ctx context.Context, leagueID string, lineups map[string]int, now time.Time) {
	if s.Alert == nil {
		return
	}
	txns, err := s.Leagues.Transactions(ctx, leagueID)
	if err != nil {
		s.log().WarnContext(ctx, "moves made here: notices not sent", "league", leagueID, "err", err)
		return
	}
	type batch struct {
		team string
		at   time.Time
	}
	groups := map[batch][]league.Txn{}
	for _, x := range txns {
		if x.FollowState == league.TradeUndoneBySync && x.Kind != league.TxnTrade && now.Sub(x.OccurredAt) < notifyWithin {
			k := batch{x.TeamID, x.OccurredAt}
			groups[k] = append(groups[k], x)
		}
	}
	if len(groups) == 0 && len(lineups) == 0 {
		return
	}
	l, err := s.Leagues.Get(ctx, leagueID)
	if err != nil || l == nil {
		s.log().WarnContext(ctx, "moves made here: notices not sent", "league", leagueID, "err", err)
		return
	}
	name := func(string) string { return "a player" }
	if w, err := league.SeasonWorld(ctx, s.Stats); err == nil {
		name = func(id string) string {
			if p, ok := w.Players[id]; ok && p.DisplayName != "" {
				return p.DisplayName
			}
			return "a player"
		}
	}
	keys := make([]batch, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b batch) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.team, b.team)) })
	var ns []notifications.Notification
	for _, k := range keys {
		ns = append(ns, notifications.MovesUndoneEvent(l, k.team, groups[k], name)...)
	}
	teams := make([]string, 0, len(lineups))
	for id := range lineups {
		teams = append(teams, id)
	}
	slices.Sort(teams)
	for _, id := range teams {
		ns = append(ns, notifications.LineupReplacedEvent(l, id, lineups[id])...)
	}
	if len(ns) == 0 {
		return
	}
	if _, err := s.Alert.Send(ctx, ns...); err != nil {
		s.log().WarnContext(ctx, "moves made here: notices not sent", "league", leagueID, "err", err)
	}
}
