package mirror

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/notifications"
)

// SettleAppTrades decides what became of the trades executed here while
// the league follows FPL Draft (docs/adr/0019), once a sync applied FPL
// Draft's rosters (Reset, then Apply). prior is every trade of the league
// as read before the sync, in the sync's transaction (State holds only the
// open ones); w dates FPL's processed trades (nil: their stored times).
//
// A trade still waiting for a verdict (TradeExecutedInApp) or undone by an
// earlier sync is confirmed (TradeConfirmedInFPL) when FPL Draft lists a
// processed trade between the two teams with the same player sets (either
// team offering), processed at or after the trade was made here and not
// already the confirmation of another (ConfirmedBy: each FPL trade confirms
// one, the oldest trade made here first); or, without one, when each team
// now holds every player the trade gave it. Otherwise a waiting trade is
// undone (TradeUndoneBySync), with a feed entry, unless FPL Draft lists
// that trade as accepted and not processed yet: it then waits for the next
// sync. A confirmed trade is final. In a league that follows FPL Draft, a
// trade still open here that FPL Draft processed since it was accepted
// (offered, for an offer) is processed here, confirmed by that FPL trade
// (the same teams, players and directions).
//
// The verdicts go to st.TradeFollow (saved with the State); the notices
// are sent from what is stored (notifySettled). It never fails: the sync
// is FPL Draft's either way.
func SettleAppTrades(st *league.State, prior []league.Trade, w *league.World, now time.Time) {
	imported := map[string]bool{}
	for k, id := range st.Refs {
		if k.Entity == league.RefTrade && k.Provider == Provider {
			imported[id] = true
		}
	}
	// FPL Draft's trades: the ones read before the sync and the ones it
	// added or closed (State's copy wins), without the ones that already
	// confirmed a trade made here.
	used := league.ConfirmedTwins(prior)
	var fpl []league.Trade
	seen := map[string]bool{}
	for _, tr := range st.Trades {
		if imported[tr.ID] {
			fpl = append(fpl, tr)
			seen[tr.ID] = true
		}
	}
	for _, tr := range prior {
		if imported[tr.ID] && !seen[tr.ID] {
			fpl = append(fpl, tr)
		}
	}
	fpl = slices.DeleteFunc(fpl, func(x league.Trade) bool { return used[x.ID] })
	at := map[string]time.Time{}
	for _, x := range fpl {
		at[x.ID] = fplProcessedAt(x, w, now)
	}
	slices.SortStableFunc(fpl, func(a, b league.Trade) int { return cmp.Or(at[a.ID].Compare(at[b.ID]), cmp.Compare(a.ID, b.ID)) })

	var mine []league.Trade
	for _, tr := range prior {
		if tr.Status == league.TradeProcessed && !imported[tr.ID] &&
			(tr.FollowState == league.TradeExecutedInApp || tr.FollowState == league.TradeUndoneBySync) {
			mine = append(mine, tr)
		}
	}
	slices.SortStableFunc(mine, func(a, b league.Trade) int { return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID)) })
	for _, tr := range mine {
		mk := league.FollowMark{}
		processed := func(x league.Trade) bool {
			return x.Status == league.TradeProcessed && !used[x.ID] && !at[x.ID].Before(tr.CreatedAt)
		}
		if i := slices.IndexFunc(fpl, func(x league.Trade) bool { return processed(x) && sameTrade(x, tr) }); i >= 0 {
			used[fpl[i].ID] = true
			mk = league.FollowMark{State: league.TradeConfirmedInFPL, ConfirmedBy: fpl[i].ID}
		} else if inPlace(st.Game, tr) {
			mk.State = league.TradeConfirmedInFPL
		} else if tr.FollowState == league.TradeExecutedInApp &&
			!slices.ContainsFunc(fpl, func(x league.Trade) bool { return league.TradeOpen(x.Status) && sameTrade(x, tr) }) {
			// Not accepted on FPL Draft either (then it waits): undone.
			mk.State = league.TradeUndoneBySync
			st.NewTxns = append(st.NewTxns, league.Txn{
				ID: ids.New("txn"), Kind: league.TxnTrade, Gameweek: min(max(tr.EffectiveGW, 1), 38), OccurredAt: now,
				TradeID: tr.ID, Status: tr.Status, OfferingTeamID: tr.OfferingTeamID, ReceivingTeamID: tr.ReceivingTeamID,
				Offered: slices.Clone(tr.Offered), Requested: slices.Clone(tr.Requested), FollowState: league.TradeUndoneBySync,
			})
		}
		if mk.State != "" {
			if st.TradeFollow == nil {
				st.TradeFollow = map[string]league.FollowMark{}
			}
			st.TradeFollow[tr.ID] = mk
		}
	}
	if !st.League.FollowsFPL() {
		return
	}
	// A trade still open here (an offer, or accepted and waiting or in
	// review) that FPL Draft processed since: processed here as confirmed
	// by it, the players already where FPL Draft put them.
	for i := range st.Trades {
		tr := &st.Trades[i]
		if imported[tr.ID] || !league.TradeOpen(tr.Status) {
			continue
		}
		since := tr.CreatedAt
		if tr.RespondedAt != nil {
			since = *tr.RespondedAt
		}
		j := slices.IndexFunc(fpl, func(x league.Trade) bool {
			return x.Status == league.TradeProcessed && !used[x.ID] && !at[x.ID].Before(since) &&
				x.OfferingTeamID == tr.OfferingTeamID && x.ReceivingTeamID == tr.ReceivingTeamID &&
				sameSet(x.Offered, tr.Offered) && sameSet(x.Requested, tr.Requested)
		})
		if j < 0 {
			continue
		}
		x := fpl[j]
		used[x.ID] = true
		processed := now
		tr.Status, tr.ProcessedAt, tr.EffectiveGW = league.TradeProcessed, &processed, min(max(x.EffectiveGW, 1), 38)
		tr.FollowState, tr.ConfirmedBy = league.TradeConfirmedInFPL, x.ID
		if st.TradeFollow == nil {
			st.TradeFollow = map[string]league.FollowMark{}
		}
		st.TradeFollow[tr.ID] = league.FollowMark{State: league.TradeConfirmedInFPL, ConfirmedBy: x.ID}
		st.NewTxns = append(st.NewTxns, league.Txn{
			ID: ids.New("txn"), Kind: league.TxnTrade, Gameweek: tr.EffectiveGW, OccurredAt: now,
			TradeID: tr.ID, Status: tr.Status, OfferingTeamID: tr.OfferingTeamID, ReceivingTeamID: tr.ReceivingTeamID,
			Offered: slices.Clone(tr.Offered), Requested: slices.Clone(tr.Requested), FollowState: league.TradeConfirmedInFPL,
		})
	}
}

