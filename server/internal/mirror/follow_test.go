package mirror_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/leaguetest"
	"github.com/aatrey56/myfantasyprem/server/internal/mirror"
	"github.com/aatrey56/myfantasyprem/server/internal/notifications"
	"github.com/aatrey56/myfantasyprem/server/internal/stats"
	"github.com/aatrey56/myfantasyprem/server/internal/waivers"
)

// playHere turns follow mode off (ADR 0018), as a commissioner whose
// league moves onto this site does: the league is then playable here.
func playHere(t *testing.T, e *env, owner, leagueID string) {
	t.Helper()
	off := false
	l, err := league.NewService(e.leagues, e.now).Update(ctx, owner, leagueID, nil, league.SettingsInput{FollowFPL: &off})
	if err != nil || l.FollowsFPL() {
		t.Fatalf("stop following: %+v %v", l, err)
	}
}

// The automatic re-sync calendar of a hand-worked week (docs/adr/0018):
// GW9's trade deadline Wednesday 22:30 UTC, waivers Thursday 22:30,
// deadline Friday 18:30, a Friday 19:00 match and two Saturday 14:00
// matches. Each FPL step +10 min, and a safety re-sync every three hours
// on the UTC clock except while matches are on.
func TestFollowTimes(t *testing.T) {
	gws := []stats.Gameweek{{Number: 9, TradeDeadlineAt: at("2026-10-21T22:30:00Z"),
		WaiverDeadlineAt: at("2026-10-22T22:30:00Z"), DeadlineAt: at("2026-10-23T18:30:00Z")}}
	fx := []stats.Fixture{
		{ID: "fx1", Gameweek: 9, KickoffAt: kick("2026-10-23T19:00:00Z")},
		{ID: "fx2", Gameweek: 9, KickoffAt: kick("2026-10-24T14:00:00Z")},
		{ID: "fx3", Gameweek: 9, KickoffAt: kick("2026-10-24T14:00:00Z")},
		{ID: "fx4", Gameweek: 0},
	}
	got := mirror.FollowTimes(gws, fx, at("2026-10-21T00:00:00Z"), at("2026-10-25T00:00:00Z"))
	reasons := map[string]string{}
	for i, s := range got {
		reasons[s.At.Format(time.RFC3339)] = s.Reason
		if i > 0 && !got[i-1].At.Before(s.At) {
			t.Errorf("slots out of order at %d: %+v", i, got)
		}
	}
	for at, want := range map[string]string{
		"2026-10-21T22:40:00Z": mirror.ReasonAfterTrades,
		"2026-10-22T22:40:00Z": mirror.ReasonAfterWaivers,
		"2026-10-23T18:40:00Z": mirror.ReasonAfterDeadline,
		"2026-10-21T00:00:00Z": mirror.ReasonSafety,
		"2026-10-22T21:00:00Z": mirror.ReasonSafety,
		"2026-10-23T18:00:00Z": mirror.ReasonSafety, // 40 min before a slot, 45 before kickoff
		"2026-10-24T12:00:00Z": mirror.ReasonSafety,
		"2026-10-24T18:00:00Z": mirror.ReasonSafety,
	} {
		if reasons[at] != want {
			t.Errorf("%s: %q, want %q", at, reasons[at], want)
		}
	}
	// None while matches are on (Friday 18:45-21:10, Saturday 13:45-16:10).
	for _, at := range []string{"2026-10-23T21:00:00Z", "2026-10-24T15:00:00Z"} {
		if r, ok := reasons[at]; ok {
			t.Errorf("%s during matches: %s", at, r)
		}
	}
	// Three FPL steps and 30 safety slots (8 + 8 + 7 + 7).
	if len(got) != 33 {
		t.Errorf("%d slots, want 33: %+v", len(got), got)
	}
	for _, s := range got {
		if s.Reason != mirror.ReasonSafety && s.Gameweek != 9 {
			t.Errorf("slot without its gameweek: %+v", s)
		}
		if s.Reason == mirror.ReasonSafety && mirror.Live(fx, s.At) {
			t.Errorf("safety slot during matches: %+v", s)
		}
	}

	// A safety slot within 30 minutes of an FPL step is not needed; an
	// FPL step runs even while matches are on.
	gws = []stats.Gameweek{{Number: 10, DeadlineAt: at("2026-10-30T12:05:00Z")}}
	fx = []stats.Fixture{{ID: "fx5", Gameweek: 10, KickoffAt: kick("2026-10-30T12:10:00Z")}}
	got = mirror.FollowTimes(gws, fx, at("2026-10-30T11:00:00Z"), at("2026-10-30T19:00:00Z"))
	want := []mirror.FollowSlot{
		{At: at("2026-10-30T12:15:00Z"), Reason: mirror.ReasonAfterDeadline, Gameweek: 10},
		{At: at("2026-10-30T15:00:00Z"), Reason: mirror.ReasonSafety},
		{At: at("2026-10-30T18:00:00Z"), Reason: mirror.ReasonSafety},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if !got[i].At.Equal(want[i].At) || got[i].Reason != want[i].Reason || got[i].Gameweek != want[i].Gameweek {
			t.Errorf("slot %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if next := mirror.NextFollowSync(gws, fx, at("2026-10-30T12:20:00Z")); next == nil || !next.Equal(at("2026-10-30T15:00:00Z")) {
		t.Errorf("next = %v", next)
	}
}

// followArgs are the automatic re-syncs among the scheduled jobs.
func followArgs(rec *recording) []mirror.FollowArgs {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var out []mirror.FollowArgs
	for _, j := range rec.jobs {
		if a, ok := j.(mirror.FollowArgs); ok {
			out = append(out, a)
		}
	}
	return out
}

// The planner schedules the slots of every league that follows FPL Draft,
// once each, the same arguments from any process (so River's unique jobs
// refuse a restarted planner's duplicates); a league played here, or
// whose re-sync the operator turned off, gets none.
func TestPlanFollow(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		owner, st, _ := importReal(t, e)
		rec := &recording{}
		e.svc.Sched = rec
		n, err := e.svc.PlanFollow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		jobs := followArgs(rec)
		if n == 0 || n != len(jobs) {
			t.Fatalf("scheduled %d, jobs %d", n, len(jobs))
		}
		reasons := map[string]bool{}
		for _, a := range jobs {
			if a.LeagueID != st.League.ID || a.Attempt != 0 || a.At.Before(e.now()) || a.At.After(e.now().Add(36*time.Hour)) {
				t.Errorf("job = %+v", a)
			}
			reasons[a.Reason] = true
		}
		// Wednesday noon to Thursday midnight: GW7's trade deadline
		// (Thursday 10:00) and safety re-syncs.
		if !reasons[mirror.ReasonAfterTrades] || !reasons[mirror.ReasonSafety] {
			t.Errorf("reasons = %v", reasons)
		}
		if again, _ := e.svc.PlanFollow(ctx); again != 0 {
			t.Errorf("planned again: %d", again)
		}
		// A restarted process plans the same jobs, which River refuses.
		rec2 := &recording{}
		restarted := &mirror.Service{Source: e.src, Leagues: e.leagues, Stats: e.stats, Store: e.svc.Store, Sched: rec2, Now: e.now, Log: quiet()}
		if _, err := restarted.PlanFollow(ctx); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(followArgs(rec2), jobs) {
			t.Errorf("restarted planner = %+v, want %+v", followArgs(rec2), jobs)
		}
		off := &mirror.Service{Leagues: e.leagues, Stats: e.stats, Store: e.svc.Store, Sched: &recording{}, Now: e.now,
			ResyncDisabled: []string{st.League.ID}}
		if n, _ := off.PlanFollow(ctx); n != 0 {
			t.Errorf("planned with re-sync turned off: %d", n)
		}
		playHere(t, e, owner, st.League.ID)
		here := &mirror.Service{Leagues: e.leagues, Stats: e.stats, Store: e.svc.Store, Sched: &recording{}, Now: e.now}
		if n, _ := here.PlanFollow(ctx); n != 0 {
			t.Errorf("planned for a league played here: %d", n)
		}
	})
}

