package mirror_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/leaguetest"
	"github.com/aatrey56/myfantasyprem/server/internal/mirror"
	"github.com/aatrey56/myfantasyprem/server/internal/notifications"
	"github.com/aatrey56/myfantasyprem/server/internal/trades"
)

// trial is the real league imported (it follows FPL Draft, so its trades
// are made here, docs/adr/0019), seats 1 and 2 claimed.
type trial struct {
	lid, owner, m1, m2, t1, t2 string
	imported                   *league.State
	ts                         *trades.Service
	used                       []string
}

func newTrial(t *testing.T, e *env) *trial {
	t.Helper()
	owner, imported, _ := importReal(t, e)
	l := imported.League
	return &trial{lid: l.ID, owner: owner, m1: claimSeat(t, e, l, 1), m2: claimSeat(t, e, l, 2), t1: l.Teams[1].ID, t2: l.Teams[2].ID,
		imported: imported, ts: trades.New(e.leagues, e.stats, e.now, &leaguetest.Notes{})}
}

// pair picks the team-1 player at skip and a team-2 player of his position
// not picked before.
func (tr *trial) pair(t *testing.T, e *env, skip int) (string, string) {
	t.Helper()
	w, err := league.SeasonWorld(ctx, e.stats)
	if err != nil {
		t.Fatal(err)
	}
	gw := w.UpcomingGW(e.now())
	give := tr.imported.Game.RosterAt(tr.t1, gw)[skip]
	for _, p := range tr.imported.Game.RosterAt(tr.t2, gw) {
		if w.Players[p].Position == w.Players[give].Position && !slices.Contains(tr.used, p) {
			tr.used = append(tr.used, p)
			return give, p
		}
	}
	t.Fatal("no pair")
	return "", ""
}