// fplProcessedAt is when FPL Draft processed one of its trades: at the
// waiver deadline after its acceptance (processedAt) with the season's
// calendar, else its stored time.
func fplProcessedAt(x league.Trade, w *league.World, now time.Time) time.Time {
	if w != nil && x.Status == league.TradeProcessed {
		return processedAt(x, w, now)
	}
	if x.ProcessedAt != nil {
		return *x.ProcessedAt
	}
	if x.RespondedAt != nil {
		return *x.RespondedAt
	}
	return x.CreatedAt
}

// inPlace reports whether each team holds every player the trade gave it.
func inPlace(g *league.Game, tr league.Trade) bool {
	if g == nil || len(tr.Offered) == 0 || len(tr.Requested) == 0 {
		return false
	}
	for _, p := range tr.Offered {
		if !g.Holds(tr.ReceivingTeamID, p) {
			return false
		}
	}
	for _, p := range tr.Requested {
		if !g.Holds(tr.OfferingTeamID, p) {
			return false
		}
	}
	return true
}

// sameTrade reports whether two trades move the same players between the
// same two teams (either team offering).
func sameTrade(x, tr league.Trade) bool {
	return (x.OfferingTeamID == tr.OfferingTeamID && x.ReceivingTeamID == tr.ReceivingTeamID &&
		sameSet(x.Offered, tr.Offered) && sameSet(x.Requested, tr.Requested)) ||
		(x.OfferingTeamID == tr.ReceivingTeamID && x.ReceivingTeamID == tr.OfferingTeamID &&
			sameSet(x.Offered, tr.Requested) && sameSet(x.Requested, tr.Offered))
}