// An automatic re-sync is quiet: while FPL shows what the last re-sync
// applied it only records that the league still matches (no notice, no
// event, nothing written to the league); once FPL processes the pending
// trade it applies it and announces that trade, once.
func TestFollowIsQuietAndAnnouncesFPLMoves(t *testing.T) {
	pendingEnvs(t, func(t *testing.T, e *env, stage *fplStage) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		if !st.League.FollowsFPL() {
			t.Fatal("an import does not follow FPL Draft")
		}
		notes := &leaguetest.Notes{}
		e.svc.Notify = notes
		before := e.state(t, lid)

		*e.clock = e.clock.Add(time.Hour)
		res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety})
		if err != nil || !res.Unchanged || res.Skipped {
			t.Fatalf("unchanged follow = %+v %v", res, err)
		}
		if k := notes.Kinds(); len(k) != 0 {
			t.Errorf("changes for an unchanged league: %v", k)
		}
		rec, _ := e.svc.Store.Sync(ctx, lid)
		if rec == nil || !rec.LastSyncedAt.Equal(e.now()) || rec.Note != "" || rec.Pending != "" || rec.Fingerprint == "" {
			t.Errorf("record after an unchanged follow = %+v", rec)
		}
		if after := e.state(t, lid); !slices.Equal(rosterKeys(before), rosterKeys(after)) || len(after.Trades) != len(before.Trades) {
			t.Error("an unchanged follow changed the league")
		}

		// FPL processes the trade: applied, and announced.
		stage.state = "p"
		*e.clock = e.clock.Add(time.Hour)
		if res, err = e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); err != nil || res.Unchanged {
			t.Fatalf("follow after FPL processed = %+v %v", res, err)
		}
		tr := importedTrade(t, e, lid, pendingTrade)
		if tr.Status != league.TradeProcessed {
			t.Fatalf("trade = %+v", tr)
		}
		var trade, leagueChange int
		for _, c := range notes.Changes {
			switch {
			case c.Kind == league.ChangeTrade && c.TradeID == tr.ID:
				trade++
			case c.Kind == league.ChangeLeague:
				leagueChange++
			}
		}
		if trade != 1 || leagueChange != 1 {
			t.Errorf("changes = %+v", notes.Changes)
		}
		if rec, _ = e.svc.Store.Sync(ctx, lid); rec.Note != "" {
			t.Errorf("an automatic re-sync that cancelled nothing left a notice: %q", rec.Note)
		}
		notes.Kinds()

		// Again: nothing new.
		*e.clock = e.clock.Add(time.Hour)
		if res, err = e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); err != nil || !res.Unchanged {
			t.Fatalf("follow again = %+v %v", res, err)
		}
		if k := notes.Kinds(); len(k) != 0 {
			t.Errorf("changes the second time: %v", k)
		}
	})
}

// A waiver slot waits for FPL's run: until FPL's game status says the
// gameweek's waivers ran (or a waiver transaction for it shows) it tries
// again every 30 minutes, four times at most. FPL's waiver results reach
// their managers as waiver_result notifications, once.
func TestFollowWaiverSlotRetriesUntilFPLRanWaivers(t *testing.T) {
	var ran, claimed atomic.Bool
	var entry atomic.Int64
	fsys := patchedFS{base: os.DirFS(realDir), patch: map[string]func([]byte) []byte{
		"game.json": func(b []byte) []byte {
			if ran.Load() {
				return bytes.Replace(b, []byte(`"waivers_processed": false`), []byte(`"waivers_processed": true`), 1)
			}
			return b
		},
		"draft/league/90001/transactions.json": func(b []byte) []byte {
			if !claimed.Load() {
				return b
			}
			// A claim FPL denied in GW7's run (the player was taken):
			// nobody moves.
			x := fmt.Sprintf(`{"added": %q, "element_in": 229, "element_out": 356, "entry": %d, "event": 7, "id": 99000001, `+
				`"index": 1, "kind": "w", "priority": 1, "result": "di"}`, realNow.Add(2*time.Hour).Format(time.RFC3339), entry.Load())
			return bytes.Replace(b, []byte(`"transactions":[`), []byte(`"transactions":[`+x+`,`), 1)
		},
	}}
	realEnvsFS(t, fsys, func(t *testing.T, e *env) {
		ran.Store(false)
		claimed.Store(false)
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		mine, _ := st.League.TeamOf(owner)
		entry.Store(mine.FPLEntryID)
		rec := &recording{}
		e.svc.Sched = rec
		alerts := &sent{}
		e.svc.Alert = alerts
		slot := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterWaivers, Gameweek: 7}
		res, err := e.svc.Follow(ctx, slot)
		if err != nil || !res.WaitingWaivers {
			t.Fatalf("follow before FPL's run = %+v %v", res, err)
		}
		want := mirror.FollowArgs{LeagueID: lid, At: slot.At.Add(30 * time.Minute), Reason: mirror.ReasonWaiverRetry, Gameweek: 7, Attempt: 1,
			Origin: mirror.ReasonAfterWaivers}
		if got := followArgs(rec); len(got) != 1 || got[0] != want {
			t.Fatalf("retries = %+v, want %+v", got, want)
		}
		was := *e.clock
		*e.clock = was.Add(time.Minute) // past this slot
		if v, err := e.svc.View(ctx, owner, lid); err != nil || v.NextSyncAt == nil || !v.NextSyncAt.Equal(want.At) {
			t.Errorf("next sync while waiting for FPL's waivers = %v %v, want %v", v.NextSyncAt, err, want.At)
		}
		*e.clock = was
		// The last try schedules no more.
		if _, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonWaiverRetry, Gameweek: 7, Attempt: 4}); err != nil {
			t.Fatal(err)
		}
		if got := followArgs(rec); len(got) != 1 {
			t.Errorf("retries after the last = %+v", got)
		}

		// FPL's status says the run happened.
		ran.Store(true)
		if res, err = e.svc.Follow(ctx, want); err != nil || res.WaitingWaivers {
			t.Fatalf("follow after FPL's run = %+v %v", res, err)
		}
		if r, _ := e.svc.Store.Sync(ctx, lid); r.RetryAt != nil {
			t.Errorf("retry still shown after FPL's run: %v", r.RetryAt)
		}
		// Or a waiver transaction for the gameweek shows it; its result
		// reaches the manager.
		ran.Store(false)
		claimed.Store(true)
		*e.clock = e.clock.Add(3 * time.Hour)
		if res, err = e.svc.Follow(ctx, want); err != nil || res.WaitingWaivers || res.Unchanged {
			t.Fatalf("follow with a waiver transaction = %+v %v", res, err)
		}
		if len(alerts.ns) != 1 || alerts.ns[0].UserID != owner || alerts.ns[0].Type != notifications.WaiverResult ||
			alerts.ns[0].Title != "Waiver claim lost" {
			t.Errorf("waiver notifications = %+v", alerts.ns)
		}
		*e.clock = e.clock.Add(time.Hour)
		if _, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); err != nil {
			t.Fatal(err)
		}
		if len(alerts.ns) != 1 {
			t.Errorf("notified again: %+v", alerts.ns)
		}
	})
}

