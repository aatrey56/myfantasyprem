package mirror

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
)

// SettleAppTrades decides what became of the trades executed here while
// the league follows FPL Draft (docs/adr/0019), once a sync applied FPL
// Draft's rosters (Reset, then Apply). prior is every trade of the league
// as read before the sync (State holds only the open ones).
//
// A trade still waiting for a verdict (TradeExecutedInApp) or undone by an
// earlier sync is confirmed (TradeConfirmedInFPL) when FPL Draft has the
// same players moved: each team now holds every player the trade gave it,
// or FPL Draft lists a processed trade between the two teams with the same
// player sets. Otherwise a waiting trade is undone (TradeUndoneBySync),
// with a feed entry, unless FPL Draft lists that trade as accepted and not
// processed yet: it then waits for the next sync. A confirmed trade is
// final.
//
// The verdicts go to st.TradeFollow (saved with the State) and the
// returned changes (the notifications). It never fails: the sync is FPL
// Draft's either way.
func SettleAppTrades(st *league.State, prior []league.Trade, now time.Time) []league.Change {
	imported := map[string]bool{}
	for k, id := range st.Refs {
		if k.Entity == league.RefTrade && k.Provider == Provider {
			imported[id] = true
		}
	}
	// FPL Draft's trades: the ones read before the sync and the ones it
	// added or closed (State's copy wins).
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
	var changes []league.Change
	for _, tr := range prior {
		if tr.Status != league.TradeProcessed || imported[tr.ID] {
			continue
		}
		if tr.FollowState != league.TradeExecutedInApp && tr.FollowState != league.TradeUndoneBySync {
			continue
		}
		verdict := tr.FollowState
		switch {
		case inPlace(st.Game, tr) || mirrored(fpl, tr, func(s string) bool { return s == league.TradeProcessed }):
			verdict = league.TradeConfirmedInFPL
		case tr.FollowState == league.TradeUndoneBySync:
		case mirrored(fpl, tr, league.TradeOpen):
			// Accepted on FPL Draft, not processed yet: wait.
		default:
			verdict = league.TradeUndoneBySync
			st.NewTxns = append(st.NewTxns, league.Txn{
				ID: ids.New("txn"), Kind: league.TxnTrade, Gameweek: min(max(tr.EffectiveGW, 1), 38), OccurredAt: now,
				TradeID: tr.ID, Status: tr.Status, OfferingTeamID: tr.OfferingTeamID, ReceivingTeamID: tr.ReceivingTeamID,
				Offered: slices.Clone(tr.Offered), Requested: slices.Clone(tr.Requested), FollowState: league.TradeUndoneBySync,
			})
			changes = append(changes, league.Change{LeagueID: st.League.ID, Kind: league.ChangeTrade, TradeID: tr.ID})
		}
		if verdict != tr.FollowState {
			if st.TradeFollow == nil {
				st.TradeFollow = map[string]string{}
			}
			st.TradeFollow[tr.ID] = verdict
		}
	}
	return changes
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

// mirrored reports whether FPL Draft lists a trade, in a status that
// matches, moving the same players between the same two teams (either
// team offering).
func mirrored(fpl []league.Trade, tr league.Trade, status func(string) bool) bool {
	for _, x := range fpl {
		if !status(x.Status) {
			continue
		}
		if x.OfferingTeamID == tr.OfferingTeamID && x.ReceivingTeamID == tr.ReceivingTeamID &&
			sameSet(x.Offered, tr.Offered) && sameSet(x.Requested, tr.Requested) {
			return true
		}
		if x.OfferingTeamID == tr.ReceivingTeamID && x.ReceivingTeamID == tr.OfferingTeamID &&
			sameSet(x.Offered, tr.Requested) && sameSet(x.Requested, tr.Offered) {
			return true
		}
	}
	return false
}

// settleAppTrades runs SettleAppTrades for a sync: a panic is logged and
// leaves the verdicts as they were, never failing the sync.
func (s *Service) settleAppTrades(ctx context.Context, st *league.State, prior []league.Trade, now time.Time) (out []league.Change) {
	if len(prior) == 0 {
		return nil
	}
	txns, follow := len(st.NewTxns), maps.Clone(st.TradeFollow)
	defer func() {
		if r := recover(); r != nil {
			st.NewTxns, st.TradeFollow, out = st.NewTxns[:txns], follow, nil
			s.log().ErrorContext(ctx, "re-sync: trades made here not checked", "league", st.League.ID, "panic", r)
		}
	}()
	return SettleAppTrades(st, prior, now)
}
