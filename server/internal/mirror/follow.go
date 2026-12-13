package mirror

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/notifications"
	"github.com/aatrey56/myfantasyprem/server/internal/provider"
	"github.com/aatrey56/myfantasyprem/server/internal/stats"
)

// A league that follows FPL Draft (league.League.FollowsFPL) is played
// here and kept in step with FPL Draft (docs/adr/0018, 0019): automatic
// re-syncs, scheduled from the FPL calendar, make it match FPL Draft and
// settle the moves made here.

// FollowArgs is an automatic re-sync of a league that follows FPL Draft,
// at a slot of the FPL calendar or a retry. The slot's time is part of the
// arguments, so each slot is its own unique job (River refuses a second
// one with the same arguments, across restarts too).
type FollowArgs struct {
	LeagueID string    `json:"leagueId"`
	At       time.Time `json:"at"`
	Reason   string    `json:"reason"`
	// Gameweek is the gameweek whose waiver run an after_waivers slot (and
	// its retries) waits for.
	Gameweek int `json:"gameweek,omitempty"`
	// Attempt numbers the retries of a slot (0: the slot itself).
	Attempt int `json:"attempt,omitempty"`
	// Origin is the reason of the slot a retry comes from ("" on the slot
	// itself), so a retry still does what its slot was for.
	Origin string `json:"origin,omitempty"`
}

// origin is the reason of the slot a job comes from.
func origin(a FollowArgs) string { return cmp.Or(a.Origin, a.Reason) }

// Kind names the job.
func (FollowArgs) Kind() string { return "fpl_follow_sync" }

// FollowPlanArgs is the hourly planner of automatic re-syncs.
type FollowPlanArgs struct{}

// Kind names the job.
func (FollowPlanArgs) Kind() string { return "fpl_follow_plan" }

// Automatic re-sync reasons (FollowArgs.Reason), besides
// ReasonAfterWaivers and ReasonAfterDeadline.
const (
	ReasonAfterTrades = "after_trade_deadline"
	ReasonSafety      = "safety"
	// ReasonWaiverRetry: FPL had not run the gameweek's waivers yet.
	ReasonWaiverRetry = "waiver_retry"
	// ReasonRetry: the re-sync failed.
	ReasonRetry = "retry"
	// ReasonBusyRetry: another re-sync or check held the league.
	ReasonBusyRetry = "busy_retry"
	// ReasonPicksRetry: FPL had not published every lineup of the
	// gameweek just locked.
	ReasonPicksRetry = "picks_retry"
)

// The automatic re-sync calendar (docs/adr/0018).
const (
	// afterTrades: FPL Draft takes trades up to its trade deadline (the
	// deadline −48 hours), then shows the accepted ones waiting.
	afterTrades = 10 * time.Minute
	// FPL processes accepted trades and then waivers at the waiver
	// deadline (afterWaivers); the deadline locks lineups and FPL publishes
	// the picks soon after (afterDeadline).

	// safetyEvery is the low-frequency re-sync that catches anything else
	// (a trade processed at another time, a commissioner's change on FPL),
	// at fixed UTC times (00:00, 03:00, …) so each is planned once.
	safetyEvery = 3 * time.Hour
	// A safety re-sync this close to another slot is not needed.
	slotGap = 30 * time.Minute
	// A safety re-sync never runs while matches are on: from liveBefore
	// before a kickoff to liveAfter after it (full time and a margin).
	// Live scores come from the stats poller.
	liveBefore = 15 * time.Minute
	liveAfter  = fullTime + 15*time.Minute
	// waiverRetryEvery and waiverRetries: a waiver slot that finds FPL's
	// run not done yet tries again, up to two hours later.
	waiverRetryEvery = 30 * time.Minute
	waiverRetries    = 4
	// busyRetryEvery and busyRetries: a slot that finds another re-sync or
	// check holding the league tries again, past the 30 minutes after
	// which a crashed one's mark is stale.
	busyRetryEvery = 10 * time.Minute
	busyRetries    = 4
	// picksRetryBase and picksRetries: a re-sync that finds a seat's picks
	// of the gameweek just locked missing (FPL publishes them some minutes
	// after the deadline) tries again 10, 20 and 40 minutes later, matches
	// or not: until then that team plays its last gameweek's lineup.
	picksRetryBase = 10 * time.Minute
	picksRetries   = 3
	// A failed re-sync is retried after retryBase, doubling to retryMax,
	// at most maxRetries times in a row; the next slot covers it after.
	retryBase  = 5 * time.Minute
	retryMax   = 2 * time.Hour
	maxRetries = 6
	// lateBy: a job that runs later than this after its planned time counts
	// its retries from when it runs (retryFrom).
	lateBy = time.Minute
	// notifyWithin: FPL's moves older than this when a re-sync first sees
	// them (a league that stopped following for a while) are not news.
	notifyWithin = 72 * time.Hour
)