// A failed automatic re-sync is recorded for the commissioner and retried
// with backoff (5, then 10 minutes…); the league keeps its state. One that
// works clears the failures. A re-sync or check already pending, a league
// played here and a league whose re-sync the operator turned off are
// skipped.
func TestFollowFailuresRetryWithBackoff(t *testing.T) {
	var down atomic.Bool
	fsys := patchedFS{base: os.DirFS(realDir), patch: map[string]func([]byte) []byte{
		"league/90001/details.json": func(b []byte) []byte {
			if down.Load() {
				return []byte("<html>maintenance</html>")
			}
			return b
		},
	}}
	realEnvsFS(t, fsys, func(t *testing.T, e *env) {
		down.Store(false)
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		rec := &recording{}
		e.svc.Sched = rec
		down.Store(true)
		*e.clock = e.clock.Add(20 * time.Minute) // between safety slots
		for i, wait := range []time.Duration{5 * time.Minute, 10 * time.Minute} {
			res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety})
			if err != nil || res.Err == nil {
				t.Fatalf("follow with FPL down = %+v %v", res, err)
			}
			r, _ := e.svc.Store.Sync(ctx, lid)
			if r.Failures != i+1 || r.LastError == "" || r.Pending != "" || r.RetryAt == nil || !r.RetryAt.Equal(e.now().Add(wait)) {
				t.Fatalf("record after failure %d = %+v", i+1, r)
			}
			jobs := followArgs(rec)
			if last := jobs[len(jobs)-1]; last.Reason != mirror.ReasonRetry || !last.At.Equal(e.now().Add(wait)) || last.Attempt != i+1 ||
				last.Origin != mirror.ReasonSafety {
				t.Errorf("retry = %+v", last)
			}
			v, err := e.svc.View(ctx, owner, lid)
			if err != nil || v.NextSyncAt == nil || !v.NextSyncAt.Equal(*r.RetryAt) {
				t.Errorf("next sync shown = %v %v", v.NextSyncAt, err)
			}
		}
		down.Store(false)
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonRetry, Attempt: 2}); err != nil || res.Err != nil {
			t.Fatalf("follow after FPL is back = %+v %v", res, err)
		}
		if r, _ := e.svc.Store.Sync(ctx, lid); r.Failures != 0 || r.LastError != "" || r.RetryAt != nil {
			t.Errorf("record after it worked = %+v", r)
		}

		// Skipped: a check is pending; the operator turned re-syncs off; the
		// league is played here.
		if _, err := e.svc.RequestCheck(ctx, owner, lid); err != nil {
			t.Fatal(err)
		}
		if res, _ := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); !res.Skipped {
			t.Errorf("follow while a check is pending = %+v", res)
		}
		if err := e.svc.Check(ctx, lid); err != nil {
			t.Fatal(err)
		}
		e.svc.ResyncDisabled = []string{lid}
		if res, _ := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); !res.Skipped {
			t.Errorf("follow with re-sync turned off = %+v", res)
		}
		e.svc.ResyncDisabled = nil
		playHere(t, e, owner, lid)
		if res, _ := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); !res.Skipped {
			t.Errorf("follow of a league played here = %+v", res)
		}
		if v, _ := e.svc.View(ctx, owner, lid); v.NextSyncAt != nil {
			t.Errorf("next sync of a league played here = %v", v.NextSyncAt)
		}
	})
}

// A waiver slot's tries are counted per slot, failures included: a failed
// try does not restart the count (failures in a row reset once one works),
// so the slot stops after its fourth try.
func TestFollowWaiverRetriesStopAfterAFailure(t *testing.T) {
	var down atomic.Bool
	fsys := patchedFS{base: os.DirFS(realDir), patch: map[string]func([]byte) []byte{
		"league/90001/details.json": func(b []byte) []byte {
			if down.Load() {
				return []byte("<html>maintenance</html>")
			}
			return b
		},
	}}
	realEnvsFS(t, fsys, func(t *testing.T, e *env) {
		down.Store(false)
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		rec := &recording{}
		e.svc.Sched = rec
		down.Store(true)
		third := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonWaiverRetry, Gameweek: 7, Attempt: 3,
			Origin: mirror.ReasonAfterWaivers}
		if res, err := e.svc.Follow(ctx, third); err != nil || res.Err == nil {
			t.Fatalf("follow with FPL down = %+v %v", res, err)
		}
		got := followArgs(rec)
		if len(got) != 1 || got[0].Reason != mirror.ReasonWaiverRetry || got[0].Attempt != 4 {
			t.Fatalf("retry after the failure = %+v, want the fourth try", got)
		}
		down.Store(false)
		*e.clock = got[0].At
		if res, err := e.svc.Follow(ctx, got[0]); err != nil || res.Err != nil || !res.WaitingWaivers {
			t.Fatalf("fourth try = %+v %v", res, err)
		}
		if got := followArgs(rec); len(got) != 1 {
			t.Errorf("tries after the fourth: %+v", got)
		}
	})
}

