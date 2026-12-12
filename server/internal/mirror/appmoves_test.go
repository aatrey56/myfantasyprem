package mirror_test

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/mirror"
	"github.com/aatrey56/myfantasyprem/server/internal/notifications"
)

// Waiver and free-agent moves and lineups made here (docs/adr/0019)
// against a re-sync: FPL Draft's rosters come back; a move FPL Draft does
// not show is undone (a feed entry marked undone_by_sync and one notice to
// its manager listing the sync's undone moves); one whose result FPL Draft
// shows is confirmed (its entry goes, FPL's stays); a lineup saved for a
// gameweek FPL Draft has not published stays, while one FPL Draft's
// replaced is announced once. A second re-sync changes and sends nothing.
func TestResyncSettlesMovesMadeHere(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		tl := newTrial(t, e)
		lid, t1, t2 := tl.lid, tl.t1, tl.t2
		w, err := league.SeasonWorld(ctx, e.stats)
		if err != nil {
			t.Fatal(err)
		}
		gw := w.UpcomingGW(e.now())
		fplRosters := rosterKeys(e.state(t, lid))
		owned := tl.imported.Game.OwnerAt(gw)
		out := tl.imported.Game.RosterAt(t1, gw)[2]
		var free string
		for id, p := range w.Players {
			if _, ok := owned[id]; !ok && p.Position == w.Players[out].Position {
				free = id
				break
			}
		}
		keep := tl.imported.Game.RosterAt(t2, gw)[0]
		newest := 0
		for _, lu := range tl.imported.Game.Lineups {
			if lu.TeamID == t1 {
				newest = max(newest, lu.FromGW)
			}
		}
		fplLineup, _ := tl.imported.Game.LineupAt(t1, newest)
		changed := slices.Clone(fplLineup.Slots)
		changed[10], changed[11] = changed[11], changed[10]
		upcoming := slices.Clone(fplLineup.Slots)
		upcoming[12], upcoming[13] = upcoming[13], upcoming[12]

		var undone, confirmed league.Txn
		err = e.leagues.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, lid)
			if err != nil {
				return err
			}
			// Signed here only.
			st.Game.Release(t1, out, gw)
			st.Game.Acquire(t1, free, gw, "free_agent")
			undone = league.Txn{ID: ids.New("txn"), Kind: league.TxnFreeAgent, Gameweek: gw, OccurredAt: e.now(),
				TeamID: t1, PlayerIn: free, PlayerOut: out, Approved: true, FollowState: league.TradeExecutedInApp}
			// Claimed here and in FPL Draft: team 2 holds the player there.
			confirmed = league.Txn{ID: ids.New("txn"), Kind: league.TxnWaiver, Gameweek: gw, OccurredAt: e.now(),
				TeamID: t2, PlayerIn: keep, PlayerOut: free, Approved: true, Priority: 1, FollowState: league.TradeExecutedInApp}
			st.NewTxns = append(st.NewTxns, undone, confirmed)
			// A lineup saved here over FPL Draft's newest one, and one for
			// a gameweek FPL Draft has not published.
			st.Game.SetLineup(t1, newest, changed, e.now())
			st.Game.SetLineup(t1, newest+1, upcoming, e.now())
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}

		alerts := &sent{}
		e.svc.Alert = alerts
		*e.clock = e.clock.Add(time.Minute)
		if err := e.svc.Resync(ctx, lid); err != nil {
			t.Fatal(err)
		}
		check := func(when string) {
			t.Helper()
			after := e.state(t, lid)
			if !slices.Equal(rosterKeys(after), fplRosters) {
				t.Errorf("%s: rosters differ from FPL's", when)
			}
			txns, err := e.leagues.Transactions(ctx, lid)
			if err != nil {
				t.Fatal(err)
			}
			var mine []league.Txn
			for _, x := range txns {
				if x.FollowState != "" {
					mine = append(mine, x)
				}
			}
			if len(mine) != 1 || mine[0].FollowState != league.TradeUndoneBySync || mine[0].Kind != league.TxnFreeAgent ||
				mine[0].TeamID != t1 || mine[0].PlayerIn != free || mine[0].PlayerOut != out {
				t.Errorf("%s: entries of moves made here = %+v", when, mine)
			}
			if lu, ok := after.Game.LineupAt(t1, newest); !ok || !slices.Equal(lu.Slots, fplLineup.Slots) {
				t.Errorf("%s: GW %d lineup = %+v, want FPL Draft's", when, newest, lu)
			}
			if lu, ok := after.Game.LineupAt(t1, newest+1); !ok || lu.FromGW != newest+1 || !slices.Equal(lu.Slots, upcoming) {
				t.Errorf("%s: lineup saved for GW %d = %+v, want kept", when, newest+1, lu)
			}
			var got []string
			for _, n := range alerts.ns {
				if n.Type == notifications.FollowSyncUndone {
					got = append(got, n.UserID+" "+n.Body)
				}
			}
			name := func(id string) string { return w.Players[id].DisplayName }
			want := []string{
				tl.m1 + " The FPL Draft sync undid your move: signed " + name(free) + ", dropping " + name(out) + ". It wasn't made in FPL Draft.",
				tl.m1 + " Your GW " + strconv.Itoa(newest) + " lineup was replaced by your FPL Draft lineup.",
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: notices = %q, want %q", when, got, want)
			}
		}
		check("after the re-sync")
		*e.clock = e.clock.Add(time.Minute)
		if err := e.svc.Resync(ctx, lid); err != nil {
			t.Fatal(err)
		}
		check("after a second re-sync")
	})
}

