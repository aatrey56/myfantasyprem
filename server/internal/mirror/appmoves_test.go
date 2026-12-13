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
			// Claimed here and in FPL Draft: team 2 holds the player there
			// (the current gameweek's waivers, which have run).
			confirmed = league.Txn{ID: ids.New("txn"), Kind: league.TxnWaiver, Gameweek: gw - 1, OccurredAt: e.now(),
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
	got := mirror.SettleAppMoves(st, prior, nil, now)
	var ins []string
	for _, x := range got {
		if x.FollowState != league.TradeUndoneBySync || !x.OccurredAt.Equal(now) || x.TeamID != a || x.Gameweek != 9 {
			t.Errorf("entry = %+v", x)
		}
		ins = append(ins, x.Kind+":"+x.PlayerIn+"/"+x.PlayerOut)
	}
	// Oldest first (here: by id).
	if want := []string{"free_agent:p8/p2", "free_agent:p2/p1"}; !slices.Equal(ins, want) {
		t.Errorf("undone = %v, want %v", ins, want)
	}
	if len(st.NewTxns) != 2 {
		t.Errorf("new entries = %+v", st.NewTxns)
	}
}

// appMoves returns the feed's entries of moves made here.
func appMoves(t *testing.T, e *env, lid string) []league.Txn {
	t.Helper()
	txns, err := e.leagues.Transactions(ctx, lid)
	if err != nil {
		t.Fatal(err)
	}
	var out []league.Txn
	for _, x := range txns {
		if x.FollowState != "" {
			out = append(out, x)
		}
	}
	return out
}

// Two free-agent moves made here in a chain (the second lets go the player
// the first brought in), made in FPL Draft too: FPL Draft's feed lists
// both, so both are confirmed, although the first one's player has left
// the team since. A re-sync used to judge each move alone against the
// final rosters and undo the first.
func TestResyncConfirmsChainedMovesMadeHereAndInFPL(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		tl := newTrial(t, e)
		txns, err := e.leagues.Transactions(ctx, tl.lid)
		if err != nil {
			t.Fatal(err)
		}
		// FPL Draft's chain: team 2 signs a player, then drops him.
		var first, second league.Txn
		for _, a := range txns {
			for _, b := range txns {
				if a.Kind == league.TxnFreeAgent && b.Kind == league.TxnFreeAgent && a.Approved && b.Approved &&
					a.TeamID == tl.t2 && b.TeamID == tl.t2 && b.PlayerOut == a.PlayerIn && b.OccurredAt.After(a.OccurredAt) {
					first, second = a, b
				}
			}
		}
		if first.ID == "" || tl.imported.Game.Holds(tl.t2, first.PlayerIn) {
			t.Fatalf("no chain in the capture: %+v %+v", first, second)
		}
		err = e.leagues.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, tl.lid)
			if err != nil {
				return err
			}
			for _, f := range []league.Txn{first, second} {
				st.NewTxns = append(st.NewTxns, league.Txn{ID: ids.New("txn"), Kind: f.Kind, Gameweek: f.Gameweek,
					OccurredAt: f.OccurredAt.Add(-time.Minute), TeamID: f.TeamID, PlayerIn: f.PlayerIn, PlayerOut: f.PlayerOut,
					Approved: true, FollowState: league.TradeExecutedInApp})
			}
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}
		alerts := &sent{}
		e.svc.Alert = alerts
		*e.clock = e.clock.Add(time.Minute)
		if err := e.svc.Resync(ctx, tl.lid); err != nil {
			t.Fatal(err)
		}
		if mine := appMoves(t, e, tl.lid); len(mine) != 0 {
			t.Errorf("entries of moves made here = %+v, want both confirmed", mine)
		}
		for _, n := range alerts.ns {
			if n.Type == notifications.FollowSyncUndone {
				t.Errorf("notice %q", n.Body)
			}
		}
	})
}