// Following again after moves were made here: the next automatic re-sync
// applies FPL's state even though FPL shows the same. A pending claim made
// here stays (a following league is played here, docs/adr/0019), so its
// notice has nothing to say.
func TestFollowAgainReplacesMovesMadeHere(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		playHere(t, e, owner, lid)
		w, err := league.SeasonWorld(ctx, e.stats)
		if err != nil {
			t.Fatal(err)
		}
		mine, _ := st.League.TeamOf(owner)
		roster, owned := st.Game.RosterAt(mine.ID, 7), st.Game.OwnerAt(7)
		var add string
		for id, p := range w.Players {
			if _, taken := owned[id]; !taken && p.Position == w.Players[roster[3]].Position {
				add = id
				break
			}
		}
		if _, _, err := waivers.New(e.leagues, e.stats, e.now, nil).CreateClaim(ctx, owner, lid, add, roster[3]); err != nil {
			t.Fatal(err)
		}
		on := true
		leagues := league.NewService(e.leagues, e.now).WithFollowOn(e.svc.StartFollowingTx)
		// The fingerprint is forgotten with the switch, or not at all.
		store := &saveFails{Store: e.svc.Store}
		e.svc.Store = store
		store.forgetFails = true
		if _, err := leagues.Update(ctx, owner, lid, nil, league.SettingsInput{FollowFPL: &on}); err == nil {
			t.Fatal("follow mode turned on without forgetting the fingerprint")
		}
		if l, _ := e.leagues.Get(ctx, lid); l.FollowsFPL() {
			t.Fatal("follow mode on, fingerprint kept")
		}
		store.forgetFails = false
		if _, err := leagues.Update(ctx, owner, lid, nil, league.SettingsInput{FollowFPL: &on}); err != nil {
			t.Fatal(err)
		}
		*e.clock = e.clock.Add(time.Hour)
		res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety})
		if err != nil || res.Unchanged {
			t.Fatalf("follow again = %+v %v", res, err)
		}
		after := e.state(t, lid)
		if len(after.Claims) != 1 || after.Claims[0].Status != league.ClaimPending {
			t.Errorf("claims after = %+v, want the pending one kept", after.Claims)
		}
		if r, _ := e.svc.Store.Sync(ctx, lid); r.Note != "" {
			t.Errorf("notice = %q", r.Note)
		}
		// No commissioner move: only the commissioner's own requests are.
		es, _ := e.leagues.Audit(ctx, lid, 0, 10)
		for _, en := range es {
			if en.Action == league.AuditLeagueResynced {
				t.Errorf("automatic re-sync logged as a commissioner move: %+v", en)
			}
		}
	})
}

// hookBackfill runs fn when a re-sync starts (its backfill step, before it
// takes the league's lock).
type hookBackfill struct{ fn func() }

func (h hookBackfill) MissingFinished(context.Context) ([]int, error) {
	if h.fn != nil {
		h.fn()
	}
	return nil, nil
}
func (hookBackfill) Backfill(context.Context, int) error        { return nil }
func (hookBackfill) Settled(context.Context, int) (bool, error) { return true, nil }

// freeClaim files a waiver claim here for the owner's team.
func freeClaim(t *testing.T, e *env, owner, leagueID string) league.Claim {
	t.Helper()
	st := e.state(t, leagueID)
	w, err := league.SeasonWorld(ctx, e.stats)
	if err != nil {
		t.Fatal(err)
	}
	mine, _ := st.League.TeamOf(owner)
	roster, owned := st.Game.RosterAt(mine.ID, 7), st.Game.OwnerAt(7)
	var add string
	for id, p := range w.Players {
		if _, taken := owned[id]; !taken && p.Position == w.Players[roster[3]].Position {
			add = id
			break
		}
	}
	_, c, err := waivers.New(e.leagues, e.stats, e.now, nil).CreateClaim(ctx, owner, leagueID, add, roster[3])
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A commissioner who turns follow mode off while an automatic re-sync is
// fetching keeps the moves made here since: the re-sync checks follow mode
// again under the league's lock and skips instead of resetting.
func TestFollowSkipsWhenFollowModeIsTurnedOffMidSync(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		if err := e.svc.StartFollowing(ctx, lid); err != nil {
			t.Fatal(err)
		}
		var claim league.Claim
		e.svc.Backfill = hookBackfill{fn: func() {
			playHere(t, e, owner, lid)
			claim = freeClaim(t, e, owner, lid)
		}}
		*e.clock = e.clock.Add(time.Hour)
		res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety})
		if err != nil || !res.Skipped || res.Err != nil {
			t.Fatalf("follow after follow mode was turned off = %+v %v", res, err)
		}
		after := e.state(t, lid)
		if c := after.Claim(claim.ID); c == nil || c.Status != league.ClaimPending {
			t.Errorf("the claim made here = %+v, want pending", c)
		}
		if r, _ := e.svc.Store.Sync(ctx, lid); r.Pending != "" || r.Failures != 0 {
			t.Errorf("record = %+v", r)
		}
	})
}

// An unchanged league turned to play here while the re-sync read FPL: it
// skips, and records nothing (the league no longer follows).
func TestFollowUnchangedSkipsWhenFollowModeIsTurnedOff(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		before, _ := e.svc.Store.Sync(ctx, lid)
		if before == nil || before.Fingerprint == "" {
			t.Fatalf("record after the import = %+v", before)
		}
		store := &racyStore{Store: e.svc.Store, afterSync: func() { playHere(t, e, owner, lid) }}
		e.svc.Store = store
		*e.clock = e.clock.Add(time.Hour)
		res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterTrades})
		if err != nil || !res.Skipped || res.Err != nil {
			t.Fatalf("follow after follow mode was turned off = %+v %v", res, err)
		}
		r, _ := store.Sync(ctx, lid)
		if r.Pending != "" || !r.LastSyncedAt.Equal(*before.LastSyncedAt) || r.LastAttemptAt == nil || !r.LastAttemptAt.Equal(*before.LastAttemptAt) {
			t.Errorf("record = %+v, want as before %+v", r, before)
		}
	})
}

// racyStore lets another worker act between a read of the sync record and
// what follows it.
type racyStore struct {
	mirror.Store
	afterSync func()
}

func (s *racyStore) Sync(ctx context.Context, leagueID string) (*mirror.SyncRecord, error) {
	r, err := s.Store.Sync(ctx, leagueID)
	if f := s.afterSync; f != nil {
		s.afterSync = nil
		f()
	}
	return r, err
}

// Starting to follow (follow mode turned back on) changes only the
// fingerprint and since when the league follows: a re-sync another worker
// marks pending meanwhile stays pending.
func TestStartFollowingKeepsAPendingMark(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		store := &racyStore{Store: e.svc.Store}
		e.svc.Store = store
		at := e.now()
		store.afterSync = func() {
			if ok, err := store.Request(ctx, lid, mirror.PendingResync, at, at.Add(-time.Hour)); err != nil || !ok {
				t.Fatalf("request = %v %v", ok, err)
			}
		}
		if err := e.svc.StartFollowing(ctx, lid); err != nil {
			t.Fatal(err)
		}
		if f := store.afterSync; f != nil { // it read nothing: the request comes after
			store.afterSync = nil
			f()
		}
		r, _ := store.Sync(ctx, lid)
		if r.Fingerprint != "" || r.Pending != mirror.PendingResync || r.RequestedAt == nil || !r.RequestedAt.Equal(at) ||
			r.FollowSince == nil || !r.FollowSince.Equal(e.now()) {
			t.Errorf("record = %+v", r)
		}
	})
}