// errNotFollowing: the league stopped following FPL Draft while an
// automatic re-sync ran; it skips.
var errNotFollowing = errors.New("mirror: the league no longer follows FPL Draft")

// FollowSlot is one planned automatic re-sync.
type FollowSlot struct {
	At       time.Time
	Reason   string
	Gameweek int
}

// FollowTimes lists the automatic re-syncs the FPL calendar calls for in
// [from, to): after each gameweek's trade deadline, waiver run and
// deadline (each run even while matches are on), and every safetyEvery
// outside matches and away from those. Slots at the same moment run once
// (the first reason wins, by that order); the result is in time order.
func FollowTimes(gws []stats.Gameweek, fixtures []stats.Fixture, from, to time.Time) []FollowSlot {
	var out []FollowSlot
	add := func(at time.Time, reason string, gw int) {
		if at.IsZero() || at.Before(from) || !at.Before(to) {
			return
		}
		if slices.ContainsFunc(out, func(s FollowSlot) bool { return s.At.Equal(at) }) {
			return
		}
		out = append(out, FollowSlot{At: at.UTC(), Reason: reason, Gameweek: gw})
	}
	for _, g := range gws {
		if !g.TradeDeadlineAt.IsZero() {
			add(g.TradeDeadlineAt.Add(afterTrades), ReasonAfterTrades, g.Number)
		}
		if !g.WaiverDeadlineAt.IsZero() {
			add(g.WaiverDeadlineAt.Add(afterWaivers), ReasonAfterWaivers, g.Number)
		}
		if !g.DeadlineAt.IsZero() {
			add(g.DeadlineAt.Add(afterDeadline), ReasonAfterDeadline, g.Number)
		}
	}
	needed := slices.Clone(out)
	for at := from.Truncate(safetyEvery); at.Before(to); at = at.Add(safetyEvery) {
		if Live(fixtures, at) || slices.ContainsFunc(needed, func(s FollowSlot) bool {
			return s.At.Sub(at).Abs() < slotGap
		}) {
			continue
		}
		add(at, ReasonSafety, 0)
	}
	slices.SortStableFunc(out, func(a, b FollowSlot) int { return a.At.Compare(b.At) })
	return out
}

// Live reports whether matches may be on at t: within liveBefore of a
// kickoff or liveAfter after it.
func Live(fixtures []stats.Fixture, t time.Time) bool {
	return slices.ContainsFunc(fixtures, func(f stats.Fixture) bool {
		return f.KickoffAt != nil && !t.Before(f.KickoffAt.Add(-liveBefore)) && t.Before(f.KickoffAt.Add(liveAfter))
	})
}

// NextFollowSync is the next slot at or after now (within a week), or nil.
func NextFollowSync(gws []stats.Gameweek, fixtures []stats.Fixture, now time.Time) *time.Time {
	slots := FollowTimes(gws, fixtures, now, now.Add(7*24*time.Hour))
	if len(slots) == 0 {
		return nil
	}
	return &slots[0].At
}

// autoOff reports whether the operator turned re-syncs off for the league
// (FPL_RESYNC_DISABLED_LEAGUES): the automatic ones too.
func (s *Service) autoOff(leagueID string) bool { return slices.Contains(s.ResyncDisabled, leagueID) }

// following loads the league when it is in season, follows FPL Draft and
// may re-sync automatically; nil otherwise.
func (s *Service) following(ctx context.Context, leagueID string) (*league.League, error) {
	l, err := s.Leagues.Get(ctx, leagueID)
	if err != nil || l == nil || !l.FollowsFPL() || l.Status != league.StatusInSeason || s.autoOff(leagueID) {
		return nil, err
	}
	return l, nil
}