// A waiver claim won here waits for FPL Draft's waivers of its gameweek:
// a re-sync before they ran neither undoes it nor says anything, and
// keeps it; one after they ran (here: the gameweek's deadline passed)
// settles it.
func TestResyncLeavesWaiverWinsUntilFPLRanItsWaivers(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		tl := newTrial(t, e)
		w, err := league.SeasonWorld(ctx, e.stats)
		if err != nil {
			t.Fatal(err)
		}
		gw := w.UpcomingGW(e.now())
		owned := tl.imported.Game.OwnerAt(gw)
		out := tl.imported.Game.RosterAt(tl.t1, gw)[3]
		var free string
		for id, p := range w.Players {
			if _, ok := owned[id]; !ok && p.Position == w.Players[out].Position {
				free = id
				break
			}
		}
		claim := league.Txn{ID: ids.New("txn"), Kind: league.TxnWaiver, Gameweek: gw, OccurredAt: e.now(),
			TeamID: tl.t1, PlayerIn: free, PlayerOut: out, Approved: true, Priority: 1, FollowState: league.TradeExecutedInApp}
		err = e.leagues.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, tl.lid)
			if err != nil {
				return err
			}
			st.Game.Release(tl.t1, out, gw)
			st.Game.Acquire(tl.t1, free, gw, "waiver")
			st.NewTxns = append(st.NewTxns, claim)
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}
		alerts := &sent{}
		e.svc.Alert = alerts
		for i := range 2 {
			*e.clock = e.clock.Add(time.Minute)
			if err := e.svc.Resync(ctx, tl.lid); err != nil {
				t.Fatal(err)
			}
			if mine := appMoves(t, e, tl.lid); len(mine) != 1 || mine[0].ID != claim.ID || mine[0].FollowState != league.TradeExecutedInApp {
				t.Fatalf("re-sync %d before FPL's waivers: entries = %+v", i+1, mine)
			}
			if len(alerts.ns) != 0 {
				t.Fatalf("re-sync %d before FPL's waivers: notices %+v", i+1, alerts.ns)
			}
		}
		*e.clock = w.Gameweeks[gw].DeadlineAt.Add(time.Minute)
		if err := e.svc.Resync(ctx, tl.lid); err != nil {
			t.Fatal(err)
		}
		mine := appMoves(t, e, tl.lid)
		if len(mine) != 1 || mine[0].FollowState != league.TradeUndoneBySync || mine[0].PlayerIn != free {
			t.Errorf("after FPL's waivers: entries = %+v", mine)
		}
		var got []string
		for _, n := range alerts.ns {
			if n.Type == notifications.FollowSyncUndone {
				got = append(got, n.UserID)
			}
		}
		if !slices.Equal(got, []string{tl.m1}) {
			t.Errorf("after FPL's waivers: notices to %v", got)
		}
	})
}

// Moves made here in a chain are judged as a chain: a player brought in
// and let go by a later move here does not undo the first; FPL Draft's
// own entry of a move confirms it whatever happened since; a waiver claim
// of a gameweek FPL Draft has not run waits.
func TestSettleAppMovesChains(t *testing.T) {
	const a = "tm_a"
	at := func(m int) time.Time { return time.Date(2026, 12, 1, 10, m, 0, 0, time.UTC) }
	move := func(id, kind string, gw, m int, in, out string) league.Txn {
		return league.Txn{ID: id, Kind: kind, Gameweek: gw, OccurredAt: at(m), TeamID: a, PlayerIn: in, PlayerOut: out,
			Approved: true, FollowState: league.TradeExecutedInApp}
	}
	state := func(held ...string) *league.State {
		st := &league.State{League: &league.League{ID: "lg_x"}, Game: &league.Game{}, Refs: map[league.RefKey]string{},
			DropLocalMoves: true}
		for _, p := range held {
			st.Game.Rosters = append(st.Game.Rosters, league.RosterSlot{TeamID: a, PlayerID: p, FromGW: 1})
		}
		return st
	}
	fpl := func(st *league.State, x league.Txn) league.Txn {
		x.FollowState = ""
		st.Refs[league.RefKey{Entity: league.RefTransaction, Provider: mirror.Provider, ExternalID: x.ID}] = x.ID
		return x
	}
	now := at(59)
	chain := []league.Txn{
		move("txn_1", league.TxnFreeAgent, 9, 1, "x", "y"),
		move("txn_2", league.TxnFreeAgent, 9, 2, "z", "x"),
	}
	// FPL Draft's rosters show the chain's end: both confirmed.
	if got := mirror.SettleAppMoves(state("z", "k"), chain, nil, now); len(got) != 0 {
		t.Errorf("chain in place: undone %+v", got)
	}
	// FPL Draft did neither: both undone.
	if got := mirror.SettleAppMoves(state("y", "k"), chain, nil, now); len(got) != 2 {
		t.Errorf("chain not made: undone %+v", got)
	}
	// FPL Draft did both, then let z go: its entries confirm both.
	st := state("w", "k")
	prior := append(slices.Clone(chain),
		fpl(st, move("txn_f1", league.TxnFreeAgent, 9, 3, "x", "y")),
		fpl(st, move("txn_f2", league.TxnFreeAgent, 9, 4, "z", "x")),
		fpl(st, move("txn_f3", league.TxnFreeAgent, 9, 5, "w", "z")))
	if got := mirror.SettleAppMoves(st, prior, nil, now); len(got) != 0 {
		t.Errorf("FPL's entries: undone %+v", got)
	}
	// An FPL entry from before the move here confirms nothing.
	st = state("w", "k")
	prior = append(slices.Clone(chain[1:]), fpl(st, move("txn_f0", league.TxnFreeAgent, 9, 0, "z", "x")))
	if got := mirror.SettleAppMoves(st, prior, nil, now); len(got) != 1 || got[0].PlayerIn != "z" {
		t.Errorf("older FPL entry: undone %+v", got)
	}
	// A waiver claim of gameweek 10, FPL's waivers not run: kept, as is.
	st = state("y", "k")
	claim := move("txn_w", league.TxnWaiver, 10, 6, "x", "y")
	if got := mirror.SettleAppMoves(st, []league.Txn{claim}, nil, now); len(got) != 0 || len(st.NewTxns) != 1 || st.NewTxns[0].ID != claim.ID {
		t.Errorf("waiting claim: undone %+v, new entries %+v", got, st.NewTxns)
	}
	// Once FPL's feed has gameweek 10's waivers, it is settled.
	st = state("y", "k")
	prior = []league.Txn{claim, fpl(st, move("txn_f10", league.TxnWaiver, 10, 7, "q", "k"))}
	if got := mirror.SettleAppMoves(st, prior, nil, now); len(got) != 1 || got[0].PlayerIn != "x" {
		t.Errorf("claim after FPL's waivers: undone %+v", got)
	}
}