// settleAppTrades runs SettleAppTrades for a sync: a panic is logged and
// leaves the verdicts as they were, never failing the sync.
func (s *Service) settleAppTrades(ctx context.Context, st *league.State, prior []league.Trade, w *league.World, now time.Time) {
	if len(prior) == 0 {
		return
	}
	txns, follow, open := len(st.NewTxns), maps.Clone(st.TradeFollow), slices.Clone(st.Trades)
	defer func() {
		if r := recover(); r != nil {
			st.NewTxns, st.TradeFollow, st.Trades = st.NewTxns[:txns], follow, open
			s.log().ErrorContext(ctx, "re-sync: trades made here not checked", "league", st.League.ID, "panic", r)
		}
	}()
	SettleAppTrades(st, prior, w, now)
}

// notifySettled sends the notices of the stored verdicts on the trades
// made here that have not gone out (Trade.FollowNotified), then records
// them: a sync sends its own right after committing them, and any an
// earlier sync failed to send or died before sending. Each notice's key
// (per trade and verdict) sends it once.
func (s *Service) notifySettled(ctx context.Context, leagueID string) {
	trades, err := s.Leagues.Trades(ctx, leagueID)
	if err != nil {
		s.log().WarnContext(ctx, "trades made here: notices not sent", "league", leagueID, "err", err)
		return
	}
	var due []league.Trade
	for _, tr := range trades {
		if tr.FollowState == league.TradeUndoneBySync && tr.FollowNotified != tr.FollowState {
			due = append(due, tr)
		}
	}
	if len(due) == 0 {
		return
	}
	l, err := s.Leagues.Get(ctx, leagueID)
	if err != nil || l == nil {
		s.log().WarnContext(ctx, "trades made here: notices not sent", "league", leagueID, "err", err)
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
	sent := map[string]league.FollowMark{}
	var changes []league.Change
	for _, tr := range due {
		if s.Alert != nil {
			if _, err := s.Alert.Send(ctx, notifications.TradeFollowEvents(l, tr, name)...); err != nil {
				s.log().WarnContext(ctx, "trades made here: notice not sent", "league", leagueID, "trade", tr.ID, "err", err)
				continue
			}
		}
		sent[tr.ID] = league.FollowMark{Notified: tr.FollowState}
		changes = append(changes, league.Change{LeagueID: leagueID, Kind: league.ChangeTrade, TradeID: tr.ID})
	}
	if s.Notify != nil && len(changes) > 0 {
		s.Notify.Notify(ctx, changes...)
	}
	if len(sent) == 0 {
		return
	}
	err = s.Leagues.Tx(ctx, func(tx league.Tx) error {
		st, err := tx.LoadState(ctx, leagueID)
		if err != nil || st == nil {
			return err
		}
		// Add the delivery marks to the marks already loaded; never drop a
		// trade's stored verdict or twin.
		if st.TradeFollow == nil {
			st.TradeFollow = map[string]league.FollowMark{}
		}
		for id, mk := range sent {
			cur := st.TradeFollow[id]
			cur.Notified = mk.Notified
			st.TradeFollow[id] = cur
		}
		return tx.SaveState(ctx, st)
	})
	if err != nil {
		s.log().WarnContext(ctx, "trades made here: notices not recorded", "league", leagueID, "err", err)
	}
}