// SettleAppMoves confirms a move whose result the rosters show and undoes
// the others once, leaving moves not made here (imported, denied, or
// already settled) alone.
func TestSettleAppMoves(t *testing.T) {
	const a = "tm_a"
	st := &league.State{
		League: &league.League{ID: "lg_x"},
		Game: &league.Game{Rosters: []league.RosterSlot{
			{TeamID: a, PlayerID: "p1", FromGW: 1}, {TeamID: a, PlayerID: "p2", FromGW: 1},
		}},
		Refs: map[league.RefKey]string{{Entity: league.RefTransaction, Provider: mirror.Provider, ExternalID: "9"}: "txn_fpl"},
	}
	move := func(id, kind, in, out, state string, approved bool) league.Txn {
		return league.Txn{ID: id, Kind: kind, Gameweek: 9, TeamID: a, PlayerIn: in, PlayerOut: out, Approved: approved, FollowState: state}
	}
	prior := []league.Txn{
		move("txn_ok", league.TxnWaiver, "p1", "p9", league.TradeExecutedInApp, true),
		move("txn_still", league.TxnFreeAgent, "p2", "p1", league.TradeExecutedInApp, true), // p1 still held
		move("txn_gone", league.TxnFreeAgent, "p8", "p2", league.TradeExecutedInApp, true),
		move("txn_lost", league.TxnWaiver, "p7", "p1", league.TradeExecutedInApp, false),
		move("txn_fpl", league.TxnWaiver, "p7", "p1", league.TradeExecutedInApp, true),
		move("txn_native", league.TxnFreeAgent, "p7", "p1", "", true),
		move("txn_was", league.TxnFreeAgent, "p7", "p1", league.TradeUndoneBySync, true),
	}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	got := mirror.SettleAppMoves(st, prior, now)
	var ins []string
	for _, x := range got {
		if x.FollowState != league.TradeUndoneBySync || !x.OccurredAt.Equal(now) || x.TeamID != a || x.Gameweek != 9 {
			t.Errorf("entry = %+v", x)
		}
		ins = append(ins, x.Kind+":"+x.PlayerIn+"/"+x.PlayerOut)
	}
	if want := []string{"free_agent:p2/p1", "free_agent:p8/p2"}; !slices.Equal(ins, want) {
		t.Errorf("undone = %v, want %v", ins, want)
	}
	if len(st.NewTxns) != 2 {
		t.Errorf("new entries = %+v", st.NewTxns)
	}
}