// execute makes a trade here, team 1 offering, through to processed.
func (tr *trial) execute(t *testing.T, offered, requested string) league.Trade {
	t.Helper()
	_, x, err := tr.ts.Propose(ctx, tr.m1, tr.lid, tr.t2, []string{offered}, []string{requested}, "")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if _, x, err = tr.ts.Accept(ctx, tr.m2, tr.lid, x.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if x.Status == league.TradeInReview {
		if _, x, err = tr.ts.Review(ctx, tr.owner, tr.lid, x.ID, trades.DecisionApprove, ""); err != nil {
			t.Fatalf("approve: %v", err)
		}
	}
	if x.Status != league.TradeProcessed || x.FollowState != league.TradeExecutedInApp {
		t.Fatalf("executed = %+v", x)
	}
	return x
}

// Trades in the app (docs/adr/0019) against a re-sync: a trade made
// and executed here that FPL Draft does not have is undone (FPL's rosters
// come back, the trade is marked undone_by_sync, the feed says so once and
// its two managers hear it), one whose players FPL Draft has where the
// trade put them is confirmed_in_fpl, an open offer stays open, and a
// second re-sync changes none of it.
func TestResyncSettlesTradesMadeHere(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		tl := newTrial(t, e)
		lid, t1, t2, ts := tl.lid, tl.t1, tl.t2, tl.ts
		w, err := league.SeasonWorld(ctx, e.stats)
		if err != nil {
			t.Fatal(err)
		}
		notes := &leaguetest.Notes{}
		gw := w.UpcomingGW(e.now())
		fplRosters := rosterKeys(e.state(t, lid))
		pair := func(skip int) (string, string) { return tl.pair(t, e, skip) }
		execute := func(offered, requested string) league.Trade { return tl.execute(t, offered, requested) }
		m1 := tl.m1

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
	mirror.SettleAppTrades(st, prior, nil, now)
	want := map[string]league.FollowMark{
		"trd_inplace":  {State: league.TradeConfirmedInFPL},
		"trd_mirrored": {State: league.TradeConfirmedInFPL, ConfirmedBy: "trd_fpl1"},
		"trd_undone":   {State: league.TradeUndoneBySync},
	}
	if !maps.Equal(st.TradeFollow, want) {
		t.Errorf("verdicts = %+v, want %+v", st.TradeFollow, want)
	}
	if len(st.NewTxns) != 1 || st.NewTxns[0].TradeID != "trd_undone" || st.NewTxns[0].FollowState != league.TradeUndoneBySync ||
		!st.NewTxns[0].OccurredAt.Equal(now) || st.NewTxns[0].Gameweek != 9 {
		t.Errorf("feed = %+v", st.NewTxns)
	}
}

// An FPL Draft trade confirms a trade made here only if FPL processed it at
// or after the trade was made here, and confirms one trade only. FPL Draft:
// p1 for q1 on day 1, back on day 2, again on day 6, back on day 7 (a ends
// with p1, b with q1). Here: the same swap on day 3 (X), back on day 4 (Y),
// again on day 5 (Z), and again on day 8 (H), only here. X takes day 6's,
// Y day 7's; Z finds day 6's taken and day 1's too old; H only day 1's and
// 6's, too old and taken: both undone (b does not hold p1: not in place).
// A trade an earlier sync paired (P, with day 0's) keeps its FPL trade.
func TestSettleAppTradesMatchesEachFPLTradeOnceAndOnlyLater(t *testing.T) {
	const a, b = "tm_a", "tm_b"
	day := func(n int) time.Time { return time.Date(2026, 11, 1+n, 12, 0, 0, 0, time.UTC) }
	st := &league.State{
		League: &league.League{ID: "lg_x"},
		Game: &league.Game{Rosters: []league.RosterSlot{
			{TeamID: a, PlayerID: "p1", FromGW: 1}, {TeamID: b, PlayerID: "q1", FromGW: 1},
		}},
		Refs: map[league.RefKey]string{},
	}
	fpl := func(id string, at time.Time, from, to string) league.Trade {
		st.Refs[league.RefKey{Entity: league.RefTrade, Provider: mirror.Provider, ExternalID: id}] = id
		return league.Trade{ID: id, Status: league.TradeProcessed, OfferingTeamID: from, ReceivingTeamID: to,
			Offered: []string{"p1"}, Requested: []string{"q1"}, CreatedAt: at.Add(-time.Hour), ProcessedAt: &at}
	}
	app := func(id string, at time.Time, from, to string) league.Trade {
		return league.Trade{ID: id, Status: league.TradeProcessed, FollowState: league.TradeExecutedInApp, CreatedAt: at,
			OfferingTeamID: from, ReceivingTeamID: to, Offered: []string{"p1"}, Requested: []string{"q1"}, EffectiveGW: 12}
	}
	paired := app("trd_P", day(-1), a, b)
	paired.FollowState, paired.ConfirmedBy = league.TradeConfirmedInFPL, "trd_f0"
	// a offers p1 for q1 (the swap); b offers p1 for q1 (the swap back).
	prior := []league.Trade{
		paired, fpl("trd_f0", day(0), a, b),
		fpl("trd_f1", day(1), a, b), fpl("trd_f2", day(2), b, a), fpl("trd_f6", day(6), a, b), fpl("trd_f7", day(7), b, a),
		app("trd_H", day(8), a, b), app("trd_Z", day(5), a, b), app("trd_Y", day(4), b, a), app("trd_X", day(3), a, b),
	}
	now := day(9)
	mirror.SettleAppTrades(st, prior, nil, now)
	want := map[string]league.FollowMark{
		"trd_X": {State: league.TradeConfirmedInFPL, ConfirmedBy: "trd_f6"},
		"trd_Y": {State: league.TradeConfirmedInFPL, ConfirmedBy: "trd_f7"},
		"trd_Z": {State: league.TradeUndoneBySync},
		"trd_H": {State: league.TradeUndoneBySync},
	}
	if !maps.Equal(st.TradeFollow, want) {
		t.Errorf("verdicts = %+v, want %+v", st.TradeFollow, want)
	}
	var feed []string
	for _, x := range st.NewTxns {
		feed = append(feed, x.TradeID)
	}
	slices.Sort(feed)
	if !slices.Equal(feed, []string{"trd_H", "trd_Z"}) {
		t.Errorf("feed = %v", feed)
	}
}

// FPL Draft swapped p1 for q1 earlier in the season and swapped them back;
// the same swap made again, only here, is undone: FPL's earlier swap is
// not this one.
func TestSettleAppTradesUndoesARepeatOfAnOldFPLSwap(t *testing.T) {
	const a, b = "tm_a", "tm_b"
	day := func(n int) time.Time { return time.Date(2026, 9, 1+n, 12, 0, 0, 0, time.UTC) }
	st := &league.State{
		League: &league.League{ID: "lg_x"},
		Game: &league.Game{Rosters: []league.RosterSlot{
			{TeamID: a, PlayerID: "p1", FromGW: 1}, {TeamID: b, PlayerID: "q1", FromGW: 1},
		}},
		Refs: map[league.RefKey]string{},
	}
	// The swap (a offers p1 for q1), then the swap back (b offers p1 for q1).
	var prior []league.Trade
	for i, teams := range [][2]string{{a, b}, {b, a}} {
		id, at := fmt.Sprintf("trd_fpl%d", i), day(i)
		st.Refs[league.RefKey{Entity: league.RefTrade, Provider: mirror.Provider, ExternalID: id}] = id
		prior = append(prior, league.Trade{ID: id, Status: league.TradeProcessed, OfferingTeamID: teams[0], ReceivingTeamID: teams[1],
			Offered: []string{"p1"}, Requested: []string{"q1"}, CreatedAt: at, ProcessedAt: &at})
	}
	prior = append(prior, league.Trade{ID: "trd_here", Status: league.TradeProcessed, FollowState: league.TradeExecutedInApp,
		OfferingTeamID: a, ReceivingTeamID: b, Offered: []string{"p1"}, Requested: []string{"q1"}, CreatedAt: day(60), EffectiveGW: 12})
	mirror.SettleAppTrades(st, prior, nil, day(61))
	if got := st.TradeFollow["trd_here"]; got != (league.FollowMark{State: league.TradeUndoneBySync}) || len(st.TradeFollow) != 1 {
		t.Errorf("verdicts = %+v", st.TradeFollow)
	}
}

// A trade executed here while a sync fetched FPL Draft (after the old read
// of the trades, before the sync's transaction) is settled by that sync:
// the trades are read under the league's lock. FPL Draft does not have
// it: undone, and FPL's rosters are back.
func TestResyncSettlesATradeExecutedDuringTheSync(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		tl := newTrial(t, e)
		fplRosters := rosterKeys(e.state(t, tl.lid))
		p, q := tl.pair(t, e, 1)
		var during league.Trade
		e.svc.SetBeforeTx(func() {
			e.svc.SetBeforeTx(nil)
			during = tl.execute(t, p, q)
		})
		*e.clock = e.clock.Add(time.Minute)
		if err := e.svc.Resync(ctx, tl.lid); err != nil {
			t.Fatal(err)
		}
		if during.ID == "" {
			t.Fatal("the hook did not run")
		}
		if tr, err := e.leagues.Trade(ctx, tl.lid, during.ID); err != nil || tr == nil || tr.FollowState != league.TradeUndoneBySync {
			t.Errorf("trade executed during the sync = %+v %v", tr, err)
		}
		if !slices.Equal(rosterKeys(e.state(t, tl.lid)), fplRosters) {
			t.Error("rosters differ from FPL's")
		}
	})
}