// A slot that finds the league busy tries again 10 minutes later unless a
// re-sync does its work: a pending check applies nothing, and an FPL step
// (the deadline's picks) needs a re-sync after it. Four tries at most.
func TestFollowBusySlotRetries(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		rec := &recording{}
		e.svc.Sched = rec
		if _, err := e.svc.RequestCheck(ctx, owner, lid); err != nil {
			t.Fatal(err)
		}
		slot := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterDeadline, Gameweek: 7}
		safety := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}
		for _, a := range []mirror.FollowArgs{slot, safety} {
			if res, err := e.svc.Follow(ctx, a); err != nil || !res.Skipped {
				t.Fatalf("follow while a check is pending = %+v %v", res, err)
			}
		}
		want := []mirror.FollowArgs{
			{LeagueID: lid, At: slot.At.Add(10 * time.Minute), Reason: mirror.ReasonBusyRetry, Gameweek: 7, Attempt: 1,
				Origin: mirror.ReasonAfterDeadline},
			{LeagueID: lid, At: safety.At.Add(10 * time.Minute), Reason: mirror.ReasonBusyRetry, Attempt: 1,
				Origin: mirror.ReasonSafety},
		}
		if got := followArgs(rec); !slices.Equal(got, want) {
			t.Fatalf("retries = %+v, want %+v", got, want)
		}
		// The retry of a retry, up to the fourth.
		if _, err := e.svc.Follow(ctx, want[0]); err != nil {
			t.Fatal(err)
		}
		if got := followArgs(rec); len(got) != 3 || got[2].Attempt != 2 || !got[2].At.Equal(slot.At.Add(20*time.Minute)) ||
			got[2].Origin != mirror.ReasonAfterDeadline {
			t.Fatalf("second retry = %+v", got)
		}
		last := want[0]
		last.Attempt = 4
		if _, err := e.svc.Follow(ctx, last); err != nil {
			t.Fatal(err)
		}
		if got := followArgs(rec); len(got) != 3 {
			t.Errorf("retried after the fourth try: %+v", got)
		}
		if err := e.svc.Check(ctx, lid); err != nil {
			t.Fatal(err)
		}

		// A pending re-sync does a safety slot's work; an FPL step still
		// tries again.
		if _, err := e.svc.RequestResync(ctx, owner, lid, true); err != nil {
			t.Fatal(err)
		}
		n := len(followArgs(rec))
		if res, err := e.svc.Follow(ctx, safety); err != nil || !res.Skipped {
			t.Fatalf("follow while a re-sync is pending = %+v %v", res, err)
		}
		if got := followArgs(rec); len(got) != n {
			t.Errorf("a safety slot retried behind a re-sync: %+v", got[n:])
		}
		if _, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now().Add(time.Hour), Reason: mirror.ReasonAfterTrades, Gameweek: 7}); err != nil {
			t.Fatal(err)
		}
		if got := followArgs(rec); len(got) != n+1 || got[n].Origin != mirror.ReasonAfterTrades {
			t.Errorf("an FPL step behind a re-sync = %+v", got[n:])
		}
	})
}

// gameweek is gameweek n of the stored calendar.
func gameweek(t *testing.T, e *env, n int) stats.Gameweek {
	t.Helper()
	gws, err := e.stats.Gameweeks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gws {
		if g.Number == n {
			return g
		}
	}
	t.Fatalf("no gameweek %d", n)
	return stats.Gameweek{}
}

// The deadline's re-sync finds FPL has not published the locked picks yet:
// it tries again 10, 20 and 40 minutes later (matches or not), then
// leaves it to the next slot.
func TestFollowRetriesMissingPicksAfterTheDeadline(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		rec := &recording{}
		e.svc.Sched = rec
		*e.clock = gameweek(t, e, 7).DeadlineAt.Add(10 * time.Minute)
		slot := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterDeadline, Gameweek: 7}
		res, err := e.svc.Follow(ctx, slot)
		if err != nil || res.Err != nil || !res.MissingPicks {
			t.Fatalf("follow without GW7's picks = %+v %v", res, err)
		}
		a := slot
		for i, wait := range []time.Duration{10 * time.Minute, 20 * time.Minute, 40 * time.Minute} {
			want := mirror.FollowArgs{LeagueID: lid, At: a.At.Add(wait), Reason: mirror.ReasonPicksRetry, Gameweek: 7,
				Attempt: i + 1, Origin: mirror.ReasonAfterDeadline}
			got := followArgs(rec)
			if len(got) != i+1 || got[i] != want {
				t.Fatalf("retry %d = %+v, want %+v", i+1, got, want)
			}
			a = want
			*e.clock = a.At
			if res, err := e.svc.Follow(ctx, a); err != nil || !res.MissingPicks {
				t.Fatalf("retry %d = %+v %v", i+1, res, err)
			}
		}
		if got := followArgs(rec); len(got) != 3 {
			t.Errorf("retried after the third: %+v", got)
		}
	})
}

// Only the deadline's re-sync (and its retries) waits for missing picks:
// any other slot that finds them still missing applies what it has and
// schedules nothing (each would cost three more full re-syncs).
func TestFollowRetriesMissingPicksOnlyAfterTheDeadline(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		rec := &recording{}
		e.svc.Sched = rec
		*e.clock = gameweek(t, e, 7).DeadlineAt.Add(3 * time.Hour)
		for _, a := range []mirror.FollowArgs{
			{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterTrades, Gameweek: 8},
			{LeagueID: lid, At: e.now(), Reason: mirror.ReasonRetry, Attempt: 1, Origin: mirror.ReasonAfterTrades},
		} {
			if res, err := e.svc.Follow(ctx, a); err != nil || res.Err != nil || !res.MissingPicks {
				t.Fatalf("%+v without GW7's picks = %+v %v", a, res, err)
			}
		}
		if got := followArgs(rec); len(got) != 0 {
			t.Errorf("picks retries from other slots: %+v", got)
		}
	})
}

// A job that runs late (River busy, the API down for a while) times its
// retries from when it runs, not from its planned time: those would be in
// the past and all fire at once.
func TestFollowRetriesOfALateJobAreFromNow(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		rec := &recording{}
		e.svc.Sched = rec
		last := func() mirror.FollowArgs {
			t.Helper()
			got := followArgs(rec)
			if len(got) == 0 {
				t.Fatal("no retry")
			}
			return got[len(got)-1]
		}
		// Picks: the deadline's re-sync, three hours late.
		*e.clock = gameweek(t, e, 7).DeadlineAt.Add(3 * time.Hour)
		planned := gameweek(t, e, 7).DeadlineAt.Add(10 * time.Minute)
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: planned, Reason: mirror.ReasonAfterDeadline, Gameweek: 7}); err != nil || !res.MissingPicks {
			t.Fatalf("follow = %+v %v", res, err)
		}
		if r := last(); r.Reason != mirror.ReasonPicksRetry || !r.At.Equal(e.now().Add(10*time.Minute)) {
			t.Errorf("picks retry = %+v, want 10 minutes from now", r)
		}
		// Waivers: FPL's run not seen yet.
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: planned, Reason: mirror.ReasonAfterWaivers, Gameweek: 8}); err != nil || !res.WaitingWaivers {
			t.Fatalf("follow = %+v %v", res, err)
		}
		if r := last(); r.Reason != mirror.ReasonWaiverRetry || !r.At.Equal(e.now().Add(30*time.Minute)) {
			t.Errorf("waiver retry = %+v, want 30 minutes from now", r)
		}
		// Busy: a check holds the league.
		if _, err := e.svc.RequestCheck(ctx, owner, lid); err != nil {
			t.Fatal(err)
		}
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: planned, Reason: mirror.ReasonAfterTrades}); err != nil || !res.Skipped {
			t.Fatalf("follow = %+v %v", res, err)
		}
		if r := last(); r.Reason != mirror.ReasonBusyRetry || !r.At.Equal(e.now().Add(10*time.Minute)) {
			t.Errorf("busy retry = %+v, want 10 minutes from now", r)
		}
	})
}