// PlanFollow schedules the automatic re-syncs of every league that follows
// FPL Draft for the next shadowAhead (FollowTimes). It returns how many it
// scheduled; the hourly job runs it, so slots already planned are skipped
// (here for the in-memory scheduler, by River's uniqueness on Postgres).
func (s *Service) PlanFollow(ctx context.Context) (int, error) {
	if s.Sched == nil {
		return 0, nil
	}
	s.restoreFollow(ctx)
	now := s.now()
	gws, err := s.Stats.Gameweeks(ctx)
	if err != nil {
		return 0, err
	}
	fixtures, err := s.Stats.Fixtures(ctx)
	if err != nil {
		return 0, err
	}
	slots := FollowTimes(gws, fixtures, now, now.Add(shadowAhead))
	if len(slots) == 0 {
		return 0, nil
	}
	ids, err := s.Leagues.LeaguesWithStatus(ctx, league.StatusInSeason)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		l, err := s.following(ctx, id)
		if err != nil {
			return n, err
		}
		if l == nil {
			continue
		}
		for _, sl := range slots {
			ok, err := s.scheduleFollow(ctx, FollowArgs{LeagueID: id, At: sl.At, Reason: sl.Reason, Gameweek: sl.Gameweek})
			if err != nil {
				return n, err
			}
			if ok {
				n++
			}
		}
	}
	return n, nil
}

// FollowRestorer turns follow mode back on for imported leagues whose
// settings an older server saved without it (league.Postgres).
type FollowRestorer interface {
	RestoreFollowFPL(ctx context.Context) ([]string, error)
}

// restoreFollow repairs, at start and hourly (the planner), the imported
// leagues an older server turned follow mode off in by saving their
// settings without it (docs/RUNBOOK.md: deploy with the old API stopped).
func (s *Service) restoreFollow(ctx context.Context) {
	r, ok := s.Leagues.(FollowRestorer)
	if !ok {
		return
	}
	ids, err := r.RestoreFollowFPL(ctx)
	if err != nil {
		s.log().ErrorContext(ctx, "follow mode self-check failed", "err", err)
		return
	}
	for _, id := range ids {
		s.log().ErrorContext(ctx, "follow mode was lost (settings saved by an older server); turned back on: deploy with the old API stopped",
			"league", id)
		// Moves were made here meanwhile: the next re-sync replaces them.
		if err := s.StartFollowing(ctx, id); err != nil {
			s.log().ErrorContext(ctx, "follow mode self-check: start following", "league", id, "err", err)
		}
	}
}

// scheduleFollow schedules a once; false when this process already did.
func (s *Service) scheduleFollow(ctx context.Context, a FollowArgs) (bool, error) {
	if s.Sched == nil {
		return false, nil
	}
	if _, seen := s.planned.LoadOrStore(a, true); seen {
		return false, nil
	}
	if err := s.Sched.ScheduleTx(ctx, nil, a, a.At); err != nil {
		s.planned.Delete(a)
		return false, err
	}
	return true, nil
}

// FollowResult is what an automatic re-sync did.
type FollowResult struct {
	// Skipped: the league no longer follows FPL Draft (or is not in
	// season, or the operator turned re-syncs off), or a re-sync or check
	// was already queued or running.
	Skipped bool
	// Unchanged: FPL showed what the last re-sync applied; nothing was
	// written but the sync record.
	Unchanged bool
	// WaitingWaivers: a waiver slot found FPL's run not done yet (a retry
	// is scheduled).
	WaitingWaivers bool
	// MissingPicks: a seat's picks of the gameweek just locked were not
	// public yet (the deadline's re-sync schedules a retry).
	MissingPicks bool
	// missingGW is that gameweek.
	missingGW int
	// Err is why it failed (a retry is scheduled); the league kept its
	// state.
	Err error
}