// The notice of a move a sync undid goes out once, recorded on its feed
// entry (Txn.Notified): while notifications are down it waits, and a sync
// days later (past the notification window) still sends it; syncs after
// that send nothing.
func TestResyncResendsUnsentNoticesOfUndoneMovesWhateverTheirAge(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		tl := newTrial(t, e)
		w, err := league.SeasonWorld(ctx, e.stats)
		if err != nil {
			t.Fatal(err)
		}
		gw := w.UpcomingGW(e.now())
		owned := tl.imported.Game.OwnerAt(gw)
		out := tl.imported.Game.RosterAt(tl.t1, gw)[2]
		var free string
		for id, p := range w.Players {
			if _, ok := owned[id]; !ok && p.Position == w.Players[out].Position {
				free = id
				break
			}
		}
		err = e.leagues.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, tl.lid)
			if err != nil {
				return err
			}
			st.Game.Release(tl.t1, out, gw)
			st.Game.Acquire(tl.t1, free, gw, "free_agent")
			st.NewTxns = append(st.NewTxns, league.Txn{ID: ids.New("txn"), Kind: league.TxnFreeAgent, Gameweek: gw,
				OccurredAt: e.now(), TeamID: tl.t1, PlayerIn: free, PlayerOut: out, Approved: true,
				FollowState: league.TradeExecutedInApp})
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}
		alerts := &flaky{fail: true}
		e.svc.Alert = alerts
		resync := func(after time.Duration) {
			t.Helper()
			*e.clock = e.clock.Add(after)
			if err := e.svc.Resync(ctx, tl.lid); err != nil {
				t.Fatal(err)
			}
		}
		undone := func() league.Txn {
			t.Helper()
			mine := appMoves(t, e, tl.lid)
			if len(mine) != 1 || mine[0].FollowState != league.TradeUndoneBySync {
				t.Fatalf("entries of moves made here = %+v", mine)
			}
			return mine[0]
		}
		resync(time.Minute)
		if x := undone(); x.Notified || len(alerts.ns) != 0 {
			t.Fatalf("while notifications are down: %+v, sent %+v", x, alerts.ns)
		}
		alerts.fail = false
		resync(5 * 24 * time.Hour)
		var got []string
		for _, n := range alerts.ns {
			if n.Type == notifications.FollowSyncUndone {
				got = append(got, n.UserID)
			}
		}
		if !slices.Equal(got, []string{tl.m1}) {
			t.Errorf("notices days later = %v, want one to %s", got, tl.m1)
		}
		if x := undone(); !x.Notified {
			t.Errorf("not recorded as notified: %+v", x)
		}
		n := len(alerts.ns)
		resync(time.Minute)
		if len(alerts.ns) != n {
			t.Errorf("a later sync notified again: %+v", alerts.ns[n:])
		}
	})
}

// A waiver entry FPL Draft awarded is hushed only when the run here won
// the same claim: a claim that lost here told the manager "lost", so FPL's
// win must still be announced.
func TestQuietFPLWaiversOnlyForClaimsWonHere(t *testing.T) {
	for _, tc := range []struct {
		name     string
		approved bool
		quiet    bool
	}{
		{"won here", true, true},
		{"lost here", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fplTxn := league.Txn{ID: "txn_fpl", Kind: league.TxnWaiver, Gameweek: 7, TeamID: "tm_a",
				PlayerIn: "plr_x", PlayerOut: "plr_y", Approved: true}
			st := &league.State{
				Refs:    map[league.RefKey]string{{Entity: league.RefTransaction, Provider: "fpl", ExternalID: "1"}: "txn_fpl"},
				NewTxns: []league.Txn{fplTxn},
			}
			prior := []league.Txn{{ID: "txn_here", Kind: league.TxnWaiver, Gameweek: 7, TeamID: "tm_a",
				PlayerIn: "plr_x", PlayerOut: "plr_y", Approved: tc.approved}}
			mirror.QuietFPLWaivers(st, prior)
			if got := st.NewTxns[0].Quiet; got != tc.quiet {
				t.Fatalf("Quiet = %v, want %v", got, tc.quiet)
			}
		})
	}
}