// FPL's trade times are the offer's and the acceptance's; it processes the
// trade at the next waiver deadline. A trade accepted four days ago and
// processed at GW7's waivers two days ago is news.
func TestFollowAnnouncesATradeProcessedDaysAfterItsAcceptance(t *testing.T) {
	pendingEnvs(t, func(t *testing.T, e *env, stage *fplStage) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		notes := &leaguetest.Notes{}
		e.svc.Notify = notes
		*e.clock = gameweek(t, e, 7).WaiverDeadlineAt.Add(50 * time.Hour)
		stage.state = "p"
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}); err != nil || res.Err != nil {
			t.Fatalf("follow = %+v %v", res, err)
		}
		tr := importedTrade(t, e, lid, pendingTrade)
		if tr.Status != league.TradeProcessed || e.now().Sub(*tr.RespondedAt) <= 72*time.Hour {
			t.Fatalf("trade = %+v", tr)
		}
		if !slices.ContainsFunc(notes.Changes, func(c league.Change) bool { return c.Kind == league.ChangeTrade && c.TradeID == tr.ID }) {
			t.Errorf("processed trade not announced: %+v", notes.Changes)
		}
	})
}

// Moves FPL made before the league started following (here: follow mode
// turned back on; on a deploy, migration 26) are not news, though recent:
// members saw them on FPL. The first re-sync announces nothing; a move
// after it, once.
func TestFollowAnnouncesOnlyMovesSinceTheLeagueStartedFollowing(t *testing.T) {
	var old, recent atomic.Bool
	var entry atomic.Int64
	claim := func(id int, added time.Time) string {
		// A claim FPL denied in GW7's run: nobody moves.
		return fmt.Sprintf(`{"added": %q, "element_in": 229, "element_out": 356, "entry": %d, "event": 7, "id": %d, `+
			`"index": 1, "kind": "w", "priority": 1, "result": "di"},`, added.Format(time.RFC3339), entry.Load(), id)
	}
	started := realNow.Add(72 * time.Hour)
	fsys := patchedFS{base: os.DirFS(realDir), patch: map[string]func([]byte) []byte{
		"draft/league/90001/transactions.json": func(b []byte) []byte {
			x := ""
			if old.Load() {
				x += claim(99000001, started.Add(-48*time.Hour))
			}
			if recent.Load() {
				x += claim(99000002, started.Add(time.Hour))
			}
			return bytes.Replace(b, []byte(`"transactions":[`), []byte(`"transactions":[`+x), 1)
		},
	}}
	realEnvsFS(t, fsys, func(t *testing.T, e *env) {
		old.Store(false)
		recent.Store(false)
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		mine, _ := st.League.TeamOf(owner)
		entry.Store(mine.FPLEntryID)
		playHere(t, e, owner, lid)
		old.Store(true) // two days before follow mode is back on, after the import
		*e.clock = started
		on := true
		leagues := league.NewService(e.leagues, e.now).WithFollowOn(e.svc.StartFollowingTx)
		if _, err := leagues.Update(ctx, owner, lid, nil, league.SettingsInput{FollowFPL: &on}); err != nil {
			t.Fatal(err)
		}
		notes := &leaguetest.Notes{}
		e.svc.Notify = notes
		alerts := &sent{}
		e.svc.Alert = alerts
		waiverChanges := func() int {
			return len(slices.DeleteFunc(slices.Clone(notes.Changes), func(c league.Change) bool { return c.Kind != league.ChangeWaivers }))
		}
		*e.clock = started.Add(10 * time.Minute)
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterTrades}); err != nil || res.Err != nil || res.Unchanged {
			t.Fatalf("first follow = %+v %v", res, err)
		}
		if len(alerts.ns) != 0 || waiverChanges() != 0 {
			t.Errorf("moves from before the league followed announced: %+v %+v", alerts.ns, notes.Changes)
		}

		recent.Store(true)
		*e.clock = started.Add(2 * time.Hour)
		for range 2 {
			if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterTrades}); err != nil || res.Err != nil {
				t.Fatalf("follow = %+v %v", res, err)
			}
			*e.clock = e.clock.Add(time.Hour)
		}
		if len(alerts.ns) != 1 || alerts.ns[0].UserID != owner || alerts.ns[0].Type != notifications.WaiverResult || waiverChanges() == 0 {
			t.Errorf("the move after = %+v %+v, want announced once", alerts.ns, notes.Changes)
		}
	})
}