// Follow is the automatic re-sync job (docs/adr/0018). It takes the
// league's one pending re-sync (a commissioner's re-sync or check already
// queued or running does the work instead), reads FPL's league endpoints
// and, when they are what the last re-sync applied, records that the
// league still matches FPL; otherwise it re-syncs the league as the
// commissioner's re-sync does. A waiver slot that finds FPL's run not done
// yet tries again later; a failure (a timeout included) is recorded for
// the commissioner and retried with backoff. Only a shutdown, or an error
// recording a failure, is returned as an error (River runs the job again,
// a few times: followMaxAttempts).
func (s *Service) Follow(ctx context.Context, a FollowArgs) (FollowResult, error) {
	l, err := s.following(ctx, a.LeagueID)
	if err != nil || l == nil {
		return FollowResult{Skipped: true}, err
	}
	now := s.now()
	// A safety re-sync (or its retry) never runs while matches are on,
	// checked now: a kickoff may have moved since it was planned.
	if origin(a) == ReasonSafety && a.Reason != ReasonPicksRetry {
		fixtures, err := s.Stats.Fixtures(ctx)
		if err != nil {
			return FollowResult{}, err
		}
		if Live(fixtures, now) {
			s.log().InfoContext(ctx, "automatic re-sync skipped: matches are on", "league", l.ID, "reason", a.Reason)
			return FollowResult{Skipped: true}, nil
		}
	}
	ok, err := s.Store.Request(ctx, l.ID, PendingResync, now, now.Add(-staleRequest))
	if err != nil {
		return FollowResult{}, err
	}
	if !ok {
		return FollowResult{Skipped: true}, s.busy(ctx, a)
	}
	res, err := s.follow(ctx, l, a, now)
	if errors.Is(err, errNotFollowing) {
		s.log().InfoContext(ctx, "automatic re-sync skipped: the league stopped following FPL Draft", "league", l.ID)
		return FollowResult{Skipped: true}, s.release(ctx, l.ID, now)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			// Shutting down: give the pending mark back so River's retry
			// of this job can take it.
			_ = s.release(context.WithoutCancel(ctx), l.ID, now)
			return res, ctx.Err()
		}
		if ctx.Err() != nil {
			// The job's time ran out (FPL slow): a failure like any other,
			// recorded and retried with backoff, not River's 25 attempts.
			ctx = context.WithoutCancel(ctx)
		}
		res.Err = err
		if ferr := s.failed(ctx, l.ID, a, err); ferr != nil {
			// Not recorded (the database?): River runs the job again, and
			// must find the pending mark free, not held by this run.
			if rerr := s.release(ctx, l.ID, now); rerr != nil {
				s.log().ErrorContext(ctx, "automatic re-sync: give the pending mark back", "league", l.ID, "err", rerr)
			}
			return res, ferr
		}
		return res, nil
	}
	if res.WaitingWaivers {
		s.retryWaivers(ctx, a)
	}
	if res.MissingPicks {
		s.picksMissing(ctx, a, res.missingGW)
	}
	s.log().InfoContext(ctx, "automatic re-sync", "league", l.ID, "reason", a.Reason, "unchanged", res.Unchanged,
		"waiting_waivers", res.WaitingWaivers, "missing_picks", res.MissingPicks)
	return res, nil
}

// follow reads FPL and re-syncs the league unless nothing changed.
func (s *Service) follow(ctx context.Context, l *league.League, a FollowArgs, now time.Time) (FollowResult, error) {
	var res FollowResult
	w, err := s.world(ctx, now)
	if err != nil {
		return res, err
	}
	snap, err := s.fetchLeague(ctx, l.FPLLeagueID, w, now, nil)
	if err != nil {
		return res, err
	}
	if waiverSlot(a) {
		res.WaitingWaivers = !s.waiversRan(ctx, snap, a.Gameweek)
	}
	rec, err := s.Store.Sync(ctx, l.ID)
	if err != nil {
		return res, err
	}
	if rec == nil || rec.FollowSince == nil {
		// Not known since when the league follows FPL Draft (it should
		// be: import, switch, migration 26): from now, so the moves FPL
		// made before are not announced.
		if err := s.StartFollowing(ctx, l.ID); err != nil {
			return res, err
		}
		rec = nil
	}
	if fp := fingerprint(snap, w, now, false); rec != nil && rec.Fingerprint != "" && rec.Fingerprint == fp {
		res.Unchanged = true
		// Nothing to apply; the notices an earlier sync did not send go
		// now (docs/adr/0019).
		s.notifySettled(ctx, l.ID)
		s.notifyUndoneMoves(ctx, l.ID, nil, s.now())
		// Recorded under the league's lock, only while it still follows FPL
		// Draft (turned off meanwhile: it skips, as a re-sync would).
		return res, s.Leagues.Tx(ctx, func(tx league.Tx) error {
			cur, err := tx.Load(ctx, l.ID)
			if err != nil {
				return err
			}
			if cur == nil || !cur.FollowsFPL() {
				return errNotFollowing
			}
			return s.Store.Matched(ctx, tx.Raw(), l.ID, now)
		})
	}
	if _, err = s.refresh(ctx, l.ID, refreshOpts{pre: &fetched{w: w, snap: snap}, auto: true}); err != nil {
		return res, err
	}
	res.missingGW = s.missingPicks(ctx, l.ID, snap, w, now)
	res.MissingPicks = res.missingGW > 0
	return res, nil
}

