package mirror_test

import (
	"slices"
	"testing"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/leaguetest"
	"github.com/aatrey56/myfantasyprem/server/internal/mirror"
	"github.com/aatrey56/myfantasyprem/server/internal/scoring"
	"github.com/aatrey56/myfantasyprem/server/internal/trades"
)

// The in-app trades trial (docs/adr/0019) against a re-sync: a trade made
// and executed here that FPL Draft does not have is undone (FPL's rosters
// come back, the trade is marked undone_by_sync, the feed says so once and
// its two managers hear it), one whose players FPL Draft has where the
// trade put them is confirmed_in_fpl, an open offer stays open, and a
// second re-sync changes none of it.
func TestResyncSettlesTradesMadeHere(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		owner, imported, _ := importReal(t, e)
		l := imported.League
		lid := l.ID
		m1, m2 := claimSeat(t, e, l, 1), claimSeat(t, e, l, 2)
		t1, t2 := l.Teams[1].ID, l.Teams[2].ID
		w, err := league.SeasonWorld(ctx, e.stats)
		if err != nil {
			t.Fatal(err)
		}
		on := true
		if _, err := league.NewService(e.leagues, e.now).Update(ctx, owner, lid, nil, league.SettingsInput{TradesInApp: &on}); err != nil {
			t.Fatal(err)
		}
		notes := &leaguetest.Notes{}
		ts := trades.New(e.leagues, e.stats, e.now, notes)
		gw := w.UpcomingGW(e.now())
		fplRosters := rosterKeys(e.state(t, lid))
		pos := func(id string) scoring.Position { return w.Players[id].Position }
		var used []string
		pair := func(skip int) (string, string) {
			give := imported.Game.RosterAt(t1, gw)[skip]
			for _, p := range imported.Game.RosterAt(t2, gw) {
				if pos(p) == pos(give) && !slices.Contains(used, p) {
					used = append(used, p)
					return give, p
				}
			}
			t.Fatal("no pair")
			return "", ""
		}
		execute := func(offered, requested string) league.Trade {
			t.Helper()
			_, tr, err := ts.Propose(ctx, m1, lid, t2, []string{offered}, []string{requested}, "")
			if err != nil {
				t.Fatalf("propose: %v", err)
			}
			if _, tr, err = ts.Accept(ctx, m2, lid, tr.ID); err != nil {
				t.Fatalf("accept: %v", err)
			}
			if tr.Status == league.TradeInReview {
				if _, tr, err = ts.Review(ctx, owner, lid, tr.ID, trades.DecisionApprove, ""); err != nil {
					t.Fatalf("approve: %v", err)
				}
			}
			if tr.Status != league.TradeProcessed || tr.FollowState != league.TradeExecutedInApp {
				t.Fatalf("executed = %+v", tr)
			}
			return tr
		}

		p1, q1 := pair(1)
		undone := execute(p1, q1)
		if st := e.state(t, lid); !st.Game.Holds(t2, p1) || !st.Game.Holds(t1, q1) {
			t.Fatal("the trade did not move the players here")
		}
		// A trade made here and in FPL Draft: its players are where FPL
		// has them (stored as the trade service leaves an executed one).
		p2, q2 := pair(3)
		confirmed := league.Trade{
			ID: ids.New("trd"), OfferingTeamID: t2, ReceivingTeamID: t1, Offered: []string{p2}, Requested: []string{q2},
			Status: league.TradeProcessed, CreatedAt: e.now(), ExpiresAt: e.now(), EffectiveGW: gw,
			Votes: map[string]string{}, FollowState: league.TradeExecutedInApp,
		}
		confirmed.ProcessedAt = &confirmed.CreatedAt
		err = e.leagues.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, lid)
			if err != nil {
				return err
			}
			st.Trades = append(st.Trades, confirmed)
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}
		// An open offer.
		p3, q3 := pair(5)
		_, open, err := ts.Propose(ctx, m1, lid, t2, []string{p3}, []string{q3}, "")
		if err != nil {
			t.Fatal(err)
		}

		notes.Changes = nil
		e.svc.Notify = notes
		*e.clock = e.clock.Add(time.Minute)
		if err := e.svc.Resync(ctx, lid); err != nil {
			t.Fatal(err)
		}
		after := e.state(t, lid)
		if !slices.Equal(rosterKeys(after), fplRosters) {
			t.Error("rosters differ from FPL's")
		}
		check := func(when string) {
			t.Helper()
			for id, want := range map[string]string{undone.ID: league.TradeUndoneBySync, confirmed.ID: league.TradeConfirmedInFPL} {
				if tr, err := e.leagues.Trade(ctx, lid, id); err != nil || tr == nil || tr.FollowState != want || tr.Status != league.TradeProcessed {
					t.Errorf("%s: trade %s = %+v %v, want %s", when, id, tr, err, want)
				}
			}
			if tr := e.state(t, lid).Trade(open.ID); tr == nil || tr.Status != league.TradeOffered {
				t.Errorf("%s: open offer = %+v", when, tr)
			}
			txns, err := e.leagues.Transactions(ctx, lid)
			if err != nil {
				t.Fatal(err)
			}
			var states []string
			for _, x := range txns {
				if x.TradeID == undone.ID {
					states = append(states, x.FollowState)
				}
			}
			slices.Sort(states)
			if !slices.Equal(states, []string{league.TradeExecutedInApp, league.TradeUndoneBySync}) {
				t.Errorf("%s: feed entries of the undone trade = %v", when, states)
			}
		}
		check("after the re-sync")
		var traded []string
		for _, c := range notes.Changes {
			if c.Kind == league.ChangeTrade {
				traded = append(traded, c.TradeID)
			}
		}
		if !slices.Equal(traded, []string{undone.ID}) {
			t.Errorf("trade changes = %v", traded)
		}

		// Idempotent.
		notes.Changes = nil
		*e.clock = e.clock.Add(time.Minute)
		if err := e.svc.Resync(ctx, lid); err != nil {
			t.Fatal(err)
		}
		check("after a second re-sync")
		for _, c := range notes.Changes {
			if c.Kind == league.ChangeTrade {
				t.Errorf("second re-sync announced trade %s", c.TradeID)
			}
		}
	})
}