// A server older than follow mode (a rollback, or the old API still up
// during a deploy) saves an imported league's settings without followFpl,
// which turns follow mode off. The planner, at start and hourly, turns it
// back on; a commissioner's switch off is kept, even when an older server
// saved the settings after it.
func TestPlanFollowRestoresFollowModeAnOlderServerDropped(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		if e.pool == nil {
			t.Skip("settings documents are Postgres's")
		}
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		e.svc.Sched = &recording{}
		oldSave := func() {
			t.Helper()
			if _, err := e.pool.Exec(ctx, `INSERT INTO league_settings (league_id, version, settings)
				SELECT league_id, version + 1, settings - 'followFpl' FROM league_settings WHERE league_id = $1
				ORDER BY version DESC LIMIT 1`, lid); err != nil {
				t.Fatal(err)
			}
		}
		follows := func() bool {
			t.Helper()
			l, err := e.leagues.Get(ctx, lid)
			if err != nil {
				t.Fatal(err)
			}
			return l.FollowsFPL()
		}
		oldSave()
		if follows() {
			t.Fatal("follows without the key")
		}
		if _, err := e.svc.PlanFollow(ctx); err != nil {
			t.Fatal(err)
		}
		if !follows() {
			t.Error("follow mode not restored")
		}
		if r, _ := e.svc.Store.Sync(ctx, lid); r.Fingerprint != "" {
			t.Error("the fingerprint survived: moves made meanwhile would stay")
		}
		playHere(t, e, owner, lid)
		if _, err := e.svc.PlanFollow(ctx); err != nil {
			t.Fatal(err)
		}
		if follows() {
			t.Error("the commissioner's switch off was undone")
		}
		// An older server saves the league again after the switch off: the
		// newest settings that have the key say off, so it stays off.
		oldSave()
		if _, err := e.svc.PlanFollow(ctx); err != nil {
			t.Fatal(err)
		}
		if follows() {
			t.Error("follow mode restored over the commissioner's switch off")
		}
		// It stores the key (off), so the next run has nothing to repair.
		versions := func() (n int) {
			t.Helper()
			if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM league_settings WHERE league_id = $1`, lid).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		n := versions()
		if _, err := e.svc.PlanFollow(ctx); err != nil {
			t.Fatal(err)
		}
		if versions() != n || follows() {
			t.Errorf("settings versions %d → %d", n, versions())
		}
	})
}

// saveFails is a store whose sync record writes fail while fail is set.
type saveFails struct {
	mirror.Store
	fail        atomic.Bool
	forgetFails bool
}

func (s *saveFails) StartFollowing(ctx context.Context, tx any, leagueID string, at time.Time) error {
	if s.forgetFails {
		return errors.New("database down")
	}
	return s.Store.StartFollowing(ctx, tx, leagueID, at)
}

func (s *saveFails) Matched(ctx context.Context, tx any, leagueID string, at time.Time) error {
	if s.fail.Load() {
		return errors.New("database down")
	}
	return s.Store.Matched(ctx, tx, leagueID, at)
}

func (s *saveFails) SaveSync(ctx context.Context, r mirror.SyncRecord) error {
	if s.fail.Load() {
		return errors.New("database down")
	}
	return s.Store.SaveSync(ctx, r)
}

// A failure that cannot even be recorded goes back to River, which runs
// the job again: that run must find the pending mark free.
func TestFollowGivesThePendingMarkBackWhenRiverRetries(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		store := &saveFails{Store: e.svc.Store}
		e.svc.Store = store
		store.fail.Store(true)
		*e.clock = e.clock.Add(time.Hour)
		a := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}
		if _, err := e.svc.Follow(ctx, a); err == nil {
			t.Fatal("follow with the database down returned no error")
		}
		store.fail.Store(false)
		if r, _ := store.Sync(ctx, lid); r.Pending != "" {
			t.Errorf("pending mark kept: %+v", r)
		}
		if res, err := e.svc.Follow(ctx, a); err != nil || res.Skipped {
			t.Errorf("River's retry = %+v %v", res, err)
		}
	})
}

// unfinished is stats with some gameweeks not finished yet.
type unfinished struct {
	stats.Repo
	gws map[int]bool
}

func (u *unfinished) Gameweeks(ctx context.Context) ([]stats.Gameweek, error) {
	gws, err := u.Repo.Gameweeks(ctx)
	for i := range gws {
		if u.gws[gws[i].Number] {
			gws[i].Finished = false
		}
	}
	return gws, err
}

// leagueTxHook runs fn when a league transaction starts, and after when
// it ended.
type leagueTxHook struct {
	league.Repo
	fn, after func()
}

func (h leagueTxHook) Tx(ctx context.Context, fn func(tx league.Tx) error) error {
	if h.fn != nil {
		h.fn()
	}
	err := h.Repo.Tx(ctx, fn)
	if h.after != nil {
		h.after()
	}
	return err
}

// The commissioner turns follow mode off, makes a move and turns it back on
// while a re-sync finishes (after it applied FPL's state): the re-sync does
// not store its fingerprint over the one the switch forgot, so the next
// re-sync applies FPL's state again (keeping the pending claim: a following
// league is played here, docs/adr/0019).
func TestFollowKeepsAFingerprintForgottenMidSync(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		if err := e.svc.StartFollowing(ctx, lid); err != nil {
			t.Fatal(err)
		}
		on := true
		leagues := league.NewService(e.leagues, e.now).WithFollowOn(e.svc.StartFollowingTx)
		var claim league.Claim
		done := false
		e.svc.Leagues = leagueTxHook{Repo: e.leagues, after: func() {
			if done {
				return
			}
			done = true
			playHere(t, e, owner, lid)
			claim = freeClaim(t, e, owner, lid)
			*e.clock = e.clock.Add(time.Minute)
			if _, err := leagues.Update(ctx, owner, lid, nil, league.SettingsInput{FollowFPL: &on}); err != nil {
				t.Fatal(err)
			}
		}}
		*e.clock = e.clock.Add(time.Hour)
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterTrades}); err != nil || res.Err != nil || res.Unchanged {
			t.Fatalf("follow = %+v %v", res, err)
		}
		e.svc.Leagues = e.leagues
		if r, _ := e.svc.Store.Sync(ctx, lid); r.Fingerprint != "" {
			t.Error("the re-sync stored its fingerprint over the switch's forget")
		}
		*e.clock = e.clock.Add(time.Hour)
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterTrades}); err != nil || res.Unchanged {
			t.Fatalf("next follow = %+v %v", res, err)
		}
		if c := e.state(t, lid).Claim(claim.ID); c == nil || c.Status != league.ClaimPending {
			t.Errorf("the claim made while follow mode was off = %+v, want it kept", c)
		}
	})
}

// The fingerprint is of the world the picks were read in: a gameweek that
// finishes while the re-sync applies them (its picks read unfinished, so
// before FPL reorders them) is fetched again by the next one.
func TestFollowFingerprintsTheWorldThePicksWereReadIn(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		if err := e.svc.StartFollowing(ctx, lid); err != nil {
			t.Fatal(err)
		}
		u := &unfinished{Repo: e.stats, gws: map[int]bool{realGameweeks: true}}
		e.svc.Stats = u
		e.svc.Leagues = leagueTxHook{Repo: e.leagues, fn: func() { u.gws = nil }} // it finishes now
		*e.clock = e.clock.Add(time.Hour)
		a := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}
		if res, err := e.svc.Follow(ctx, a); err != nil || res.Err != nil || res.Unchanged {
			t.Fatalf("follow = %+v %v", res, err)
		}
		e.svc.Leagues = e.leagues
		if res, err := e.svc.Follow(ctx, a); err != nil || res.Unchanged {
			t.Errorf("follow after the gameweek finished = %+v %v, want its picks read again", res, err)
		}
	})
}

// Every gameweek whose picks can still change counts: an older one that
// finishes late (FPL reorders its picks) is fetched again, even while a
// newer one is still on.
func TestFollowFingerprintsEveryUnfinishedGameweek(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		if err := e.svc.StartFollowing(ctx, lid); err != nil {
			t.Fatal(err)
		}
		u := &unfinished{Repo: e.stats, gws: map[int]bool{realGameweeks - 1: true, realGameweeks: true}}
		e.svc.Stats = u
		*e.clock = e.clock.Add(time.Hour)
		a := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}
		if res, err := e.svc.Follow(ctx, a); err != nil || res.Err != nil || res.Unchanged {
			t.Fatalf("follow = %+v %v", res, err)
		}
		delete(u.gws, realGameweeks-1)
		if res, err := e.svc.Follow(ctx, a); err != nil || res.Unchanged {
			t.Errorf("follow after GW%d finished = %+v %v, want its picks read again", realGameweeks-1, res, err)
		}
	})
}

// A safety re-sync planned outside matches skips if matches are on when
// it runs (a kickoff moved), and so does its failure retry, which keeps
// its slot's reason; an FPL step runs anyway.
func TestFollowSafetySlotSkipsWhileMatchesAreOn(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		fx, err := e.stats.Fixtures(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var kick time.Time
		for _, f := range fx {
			if f.KickoffAt != nil && f.KickoffAt.After(e.now()) && (kick.IsZero() || f.KickoffAt.Before(kick)) {
				kick = *f.KickoffAt
			}
		}
		if kick.IsZero() {
			t.Fatal("no kickoff ahead")
		}
		*e.clock = kick.Add(30 * time.Minute)
		for _, a := range []mirror.FollowArgs{
			{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety},
			{LeagueID: lid, At: e.now(), Reason: mirror.ReasonRetry, Attempt: 1, Origin: mirror.ReasonSafety},
		} {
			if res, err := e.svc.Follow(ctx, a); err != nil || !res.Skipped {
				t.Errorf("%+v during matches = %+v %v", a, res, err)
			}
		}
		if r, _ := e.svc.Store.Sync(ctx, lid); r.LastAttemptAt != nil && !r.LastAttemptAt.Before(kick) {
			t.Errorf("a safety re-sync ran during matches: %+v", r)
		}
		if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterDeadline, Gameweek: 7}); err != nil || res.Skipped {
			t.Errorf("FPL step during matches = %+v %v", res, err)
		}
	})
}

// A re-sync that applied FPL's moves and then failed (here: its sync record
// could not be written) has its retry announce them, though the retry
// applies nothing new.
func TestFollowAnnouncesAfterAFailedRetry(t *testing.T) {
	pendingEnvs(t, func(t *testing.T, e *env, stage *fplStage) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		notes := &leaguetest.Notes{}
		e.svc.Notify = notes
		store := &saveFails{Store: e.svc.Store}
		e.svc.Store = store
		stage.state = "p"
		*e.clock = e.clock.Add(time.Hour)
		a := mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety}
		store.fail.Store(true)
		if _, err := e.svc.Follow(ctx, a); err == nil {
			t.Fatal("follow with the sync record failing returned no error")
		}
		store.fail.Store(false)
		tr := importedTrade(t, e, lid, pendingTrade)
		if tr.Status != league.TradeProcessed {
			t.Fatalf("trade not applied by the failed run: %+v", tr)
		}
		if res, err := e.svc.Follow(ctx, a); err != nil || res.Err != nil {
			t.Fatalf("River's retry = %+v %v", res, err)
		}
		if !slices.ContainsFunc(notes.Changes, func(c league.Change) bool { return c.Kind == league.ChangeTrade && c.TradeID == tr.ID }) {
			t.Errorf("processed trade not announced after the retry: %+v", notes.Changes)
		}
	})
}

// A follow job whose time runs out (FPL slow) fails like any other: the
// failure is recorded and retried with backoff, and River is not asked to
// run it again (only a shutdown is).
func TestFollowTimeoutIsAFailure(t *testing.T) {
	realEnvs(t, func(t *testing.T, e *env) {
		_, st, _ := importReal(t, e)
		lid := st.League.ID
		e.svc.Sched = &recording{}
		if err := e.svc.StartFollowing(ctx, lid); err != nil {
			t.Fatal(err)
		}
		// The deadline passes mid-run, once it has taken the league.
		jctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		e.svc.Backfill = hookBackfill{fn: func() { <-jctx.Done() }}
		*e.clock = e.clock.Add(20 * time.Minute)
		res, err := e.svc.Follow(jctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonSafety})
		if err != nil || res.Err == nil {
			t.Fatalf("follow that timed out = %+v %v", res, err)
		}
		if r, _ := e.svc.Store.Sync(ctx, lid); r.Failures != 1 || r.RetryAt == nil || r.Pending != "" {
			t.Errorf("record = %+v", r)
		}
	})
}

// In a league that follows FPL Draft, the league's own waiver run here
// announced its claims (docs/adr/0019): FPL Draft's entry of the same
// claim (team, player in, gameweek) is not announced again, and a result
// that differs (won here, denied on FPL) is told by the undo notice only.
func TestFollowDoesNotAnnounceFPLWaiversRunHereToo(t *testing.T) {
	var claimed atomic.Bool
	var entry, elIn, elOut atomic.Int64
	fsys := patchedFS{base: os.DirFS(realDir), patch: map[string]func([]byte) []byte{
		"draft/league/90001/transactions.json": func(b []byte) []byte {
			if !claimed.Load() {
				return b
			}
			x := fmt.Sprintf(`{"added": %q, "element_in": %d, "element_out": %d, "entry": %d, "event": 7, "id": 99000001, `+
				`"index": 1, "kind": "w", "priority": 1, "result": "di"}`, realNow.Add(2*time.Hour).Format(time.RFC3339),
				elIn.Load(), elOut.Load(), entry.Load())
			return bytes.Replace(b, []byte(`"transactions":[`), []byte(`"transactions":[`+x+`,`), 1)
		},
	}}
	realEnvsFS(t, fsys, func(t *testing.T, e *env) {
		claimed.Store(false)
		owner, st, _ := importReal(t, e)
		lid := st.League.ID
		mine, _ := st.League.TeamOf(owner)
		entry.Store(mine.FPLEntryID)
		players, err := e.stats.ExternalIDs(ctx, mirror.Provider, "player")
		if err != nil {
			t.Fatal(err)
		}
		// A player nobody holds for one of mine, by FPL element id (the
		// stats map players by FPL code).
		raw, err := os.ReadFile(realDir + "/bootstrap-static.json")
		if err != nil {
			t.Fatal(err)
		}
		var boot struct {
			Elements []struct{ ID, Code int64 }
		}
		if err := json.Unmarshal(raw, &boot); err != nil {
			t.Fatal(err)
		}
		element := map[string]int64{}
		for _, el := range boot.Elements {
			element[strconv.FormatInt(el.Code, 10)] = el.ID
		}
		ext := map[string]int64{}
		for code, id := range players {
			ext[id] = element[code]
		}
		out := st.Game.RosterAt(mine.ID, 7)[0]
		owned := st.Game.OwnerAt(7)
		var in string
		for id := range ext {
			if _, ok := owned[id]; !ok && (in == "" || id < in) {
				in = id
			}
		}
		elIn.Store(ext[in])
		elOut.Store(ext[out])
		// Won here in GW7's run.
		err = e.leagues.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, lid)
			if err != nil {
				return err
			}
			st.NewTxns = append(st.NewTxns, league.Txn{ID: ids.New("txn"), Kind: league.TxnWaiver, Gameweek: 7,
				OccurredAt: realNow.Add(time.Hour), TeamID: mine.ID, PlayerIn: in, PlayerOut: out, Approved: true, Priority: 1,
				FollowState: league.TradeExecutedInApp})
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}
		alerts := &sent{}
		e.svc.Alert = alerts
		claimed.Store(true)
		*e.clock = realNow.Add(3 * time.Hour)
		for range 2 {
			if res, err := e.svc.Follow(ctx, mirror.FollowArgs{LeagueID: lid, At: e.now(), Reason: mirror.ReasonAfterTrades}); err != nil || res.Err != nil {
				t.Fatalf("follow = %+v %v", res, err)
			}
			*e.clock = e.clock.Add(time.Hour)
		}
		var got []string
		for _, n := range alerts.ns {
			got = append(got, n.UserID+" "+string(n.Type))
		}
		if want := []string{owner + " " + string(notifications.FollowSyncUndone)}; !slices.Equal(got, want) {
			t.Errorf("notices = %v, want %v", got, want)
		}
		txns, err := e.leagues.Transactions(ctx, lid)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(txns, func(x league.Txn) bool {
			return x.Kind == league.TxnWaiver && x.FollowState == "" && x.TeamID == mine.ID && x.PlayerIn == in && x.Gameweek == 7 && x.Quiet
		}) {
			t.Errorf("FPL's entry of the claim is not kept quiet: %+v", txns)
		}
	})
}