// missingPicks returns the newest gameweek whose deadline has passed when
// a seat's picks of it are missing from snap (0: none). A seat missing an
// older gameweek's (FPL never published them) is logged once: each re-sync
// fetches them again (no fingerprint is stored without them).
func (s *Service) missingPicks(ctx context.Context, leagueID string, snap *Snapshot, w *league.World, now time.Time) int {
	gws := pickGameweeks(snap.Details, w, now)
	if len(gws) == 0 {
		return 0
	}
	last, missing := gws[len(gws)-1], false
	for _, e := range realSeats(snap.Details) {
		for _, gw := range gws {
			if snap.Picks[e.ExternalID][gw] != nil {
				continue
			}
			if gw == last {
				missing = true
			} else if _, seen := s.missingLogged.LoadOrStore(leagueID+"/"+e.ExternalID+"/"+strconv.Itoa(gw), true); !seen {
				s.log().WarnContext(ctx, "automatic re-sync: FPL has no picks for a past gameweek; every re-sync applies in full",
					"league", leagueID, "entry", e.EntryID, "gameweek", gw)
			}
		}
	}
	if !missing {
		return 0
	}
	return last
}

// picksMissing handles a re-sync that found the picks of gameweek gw (the
// newest locked) missing. The deadline's re-sync and its retries try
// again (retryPicks); any other slot leaves it to them and logs the gap
// once: each of its retries would be a full re-sync.
func (s *Service) picksMissing(ctx context.Context, a FollowArgs, gw int) {
	if origin(a) == ReasonAfterDeadline {
		s.retryPicks(ctx, a)
		return
	}
	if _, seen := s.missingLogged.LoadOrStore(a.LeagueID+"/latest/"+strconv.Itoa(gw), true); !seen {
		s.log().WarnContext(ctx, "automatic re-sync: FPL's picks of the gameweek just locked still missing; every re-sync applies in full until they show",
			"league", a.LeagueID, "gameweek", gw, "reason", a.Reason)
	}
}

// retryPicks schedules the next try for the gameweek's missing picks,
// picksRetryBase after this one and doubling, picksRetries times.
func (s *Service) retryPicks(ctx context.Context, a FollowArgs) {
	n := 1
	if a.Reason == ReasonPicksRetry {
		n = a.Attempt + 1
	}
	if n > picksRetries {
		s.log().WarnContext(ctx, "automatic re-sync: FPL's picks still missing; the next slot fetches them", "league", a.LeagueID)
		return
	}
	s.retry(ctx, FollowArgs{LeagueID: a.LeagueID, At: s.retryFrom(a).Add(picksRetryBase << (n - 1)), Reason: ReasonPicksRetry,
		Gameweek: a.Gameweek, Attempt: n, Origin: origin(a)})
}

// release gives back the pending mark this run took at at, unless
// another request took it since (a stale mark).
func (s *Service) release(ctx context.Context, leagueID string, at time.Time) error {
	return s.Store.Release(ctx, leagueID, PendingResync, at)
}

func waiverSlot(a FollowArgs) bool {
	return (origin(a) == ReasonAfterWaivers || a.Reason == ReasonWaiverRetry) && a.Gameweek > 0
}

// busy handles a slot that found another re-sync or check holding the
// league. A re-sync does a safety slot's work; anything else tries again
// shortly: a check applies nothing, a re-sync may run before what an FPL
// step waits for (its waivers, its picks), and a crashed job's mark holds
// until it is stale.
func (s *Service) busy(ctx context.Context, a FollowArgs) error {
	rec, err := s.Store.Sync(ctx, a.LeagueID)
	if err != nil {
		return err
	}
	pending := ""
	if rec != nil {
		pending = rec.Pending
	}
	s.log().InfoContext(ctx, "automatic re-sync: another re-sync or check holds the league", "league", a.LeagueID,
		"reason", a.Reason, "pending", pending)
	switch {
	case waiverSlot(a):
		// Keep waiting for FPL's run.
		s.retryWaivers(ctx, a)
	case pending == PendingResync && origin(a) == ReasonSafety:
		// That re-sync does this one's work.
	case a.Reason == ReasonBusyRetry && a.Attempt >= busyRetries:
		s.log().WarnContext(ctx, "automatic re-sync: the league stayed busy; the next slot covers it", "league", a.LeagueID)
	default:
		n := 1
		if a.Reason == ReasonBusyRetry {
			n = a.Attempt + 1
		}
		s.retry(ctx, FollowArgs{LeagueID: a.LeagueID, At: s.retryFrom(a).Add(busyRetryEvery), Reason: ReasonBusyRetry,
			Gameweek: a.Gameweek, Attempt: n, Origin: origin(a)})
	}
	return nil
}