// flaky files notifications, or fails while fail is set; it keeps every
// notification it was given, duplicates included.
type flaky struct {
	fail bool
	ns   []notifications.Notification
}

func (f *flaky) Send(_ context.Context, ns ...notifications.Notification) ([]notifications.Notification, error) {
	if f.fail {
		return nil, errors.New("notifications down")
	}
	f.ns = append(f.ns, ns...)
	return ns, nil
}

// A sync's notices of an undone trade go out after its verdict commits; if
// they cannot (notifications down), the verdict stays and a later sync
// sends them, once: each of the two managers gets one, with the key per
// trade and verdict, and syncs after that send nothing.
func TestResyncResendsUnsentNoticesOfUndoneTrades(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		tl := newTrial(t, e)
		alerts := &flaky{fail: true}
		notes := &leaguetest.Notes{}
		e.svc.Alert, e.svc.Notify = alerts, notes
		p, q := tl.pair(t, e, 1)
		undone := tl.execute(t, p, q)
		resync := func() {
			t.Helper()
			*e.clock = e.clock.Add(time.Minute)
			if err := e.svc.Resync(ctx, tl.lid); err != nil {
				t.Fatal(err)
			}
		}
		traded := func() (n int) {
			for _, c := range notes.Changes {
				if c.Kind == league.ChangeTrade && c.TradeID == undone.ID {
					n++
				}
			}
			notes.Changes = nil
			return n
		}

		resync()
		tr, err := e.leagues.Trade(ctx, tl.lid, undone.ID)
		if err != nil || tr == nil || tr.FollowState != league.TradeUndoneBySync || tr.FollowNotified != "" {
			t.Fatalf("after a sync that could not notify: %+v %v", tr, err)
		}
		if len(alerts.ns) != 0 || traded() != 0 {
			t.Fatalf("notified while down: %+v", alerts.ns)
		}

		alerts.fail = false
		resync()
		var got []string
		for _, n := range alerts.ns {
			got = append(got, n.UserID+" "+n.Key)
		}
		slices.Sort(got)
		key := "trade:" + undone.ID + ":undone_by_sync"
		want := []string{tl.m1 + " " + key, tl.m2 + " " + key}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("notices = %v, want %v", got, want)
		}
		if n := traded(); n != 1 {
			t.Errorf("trade changes = %d, want 1", n)
		}
		if tr, err = e.leagues.Trade(ctx, tl.lid, undone.ID); err != nil || tr.FollowNotified != league.TradeUndoneBySync {
			t.Errorf("not recorded as notified: %+v %v", tr, err)
		}

		resync()
		if len(alerts.ns) != 2 || traded() != 0 {
			t.Errorf("a later sync notified again: %+v", alerts.ns)
		}
	})
}