// SettleAppTrades compares player sets per team: order does not matter, a
// trade FPL Draft lists as processed with the teams the other way round
// confirms it, one FPL Draft has accepted and not processed keeps it
// waiting, an undone trade is only ever confirmed later, and a trade not
// made here (or confirmed) is left alone.
func TestSettleAppTrades(t *testing.T) {
	const a, b = "tm_a", "tm_b"
	st := &league.State{
		League: &league.League{ID: "lg_x"},
		Game: &league.Game{Rosters: []league.RosterSlot{
			{TeamID: a, PlayerID: "p1", FromGW: 1}, {TeamID: a, PlayerID: "p2", FromGW: 1},
			{TeamID: b, PlayerID: "q1", FromGW: 1}, {TeamID: b, PlayerID: "q2", FromGW: 1},
			{TeamID: b, PlayerID: "p3", FromGW: 1}, {TeamID: a, PlayerID: "q3", FromGW: 1},
		}},
		Refs: map[league.RefKey]string{},
	}
	fpl := func(id, status, from, to string, offered, requested []string) league.Trade {
		st.Refs[league.RefKey{Entity: league.RefTrade, Provider: mirror.Provider, ExternalID: id}] = id
		return league.Trade{ID: id, Status: status, OfferingTeamID: from, ReceivingTeamID: to, Offered: offered, Requested: requested}
	}
	app := func(id, state, from, to string, offered, requested []string) league.Trade {
		return league.Trade{ID: id, Status: league.TradeProcessed, FollowState: state, OfferingTeamID: from, ReceivingTeamID: to,
			Offered: offered, Requested: requested, EffectiveGW: 9}
	}
	prior := []league.Trade{
		// In place (two for two, listed in another order): confirmed.
		app("trd_inplace", league.TradeExecutedInApp, b, a, []string{"q3", "p1"}, []string{"p3", "q2"}),
		// FPL processed it, the other team offering: confirmed.
		app("trd_mirrored", league.TradeExecutedInApp, a, b, []string{"p9"}, []string{"q9"}),
		fpl("trd_fpl1", league.TradeProcessed, b, a, []string{"q9"}, []string{"p9"}),
		// FPL accepted it, not processed: waits.
		app("trd_waiting", league.TradeExecutedInApp, a, b, []string{"p8"}, []string{"q8"}),
		fpl("trd_fpl2", league.TradeInReview, a, b, []string{"p8"}, []string{"q8"}),
		// Not in FPL: undone; already undone: stays, nothing new.
		app("trd_undone", league.TradeExecutedInApp, a, b, []string{"p1"}, []string{"q1"}),
		app("trd_was_undone", league.TradeUndoneBySync, a, b, []string{"p2"}, []string{"q2"}),
		// Not ours to settle.
		app("trd_native", "", a, b, []string{"p1"}, []string{"q1"}),
		app("trd_confirmed", league.TradeConfirmedInFPL, a, b, []string{"p1"}, []string{"q1"}),
	}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	changes := mirror.SettleAppTrades(st, prior, now)
	want := map[string]string{
		"trd_inplace": league.TradeConfirmedInFPL, "trd_mirrored": league.TradeConfirmedInFPL, "trd_undone": league.TradeUndoneBySync,
	}
	if len(st.TradeFollow) != len(want) {
		t.Errorf("verdicts = %v", st.TradeFollow)
	}
	for id, s := range want {
		if st.TradeFollow[id] != s {
			t.Errorf("%s = %q, want %q", id, st.TradeFollow[id], s)
		}
	}
	if len(changes) != 1 || changes[0].TradeID != "trd_undone" || changes[0].Kind != league.ChangeTrade {
		t.Errorf("changes = %+v", changes)
	}
	if len(st.NewTxns) != 1 || st.NewTxns[0].TradeID != "trd_undone" || st.NewTxns[0].FollowState != league.TradeUndoneBySync ||
		!st.NewTxns[0].OccurredAt.Equal(now) || st.NewTxns[0].Gameweek != 9 {
		t.Errorf("feed = %+v", st.NewTxns)
	}
}