// retryFrom is the time a's retries count from: its planned time, so they
// are the same however often it runs (unique jobs), or now when it runs
// late (lateBy), so they are not in the past and do not all fire at once.
func (s *Service) retryFrom(a FollowArgs) time.Time {
	if now := s.now(); now.Sub(a.At) > lateBy {
		return now.Truncate(time.Second)
	}
	return a.At
}

// retry schedules a retry, logging a failure (the next slot covers it),
// and records when it is due so the league shows it as its next sync (a
// re-sync that works clears it).
func (s *Service) retry(ctx context.Context, next FollowArgs) {
	if _, err := s.scheduleFollow(ctx, next); err != nil {
		s.log().ErrorContext(ctx, "automatic re-sync: schedule a retry", "league", next.LeagueID, "reason", next.Reason, "err", err)
		return
	}
	if err := s.Store.SetRetryAt(ctx, next.LeagueID, next.At, s.now()); err != nil {
		s.log().WarnContext(ctx, "automatic re-sync: record the retry", "league", next.LeagueID, "err", err)
	}
}

// GameweekStatusSource is FPL's game status; the FPL client is one. Its
// waivers flag says whether the next gameweek's waivers have run.
type GameweekStatusSource interface {
	GameweekStatus(ctx context.Context) (*provider.GameweekStatus, error)
}

// waiversRan reports whether FPL has run gameweek gw's waivers: a waiver
// transaction for gw is listed, or FPL's game status says so (when the
// source has it; a league where nobody claimed has no transactions).
func (s *Service) waiversRan(ctx context.Context, snap *Snapshot, gw int) bool {
	if slices.ContainsFunc(snap.Transactions, func(x provider.Transaction) bool {
		return x.Kind == provider.TransactionWaiver && x.Gameweek == gw
	}) {
		return true
	}
	src, ok := s.Source.(GameweekStatusSource)
	if !ok {
		return false
	}
	st, err := src.GameweekStatus(ctx)
	if err != nil {
		s.log().WarnContext(ctx, "automatic re-sync: FPL game status", "err", err)
		return false
	}
	return st.WaiversProcessed && st.Next != nil && *st.Next == gw
}

// retryWaivers schedules the waiver slot's next try, waiverRetryEvery
// after this one, unless it has tried enough (the safety re-syncs then
// catch FPL's late run).
func (s *Service) retryWaivers(ctx context.Context, a FollowArgs) {
	if a.Attempt >= waiverRetries {
		s.log().WarnContext(ctx, "automatic re-sync: FPL's waivers still not run; the next slot catches them",
			"league", a.LeagueID, "gameweek", a.Gameweek)
		return
	}
	s.retry(ctx, FollowArgs{LeagueID: a.LeagueID, At: s.retryFrom(a).Add(waiverRetryEvery), Reason: ReasonWaiverRetry,
		Gameweek: a.Gameweek, Attempt: a.Attempt + 1, Origin: ReasonAfterWaivers})
}

// retryDelay is the backoff after the nth failure in a row (n ≥ 1).
func retryDelay(n int) time.Duration {
	d := retryBase << (n - 1)
	if n > 6 || d > retryMax {
		return retryMax
	}
	return d
}

// failed records a failed automatic re-sync on the sync record (the
// commissioner sees it) and schedules a retry with backoff, up to
// maxRetries in a row.
func (s *Service) failed(ctx context.Context, leagueID string, a FollowArgs, cause error) error {
	s.log().WarnContext(ctx, "automatic re-sync failed", "league", leagueID, "reason", a.Reason, "err", cause)
	rec, err := s.Store.Sync(ctx, leagueID)
	if err != nil {
		return err
	}
	if rec == nil {
		rec = &SyncRecord{LeagueID: leagueID}
	}
	now := s.now()
	rec.LastAttemptAt, rec.LastError, rec.Pending, rec.RequestedAt = &now, problemOf(cause).Detail, "", nil
	rec.Failures++
	rec.RetryAt = nil
	var next *FollowArgs
	if rec.Failures <= maxRetries {
		at := now.Add(retryDelay(rec.Failures)).Truncate(time.Second)
		reason, attempt := ReasonRetry, rec.Failures
		if waiverSlot(a) {
			// The slot's own try count (retryWaivers caps it), not the
			// failures in a row, which a try that works resets.
			reason, attempt = ReasonWaiverRetry, a.Attempt+1
		}
		next = &FollowArgs{LeagueID: leagueID, At: at, Reason: reason, Gameweek: a.Gameweek, Attempt: attempt,
			Origin: origin(a)}
		rec.RetryAt = &at
	}
	if err := s.Store.SaveSync(ctx, *rec); err != nil {
		return err
	}
	if s.Notify != nil {
		s.Notify.Notify(ctx, league.Change{LeagueID: leagueID, Kind: league.ChangeLeague})
	}
	if next != nil {
		if _, err := s.scheduleFollow(ctx, *next); err != nil {
			return err
		}
	}
	return nil
}