// A trade made here and then in FPL Draft (here before FPL processed it):
// FPL's processed trade confirms it and is paired with it (ConfirmedBy).
// It is the same trade: FPL's twin is not announced (no trade.updated for
// it, so no "Trade processed" or "Trade in your league"), while the same
// FPL trade with nothing made here is (TestFollowAnnouncesATradeProcessed-
// DaysAfterItsAcceptance).
func TestFollowDoesNotAnnounceTheFPLTwinOfATradeMadeHere(t *testing.T) {
	pendingEnvs(t, func(t *testing.T, e *env, stage *fplStage) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		fplTrade := importedTrade(t, e, lid, pendingTrade)
		deadline := gameweek(t, e, 7).WaiverDeadlineAt
		if fplTrade.RespondedAt == nil || !fplTrade.RespondedAt.Before(deadline.Add(-time.Hour)) {
			t.Fatalf("FPL's trade = %+v", fplTrade)
		}
		// Made here after FPL's acceptance, before FPL processed it (at
		// GW7's waivers), the other team offering.
		here := league.Trade{
			ID: ids.New("trd"), OfferingTeamID: fplTrade.ReceivingTeamID, ReceivingTeamID: fplTrade.OfferingTeamID,
			Offered: fplTrade.Requested, Requested: fplTrade.Offered, Status: league.TradeProcessed,
			CreatedAt: deadline.Add(-time.Hour), ExpiresAt: deadline, EffectiveGW: 7, Votes: map[string]string{},
			FollowState: league.TradeExecutedInApp,
		}
		here.ProcessedAt = &here.CreatedAt
		err := e.leagues.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, lid)
			if err != nil {
				return err
			}
			st.Trades = append(st.Trades, here)
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}
		notes := &leaguetest.Notes{}
		e.svc.Notify = notes
		*e.clock = deadline.Add(50 * time.Hour)
		stage.state = "p"
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); err != nil || res.Err != nil {
			t.Fatalf("follow = %+v %v", res, err)
		}
		if fplTrade = importedTrade(t, e, lid, pendingTrade); fplTrade.Status != league.TradeProcessed {
			t.Fatalf("FPL's trade = %+v", fplTrade)
		}
		got, err := e.leagues.Trade(ctx, lid, here.ID)
		if err != nil || got == nil || got.FollowState != league.TradeConfirmedInFPL || got.ConfirmedBy != fplTrade.ID {
			t.Errorf("trade made here = %+v %v, want confirmed by %s", got, err, fplTrade.ID)
		}
		for _, c := range notes.Changes {
			if c.Kind == league.ChangeTrade {
				t.Errorf("trade announced: %+v", c)
			}
		}
	})
}

// A trade still open here (accepted, waiting for the gameweek) that FPL
// Draft processed since its acceptance here (same teams, players and
// directions): the sync processes it here as confirmed by FPL's trade,
// with a feed entry, and announces it as itself, not FPL's twin.
func TestResyncClosesAnOpenTradeFPLProcessed(t *testing.T) {
	pendingEnvs(t, func(t *testing.T, e *env, stage *fplStage) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		fplTrade := importedTrade(t, e, lid, pendingTrade)
		deadline := gameweek(t, e, 7).WaiverDeadlineAt
		accepted := deadline.Add(-time.Hour)
		here := league.Trade{
			ID: ids.New("trd"), OfferingTeamID: fplTrade.OfferingTeamID, ReceivingTeamID: fplTrade.ReceivingTeamID,
			Offered: fplTrade.Offered, Requested: fplTrade.Requested, Status: league.TradeAccepted,
			CreatedAt: accepted.Add(-time.Hour), ExpiresAt: deadline, RespondedAt: &accepted, Votes: map[string]string{},
		}
		err := e.leagues.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, lid)
			if err != nil {
				return err
			}
			st.Trades = append(st.Trades, here)
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}
		notes := &leaguetest.Notes{}
		e.svc.Notify = notes
		*e.clock = deadline.Add(2 * time.Hour)
		stage.state = "p"
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); err != nil || res.Err != nil {
			t.Fatalf("follow = %+v %v", res, err)
		}
		if fplTrade = importedTrade(t, e, lid, pendingTrade); fplTrade.Status != league.TradeProcessed {
			t.Fatalf("FPL's trade = %+v", fplTrade)
		}
		got, err := e.leagues.Trade(ctx, lid, here.ID)
		if err != nil || got == nil || got.Status != league.TradeProcessed || got.FollowState != league.TradeConfirmedInFPL ||
			got.ConfirmedBy != fplTrade.ID || got.ProcessedAt == nil {
			t.Fatalf("trade made here = %+v %v, want processed, confirmed by %s", got, err, fplTrade.ID)
		}
		txns, err := e.leagues.Transactions(ctx, lid)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(txns, func(x league.Txn) bool {
			return x.TradeID == here.ID && x.FollowState == league.TradeConfirmedInFPL && x.Status == league.TradeProcessed
		}) {
			t.Errorf("no feed entry for the trade made here")
		}
		var announced []string
		for _, c := range notes.Changes {
			if c.Kind == league.ChangeTrade {
				announced = append(announced, c.TradeID)
			}
		}
		if slices.Contains(announced, fplTrade.ID) || !slices.Contains(announced, here.ID) {
			t.Errorf("trades announced = %v, want %s and not FPL's %s", announced, here.ID, fplTrade.ID)
		}
		// A second sync changes nothing.
		*e.clock = e.clock.Add(time.Hour)
		if err := e.svc.Resync(ctx, lid); err != nil {
			t.Fatal(err)
		}
		if again, _ := e.leagues.Trade(ctx, lid, here.ID); again == nil || again.FollowState != league.TradeConfirmedInFPL || again.ConfirmedBy != fplTrade.ID {
			t.Errorf("after a second sync = %+v", again)
		}
	})
}