// StartFollowing records that the league follows FPL Draft from now:
// follow mode was turned (back) on. Its next automatic re-sync applies
// FPL's state even if FPL shows the same as at the last one (it forgets
// the fingerprint), so moves made here meanwhile are replaced, and only
// FPL's moves from now on are announced (SyncRecord.FollowSince). Nothing
// else is written, so a pending mark another worker sets meanwhile stays.
func (s *Service) StartFollowing(ctx context.Context, leagueID string) error {
	return s.Store.StartFollowing(ctx, nil, leagueID, s.now())
}

// StartFollowingTx is StartFollowing in a league transaction: the
// settings change that turns follow mode on (league.Service.WithFollowOn),
// so the two commit together.
func (s *Service) StartFollowingTx(ctx context.Context, tx league.Tx, leagueID string) error {
	return s.Store.StartFollowing(ctx, tx.Raw(), leagueID, s.now())
}

// fingerprint summarises FPL's league as a re-sync reads it: the league
// endpoints (without the match scores and standings, which only the
// verification reads and which move with every live point), the gameweeks
// whose picks it reads and which of them are not finished yet (FPL
// reorders a gameweek's picks for its auto-subs when it finishes, the
// newest one or an older one finishing late). With picks, it
// is "" when a seat's picks of one of those gameweeks were missing (not
// public yet), so the next re-sync reads them again.
func fingerprint(snap *Snapshot, w *league.World, now time.Time, picks bool) string {
	gws := pickGameweeks(snap.Details, w, now)
	if picks {
		for _, e := range realSeats(snap.Details) {
			for _, gw := range gws {
				if snap.Picks[e.ExternalID][gw] == nil {
					return ""
				}
			}
		}
	}
	d := *snap.Details
	d.Standings = nil
	d.Matches = make([]provider.LeagueMatch, len(snap.Details.Matches))
	for i, m := range snap.Details.Matches {
		d.Matches[i] = provider.LeagueMatch{Gameweek: m.Gameweek, HomeEntry: m.HomeEntry, AwayEntry: m.AwayEntry}
	}
	last, unfinished := 0, []int{}
	for _, gw := range gws {
		last = gw
		if !w.Gameweeks[gw].Finished {
			unfinished = append(unfinished, gw)
		}
	}
	b, err := json.Marshal(struct {
		Details      provider.LeagueDetails
		Status       []provider.ElementStatus
		Choices      []provider.DraftChoice
		Transactions []provider.Transaction
		Trades       []provider.Trade
		Last         int
		Unfinished   []int
	}{d, snap.Status, snap.Choices, snap.Transactions, snap.Trades, last, unfinished})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// announce tells the members of a following league about FPL's recent
// moves (docs/adr/0018), but a trade that confirmed one made here (its
// twin, docs/adr/0019), with the notification types the same moves made
// here use: a trade's (trade.updated, so the trade's notifications) and
// each waiver result to its team's manager. Moves older than notifyWithin,
// or from before the league started following FPL Draft (since: imported,
// follow mode turned on, the deploy of follow mode; nil: unknown, nothing
// is), are not news: members saw them on FPL. It works from
// the stored league, not from what this re-sync changed, so a re-sync that
// failed after applying FPL's moves (its retry finds nothing new to apply)
// still announces them; the notifications' keys (per trade and status,
// per feed entry) send each once.
func (s *Service) announce(ctx context.Context, st *league.State, w *league.World, now time.Time, since *time.Time) {
	if st == nil || !st.League.FollowsFPL() || since == nil {
		return
	}
	floor := st.League.CreatedAt
	if since.After(floor) {
		floor = *since
	}
	id := st.League.ID
	fpl := map[string]bool{}
	for k, v := range st.Refs {
		if k.Provider == Provider && (k.Entity == league.RefTrade || k.Entity == league.RefTransaction) {
			fpl[v] = true
		}
	}
	recent := func(t time.Time) bool {
		return !t.IsZero() && t.After(floor) && now.Sub(t) <= notifyWithin
	}
	trades, err := s.Leagues.Trades(ctx, id)
	if err != nil {
		s.log().WarnContext(ctx, "re-sync: FPL's moves not announced", "league", id, "err", err)
		return
	}
	feed, err := s.Leagues.Transactions(ctx, id)
	if err != nil {
		s.log().WarnContext(ctx, "re-sync: FPL's moves not announced", "league", id, "err", err)
		return
	}
	// An FPL trade that confirmed one made here is that trade: its
	// managers heard it when it was made here (docs/adr/0019).
	twins := league.ConfirmedTwins(trades)
	var changes []league.Change
	for _, tr := range trades {
		at := tr.CreatedAt
		switch {
		case tr.Status == league.TradeProcessed:
			at = processedAt(tr, w, now)
		case tr.ProcessedAt != nil:
			at = *tr.ProcessedAt
		case tr.RespondedAt != nil:
			at = *tr.RespondedAt
		}
		if fpl[tr.ID] && !twins[tr.ID] && recent(at) {
			changes = append(changes, league.Change{LeagueID: id, Kind: league.ChangeTrade, TradeID: tr.ID})
		}
	}
	var txns []league.Txn
	gws := map[int]bool{}
	for _, x := range feed {
		// A trade open here that a sync processed, confirmed by FPL
		// Draft's twin (its entry is the sync's): news as itself.
		if x.Kind == league.TxnTrade && x.FollowState == league.TradeConfirmedInFPL && x.TradeID != "" && recent(x.OccurredAt) {
			changes = append(changes, league.Change{LeagueID: id, Kind: league.ChangeTrade, TradeID: x.TradeID})
		}
		// One the league's own waiver run announced is not news twice
		// (Txn.Quiet, docs/adr/0019).
		if x.Kind == league.TxnWaiver && fpl[x.ID] && !x.Quiet && recent(x.OccurredAt) {
			txns = append(txns, x)
			gws[x.Gameweek] = true
		}
	}
	for gw := range gws {
		changes = append(changes, league.Change{LeagueID: id, Kind: league.ChangeWaivers, Gameweek: gw})
	}
	if s.Notify != nil && len(changes) > 0 {
		s.Notify.Notify(ctx, changes...)
	}
	if s.Alert == nil || len(txns) == 0 {
		return
	}
	name := func(id string) string {
		if p, ok := w.Players[id]; ok && p.DisplayName != "" {
			return p.DisplayName
		}
		return "a player"
	}
	if _, err := s.Alert.Send(ctx, notifications.WaiverTxnEvents(st.League, txns, name)...); err != nil {
		s.log().WarnContext(ctx, "re-sync: waiver result notifications", "league", id, "err", err)
	}
}

// processedAt is when FPL processed a trade. FPL's times are the offer's
// and the acceptance's (days earlier); it processes accepted trades at the
// next waiver deadline, so that is the time. When no deadline has passed
// since the acceptance (a trade processed at another time) it is now, for
// notifyWithin after the acceptance, then the acceptance: news while it
// is recent, never after.
func processedAt(tr league.Trade, w *league.World, now time.Time) time.Time {
	accepted := tr.CreatedAt
	if tr.RespondedAt != nil {
		accepted = *tr.RespondedAt
	}
	first, ok := w.FirstWaiverDeadline(accepted, now)
	switch {
	case ok:
		return first
	case now.Sub(accepted) <= notifyWithin:
		return now
	}
	return accepted
}

// followView fills the view's next automatic re-sync.
func (s *Service) followView(ctx context.Context, v *View) error {
	l := v.League
	if !l.FollowsFPL() || l.Status != league.StatusInSeason || s.autoOff(l.ID) {
		return nil
	}
	now := s.now()
	gws, err := s.Stats.Gameweeks(ctx)
	if err != nil {
		return err
	}
	fixtures, err := s.Stats.Fixtures(ctx)
	if err != nil {
		return err
	}
	v.NextSyncAt = NextFollowSync(gws, fixtures, now)
	if r := v.Record; r != nil && r.RetryAt != nil && r.RetryAt.After(now) && (v.NextSyncAt == nil || r.RetryAt.Before(*v.NextSyncAt)) {
		at := *r.RetryAt
		v.NextSyncAt = &at
	}
	return nil
}
