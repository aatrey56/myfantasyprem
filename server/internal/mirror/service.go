// Package mirror imports an FPL Draft league that is already in its
// season, re-syncs it from FPL when its commissioner asks (resetting it
// to FPL's state), and checks it against FPL with our own engines
// (docs/adr/0012). An imported league follows FPL Draft by default:
// automatic re-syncs, planned from the FPL calendar, make it match FPL
// Draft (docs/adr/0018), and each settles the moves made here, which FPL
// Draft confirms or undoes (docs/adr/0019). Its commissioner can turn that
// off to play the league here only.
//
// The work is split so the parts that decide are pure: Build turns what
// upstream says (a Snapshot) into a Plan, Reset clears what was played
// here and Apply makes a league State match a Plan, Verify recomputes the
// league with the league and scoring packages and diffs it against
// upstream. Service fetches, runs those in the league's transaction,
// rescores and stores the Report; the jobs package runs its work as River
// jobs.
//
// It depends on provider (LeagueMirrorSource), league, scoring, stats,
// store and ids, never on net/http.
package mirror

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/provider"
	"github.com/aatrey56/myfantasyprem/server/internal/scoring"
	"github.com/aatrey56/myfantasyprem/server/internal/stats"
)

// ImportArgs is the import job.
type ImportArgs struct {
	ImportID string `json:"importId"`
}

// Kind names the job.
func (ImportArgs) Kind() string { return "fpl_import" }

// ResyncArgs is a re-sync of one league, requested at At (part of the
// arguments so each request is its own unique job).
type ResyncArgs struct {
	LeagueID string    `json:"leagueId"`
	At       time.Time `json:"at"`
}

// Kind names the job.
func (ResyncArgs) Kind() string { return "fpl_resync" }

// CheckArgs is a check of one league against FPL, requested at At.
type CheckArgs struct {
	LeagueID string    `json:"leagueId"`
	At       time.Time `json:"at"`
}

// Kind names the job.
func (CheckArgs) Kind() string { return "fpl_check" }

// Service imports, re-syncs and checks leagues.
type Service struct {
	Source  provider.LeagueMirrorSource
	Leagues league.Repo
	Stats   stats.Repo
	Store   Store
	// Sched runs the import, re-sync and check jobs; nil leaves running
	// them to the caller (tests).
	Sched  league.Scheduler
	Now    func() time.Time
	Notify league.Notifier
	Log    *slog.Logger
	// Alert files the commissioner's shadow check notifications; nil:
	// none.
	Alert Alerter
	// ShadowUntil ends the scheduled shadow checks (the switch-over);
	// zero: no end.
	ShadowUntil time.Time
	// Backfill fills in, during a re-sync, the finished gameweeks whose
	// stats are missing (the server was down for them), so the league is
	// rescored and verified on them; nil: none.
	Backfill Backfiller
	// ResyncDisabled are the leagues whose re-sync the operator turned off
	// (FPL_RESYNC_DISABLED_LEAGUES): no automatic re-sync either.
	ResyncDisabled []string

	// planned remembers the shadow checks this process scheduled, so the
	// hourly planner does not schedule one twice on the in-memory
	// scheduler (River also refuses a duplicate by its arguments).
	planned sync.Map
	// missingLogged remembers the past picks FPL never published that
	// this process logged (missingPicks).
	missingLogged sync.Map
	// beforeTx runs in refresh between the fetch and the transaction
	// (tests: a move committed meanwhile).
	beforeTx func()
}

// Backfiller fetches finished gameweeks' stats the poller has not loaded
// (pollerwire.Backfiller): MissingFinished lists them, Backfill fetches,
// ingests and rescores one (quietly before the current gameweek), and
// Settled reports whether one is filled in now.
type Backfiller interface {
	MissingFinished(ctx context.Context) ([]int, error)
	Backfill(ctx context.Context, gw int) error
	Settled(ctx context.Context, gw int) (bool, error)
}

// backfilled is what a re-sync's backfill did: the gameweeks filled in,
// still unsettled after their backfill, and failed; unchecked when the
// missing ones could not be listed.
type backfilled struct {
	filled, updating, failed []int
	unchecked                bool
}

// backfill fills in the finished gameweeks whose stats are missing. A
// failure is logged and noted, never the re-sync's error: the poller's
// catch-up retries the gameweek later.
func (s *Service) backfill(ctx context.Context, leagueID string) (r backfilled) {
	if s.Backfill == nil {
		return r
	}
	gws, err := s.Backfill.MissingFinished(ctx)
	if err != nil {
		s.log().WarnContext(ctx, "re-sync: find missing gameweeks", "league", leagueID, "err", err)
		r.unchecked = true
		return r
	}
	for _, gw := range gws {
		if err := s.Backfill.Backfill(ctx, gw); err != nil {
			if ctx.Err() != nil {
				return r // shutting down: the re-sync fails too
			}
			s.log().WarnContext(ctx, "re-sync: backfill failed; the poller retries it", "league", leagueID, "gameweek", gw, "err", err)
			r.failed = append(r.failed, gw)
			continue
		}
		// Ingested and rescored, but maybe not settled (a fixture missing
		// from the live payload): the poller's catch-up finishes it.
		settled, err := s.Backfill.Settled(ctx, gw)
		if err != nil || !settled {
			s.log().InfoContext(ctx, "re-sync: gameweek backfilled, not settled yet", "league", leagueID, "gameweek", gw, "err", err)
			r.updating = append(r.updating, gw)
			continue
		}
		s.log().InfoContext(ctx, "re-sync: gameweek backfilled", "league", leagueID, "gameweek", gw)
		r.filled = append(r.filled, gw)
	}
	return r
}

// gwList is "GW 9" or "GW 8 and 9" or "GW 7, 8 and 9".
func gwList(gws []int) string {
	ns := make([]string, len(gws))
	for i, g := range gws {
		ns[i] = strconv.Itoa(g)
	}
	if len(ns) == 1 {
		return "GW " + ns[0]
	}
	return "GW " + strings.Join(ns[:len(ns)-1], ", ") + " and " + ns[len(ns)-1]
}

// note is the re-sync notice's sentence about the backfill.
func (r backfilled) note() string {
	var parts []string
	if r.unchecked {
		parts = append(parts, "Couldn't check for missing gameweeks; they'll fill in automatically.")
	}
	if len(r.filled) > 0 {
		parts = append(parts, "Filled in "+gwList(r.filled)+".")
	}
	switch len(r.updating) {
	case 0:
	case 1:
		parts = append(parts, gwList(r.updating)+" is still updating; it will fill in automatically.")
	default:
		parts = append(parts, gwList(r.updating)+" are still updating; they will fill in automatically.")
	}
	if len(r.failed) > 0 {
		parts = append(parts, "Stats for "+gwList(r.failed)+" aren't available yet; they will fill in automatically.")
	}
	return strings.Join(parts, " ")
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC().Truncate(time.Microsecond)
	}
	return s.Now().UTC().Truncate(time.Microsecond)
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

// Errors.
var (
	errNotFound      = league.Errorf(league.KindNotFound, "not-found", "Not found", "No FPL Draft league with that id.")
	errImportMissing = league.Errorf(league.KindNotFound, "not-found", "Not found", "Import not found.")
	errNotImported   = league.Errorf(league.KindConflict, "not-imported", "Not an imported league",
		"This league was created here, not imported from FPL Draft.")
	// ErrImportUnavailable: our player data comes from another source (the
	// demo world), so no FPL league can be imported, now or later.
	ErrImportUnavailable = league.Errorf(league.KindConflict, "import-unavailable", "Import unavailable",
		"This server isn't connected to live player data, so FPL Draft leagues can't be imported here.")
	// ErrStatsNotReady: FPL's player data has not been ingested yet.
	ErrStatsNotReady = league.Errorf(league.KindConflict, "stats-not-ready", "Player data not ready",
		"Player data is still loading. Try again in a few minutes.")
)

// statsProblem says why our player data cannot back an import, or nil when
// it can: every import maps FPL's player ids to ours. Season data with no
// FPL players came from another source (POLLER_SOURCE=demo) and never
// will; no season data at all is FPL's, still loading.
func (s *Service) statsProblem(ctx context.Context) (*league.Error, error) {
	players, err := s.Stats.ExternalIDs(ctx, Provider, "player")
	if err != nil || len(players) > 0 {
		return nil, err
	}
	if _, ok, err := s.Stats.Status(ctx); err != nil {
		return nil, err
	} else if ok {
		return ErrImportUnavailable, nil
	}
	return ErrStatsNotReady, nil
}

// ErrUpstream wraps a failure to reach FPL (httpapi answers 502).
var ErrUpstream = provider.ErrUpstream

func fplID(n int64) string { return strconv.FormatInt(n, 10) }

func upstream(err error) error {
	if errors.Is(err, provider.ErrNotFound) {
		return errNotFound
	}
	return err
}

// PreviewSeat is one team of a league being previewed.
type PreviewSeat struct {
	Seat        int
	TeamName    string
	ManagerName string
}

// Preview is enough to answer "Is this your league?".
type Preview struct {
	FPLLeagueID     int64
	Name            string
	Seats           []PreviewSeat
	CurrentGameweek int
	H2H             bool
	DraftComplete   bool
	// Problem is why it cannot be imported; nil when it can.
	Problem *league.Error
	// ImportedLeagueID is the caller's league from an earlier import.
	ImportedLeagueID string
}

// Preview looks a league up (one upstream request).
func (s *Service) Preview(ctx context.Context, actor string, fplLeagueID int64) (*Preview, error) {
	d, err := s.Source.LeagueDetails(ctx, fplID(fplLeagueID))
	if err != nil {
		return nil, upstream(err)
	}
	st, _, err := s.Stats.Status(ctx)
	if err != nil {
		return nil, err
	}
	cal := &league.World{Status: st, Gameweeks: map[int]stats.Gameweek{}}
	if gws, err := s.Stats.Gameweeks(ctx); err == nil {
		for _, g := range gws {
			cal.Gameweeks[g.Number] = g
		}
	}
	cal.SyncCalendar(s.now())
	p := &Preview{FPLLeagueID: fplLeagueID, Name: d.Name, CurrentGameweek: cal.Status.Current, H2H: d.Scoring == provider.ScoringH2H,
		DraftComplete: d.DraftCompleted, Problem: Unsupported(d)}
	// Said before the user picks a team: no import can work on this server yet.
	if sp, err := s.statsProblem(ctx); err != nil {
		return nil, err
	} else if sp != nil {
		p.Problem = sp
	}
	for i, e := range realSeats(d) {
		p.Seats = append(p.Seats, PreviewSeat{Seat: i + 1, TeamName: e.TeamName, ManagerName: e.ManagerName})
	}
	if imp, err := s.Store.LatestImport(ctx, actor, fplLeagueID); err != nil {
		return nil, err
	} else if imp != nil && imp.Status == ImportSucceeded {
		p.ImportedLeagueID = imp.LeagueID
	}
	return p, nil
}

// StartImport queues an import of the FPL league with the actor in seat
// (1-based, as in the preview). existing is true when the actor already
// has an active or successful import of it: that one is returned.
func (s *Service) StartImport(ctx context.Context, actor string, fplLeagueID int64, seat int) (Import, bool, error) {
	if imp, err := s.Store.LatestImport(ctx, actor, fplLeagueID); err != nil {
		return Import{}, false, err
	} else if imp != nil && (imp.Active() || imp.Status == ImportSucceeded) {
		return *imp, true, nil
	}
	d, err := s.Source.LeagueDetails(ctx, fplID(fplLeagueID))
	if err != nil {
		return Import{}, false, upstream(err)
	}
	if e := Unsupported(d); e != nil {
		return Import{}, false, e
	}
	if seat < 1 || seat > len(realSeats(d)) {
		return Import{}, false, league.Errorf(league.KindInvalid, "invalid-request", "Invalid request",
			"Pick your team: seat must be 1 to "+strconv.Itoa(len(realSeats(d)))+".",
			league.FieldError{Code: "out_of_range", Message: "No such team in this league.", Field: "/seat"})
	}
	// Refused only when it can never work; player data still loading may
	// be there by the time the job runs (else the job fails saying so).
	if e, err := s.statsProblem(ctx); err != nil {
		return Import{}, false, err
	} else if e == ErrImportUnavailable {
		return Import{}, false, e
	}
	now := s.now()
	imp := Import{ID: ids.New("imp"), UserID: actor, FPLLeagueID: fplLeagueID, Seat: seat, Status: ImportQueued,
		LeagueID: ids.New("lg"), CreatedAt: now, UpdatedAt: now}
	out, err := s.Store.CreateImport(ctx, imp, s.Sched, ImportArgs{ImportID: imp.ID})
	if errors.Is(err, ErrImportExists) {
		return out, true, nil
	}
	return out, false, err
}

// Import returns the actor's import.
func (s *Service) Import(ctx context.Context, actor, id string) (Import, error) {
	imp, err := s.Store.Import(ctx, id)
	if err != nil {
		return Import{}, err
	}
	if imp == nil || imp.UserID != actor {
		return Import{}, errImportMissing
	}
	return *imp, nil
}

// RunImport is the import job: fetch, plan, apply, rescore, verify. It is
// safe to run again: a finished import does nothing, a retried one
// converges on the same league.
func (s *Service) RunImport(ctx context.Context, id string) error {
	imp, err := s.Store.Import(ctx, id)
	if err != nil || imp == nil || imp.Status == ImportSucceeded || imp.Status == ImportFailed {
		return err
	}
	imp.Status, imp.UpdatedAt = ImportRunning, s.now()
	if err := s.Store.SaveImport(ctx, *imp); err != nil {
		return err
	}
	progress := func(done, total int) {
		imp.Done, imp.Total, imp.UpdatedAt = done, total, s.now()
		if err := s.Store.SaveImport(ctx, *imp); err != nil {
			s.log().WarnContext(ctx, "import progress not saved", "import", id, "err", err)
		}
	}
	_, err = s.refresh(ctx, imp.LeagueID, refreshOpts{create: imp, progress: progress})
	imp.UpdatedAt = s.now()
	if err != nil {
		if ctx.Err() != nil {
			return err // shutting down: River retries the job
		}
		imp.Status, imp.Error = ImportFailed, problemOf(err)
		s.log().ErrorContext(ctx, "import failed", "import", id, "fpl_league", imp.FPLLeagueID, "err", err)
		return s.Store.SaveImport(ctx, *imp)
	}
	imp.Status, imp.Done = ImportSucceeded, imp.Total
	return s.Store.SaveImport(ctx, *imp)
}

func problemOf(err error) *Problem {
	var le *league.Error
	if errors.As(err, &le) {
		return &Problem{Slug: le.Slug, Title: le.Title, Detail: le.Detail}
	}
	if errors.Is(err, provider.ErrUpstream) || errors.Is(err, provider.ErrNotYetAvailable) {
		return &Problem{Slug: "upstream-error", Title: "FPL unavailable",
			Detail: "FPL Draft could not be reached or sent something unexpected. Try again in a few minutes."}
	}
	if strings.HasPrefix(err.Error(), "mirror: player") {
		// One player FPL knows and we do not yet (a new signing).
		return problemOf(ErrStatsNotReady)
	}
	return &Problem{Slug: "import-failed", Title: "Import failed", Detail: "The import could not finish. Try again."}
}

// Resync is the re-sync job: the league is reset to FPL's current state
// (Reset, then Apply), rescored and verified. A failure is recorded on the
// league's sync record, not returned: the league keeps its state.
func (s *Service) Resync(ctx context.Context, leagueID string) error {
	l, err := s.Leagues.Get(ctx, leagueID)
	if err != nil || l == nil || l.Source != league.SourceFPL {
		return err
	}
	if _, err = s.refresh(ctx, leagueID, refreshOpts{}); err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err() // shutting down: River retries the job
	}
	s.log().WarnContext(ctx, "re-sync failed", "league", leagueID, "err", err)
	return s.finish(ctx, leagueID, err)
}

// Check is the check job: FPL is fetched and the league compared with it
// (Verify) without changing anything; the report is stored.
func (s *Service) Check(ctx context.Context, leagueID string) error {
	l, err := s.Leagues.Get(ctx, leagueID)
	if err != nil || l == nil || l.Source != league.SourceFPL {
		return err
	}
	err = func() error {
		_, snap, plan, err := s.plan(ctx, l.FPLLeagueID, s.now(), nil)
		if err != nil {
			return err
		}
		// Verify against the stored scores' world, as after a re-sync.
		w, err := league.LoadWorld(ctx, s.Stats)
		if err != nil {
			return err
		}
		st, err := s.Leagues.State(ctx, leagueID)
		if err != nil {
			return err
		}
		return s.Store.SaveReport(ctx, leagueID, Verify(snap, plan, st, w, s.now()))
	}()
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		s.log().WarnContext(ctx, "check failed", "league", leagueID, "err", err)
	}
	if ferr := s.finish(ctx, leagueID, err); ferr != nil {
		return ferr
	}
	if s.Notify != nil {
		s.Notify.Notify(ctx, league.Change{LeagueID: leagueID, Kind: league.ChangeLeague})
	}
	return nil
}

// finish records a re-sync's or check's outcome (err nil: it worked) and
// clears the pending request.
func (s *Service) finish(ctx context.Context, leagueID string, err error) error {
	rec, rerr := s.Store.Sync(ctx, leagueID)
	if rerr != nil {
		return rerr
	}
	if rec == nil {
		rec = &SyncRecord{LeagueID: leagueID}
	}
	now := s.now()
	rec.LastAttemptAt, rec.LastError, rec.Pending, rec.RequestedAt = &now, "", "", nil
	if err != nil {
		rec.LastError = problemOf(err).Detail
	}
	return s.Store.SaveSync(ctx, *rec)
}

// fetch reads everything about the league from upstream: five league
// endpoints and each seat's picks for every gameweek whose deadline has
// passed (cached once the gameweek is finished).
func (s *Service) fetch(ctx context.Context, fplLeagueID int64, w *league.World, now time.Time, progress func(done, total int)) (*Snapshot, error) {
	snap, err := s.fetchLeague(ctx, fplLeagueID, w, now, progress)
	if err != nil {
		return nil, err
	}
	if err := s.fetchPicks(ctx, snap, w, now, progress); err != nil {
		return nil, err
	}
	return snap, nil
}

// pickGameweeks are the gameweeks whose picks a snapshot reads: from the
// league's start to the last one whose deadline has passed.
func pickGameweeks(d *provider.LeagueDetails, w *league.World, now time.Time) []int {
	var gws []int
	for gw := d.StartGameweek; gw <= min(w.UpcomingGW(now)-1, d.EndGameweek); gw++ {
		gws = append(gws, gw)
	}
	return gws
}

// fetchLeague reads the five league endpoints (no picks yet): what an
// automatic re-sync compares first to skip an unchanged league.
func (s *Service) fetchLeague(ctx context.Context, fplLeagueID int64, w *league.World, now time.Time, progress func(done, total int)) (*Snapshot, error) {
	id := fplID(fplLeagueID)
	snap := &Snapshot{Picks: map[string]map[int]*provider.EntryPicks{}}
	var err error
	if snap.Details, err = s.Source.LeagueDetails(ctx, id); err != nil {
		return nil, upstream(err)
	}
	if e := Unsupported(snap.Details); e != nil {
		return nil, e
	}
	total, done := 5+len(realSeats(snap.Details))*len(pickGameweeks(snap.Details, w, now)), 1
	report := func() {
		if progress != nil {
			progress(done, total)
		}
	}
	report()
	steps := []func() error{
		func() (err error) { snap.Status, err = s.Source.ElementStatus(ctx, id); return },
		func() (err error) { snap.Choices, err = s.Source.DraftChoices(ctx, id); return },
		func() (err error) { snap.Transactions, err = s.Source.Transactions(ctx, id); return },
		func() (err error) { snap.Trades, err = s.Source.Trades(ctx, id); return },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, upstream(err)
		}
		done++
		report()
	}
	return snap, nil
}

// fetchPicks reads each seat's picks for every gameweek whose deadline has
// passed into snap (cached once the gameweek is finished).
func (s *Service) fetchPicks(ctx context.Context, snap *Snapshot, w *league.World, now time.Time, progress func(done, total int)) error {
	seats, gws := realSeats(snap.Details), pickGameweeks(snap.Details, w, now)
	total, done := 5+len(seats)*len(gws), 5
	report := func() {
		if progress != nil {
			progress(done, total)
		}
	}
	for _, e := range seats {
		snap.Picks[e.ExternalID] = map[int]*provider.EntryPicks{}
		for _, gw := range gws {
			p, err := s.Store.Picks(ctx, Provider, e.EntryID, gw)
			if err != nil {
				return err
			}
			if p == nil {
				p, err = s.Source.EntryEventPicks(ctx, e.EntryID, gw)
				switch {
				case errors.Is(err, provider.ErrNotYetAvailable), errors.Is(err, provider.ErrNotFound):
					p, err = nil, nil // not public yet, or the entry had no team then
				case err != nil:
					return err
				case w.Gameweeks[gw].Finished:
					if err := s.Store.SavePicks(ctx, Provider, p); err != nil {
						return err
					}
				}
			}
			if p != nil {
				snap.Picks[e.ExternalID][gw] = p
			}
			done++
			report()
		}
	}
	return nil
}

// plan fetches the FPL league and builds what it says the league should be.
func (s *Service) plan(ctx context.Context, fplLeague int64, now time.Time, progress func(done, total int)) (*league.World, *Snapshot, *Plan, error) {
	w, err := s.world(ctx, now)
	if err != nil {
		return nil, nil, nil, err
	}
	snap, err := s.fetch(ctx, fplLeague, w, now, progress)
	if err != nil {
		return nil, nil, nil, err
	}
	plan, err := s.build(ctx, w, snap)
	if err != nil {
		return nil, nil, nil, err
	}
	return w, snap, plan, nil
}

// world is the season an import or re-sync plans against.
func (s *Service) world(ctx context.Context, now time.Time) (*league.World, error) {
	if e, err := s.statsProblem(ctx); err != nil {
		return nil, err
	} else if e != nil {
		return nil, e
	}
	w, err := league.LoadWorld(ctx, s.Stats)
	if err != nil {
		return nil, err
	}
	w.SyncCalendar(now)
	if len(w.Gameweeks) == 0 {
		return nil, league.ErrNoSeasonData
	}
	return w, nil
}

// build plans the league from a fetched snapshot.
func (s *Service) build(ctx context.Context, w *league.World, snap *Snapshot) (*Plan, error) {
	players, err := s.Stats.ExternalIDs(ctx, Provider, "player")
	if err != nil {
		return nil, err
	}
	return Build(snap, players, func(id string) scoring.Position { return w.Players[id].Position })
}

// refreshOpts tunes refresh.
type refreshOpts struct {
	// create is the import that makes the league on its first run.
	create   *Import
	progress func(done, total int)
	// pre is FPL's league endpoints, already fetched by an automatic
	// re-sync (the picks are fetched here).
	pre *fetched
	// auto marks an automatic re-sync (docs/adr/0018): its notice only
	// says what it cancelled.
	auto bool
}

// fetched is FPL's league as an automatic re-sync read it first.
type fetched struct {
	w    *league.World
	snap *Snapshot
}

// refresh is an import's or re-sync's work on one league: fetch, plan,
// then in one transaction clear what was played here (Reset) and apply
// FPL's state (Apply); rescore, verify, and store the report and the sync
// record (with the re-sync's notice and FPL's fingerprint). In a league
// that follows FPL Draft it then tells the members about FPL's recent
// moves (announce).
func (s *Service) refresh(ctx context.Context, leagueID string, o refreshOpts) (*Report, error) {
	now := s.now()
	create := o.create
	var fplLeague int64
	if create != nil {
		fplLeague = create.FPLLeagueID
	} else {
		l, err := s.Leagues.Get(ctx, leagueID)
		if err != nil {
			return nil, err
		}
		if l == nil {
			return nil, league.ErrLeagueNotFound
		}
		fplLeague = l.FPLLeagueID
	}
	// A re-sync first fills in the finished gameweeks with no stats, so
	// the rescore below and the verify score them.
	var bf backfilled
	// since is when the league started following FPL Draft (announce): the
	// import's own time, or as stored before this re-sync. Its fingerprint
	// is stored only if since is unchanged then (SaveSync): follow mode
	// turned off and on meanwhile forgot it, for the moves made here.
	since := &now
	if create == nil {
		rec, err := s.Store.Sync(ctx, leagueID)
		if err != nil {
			return nil, err
		}
		since = nil
		if rec != nil {
			since = rec.FollowSince
		}
		bf = s.backfill(ctx, leagueID)
	}
	var (
		w    *league.World
		snap *Snapshot
		plan *Plan
		err  error
	)
	if o.pre != nil {
		w, snap = o.pre.w, o.pre.snap
		if err = s.fetchPicks(ctx, snap, w, now, nil); err == nil {
			plan, err = s.build(ctx, w, snap)
		}
	} else {
		w, snap, plan, err = s.plan(ctx, fplLeague, now, o.progress)
	}
	if err != nil {
		return nil, err
	}

	if s.beforeTx != nil {
		s.beforeTx()
	}
	var (
		cancelled Cancelled
		lineups   map[string]int
	)
	err = s.Leagues.Tx(ctx, func(tx league.Tx) error {
		st, err := tx.LoadState(ctx, leagueID)
		if err != nil {
			return err
		}
		if st == nil {
			if create == nil {
				return league.ErrLeagueNotFound
			}
			l := &league.League{ID: leagueID, Name: plan.Name, Season: league.Season, Status: league.StatusInSeason,
				Settings: plan.Settings, CommissionerID: create.UserID, CreatedAt: now, Source: league.SourceFPL,
				FPLLeagueID: create.FPLLeagueID}
			if err := tx.Insert(ctx, l); err != nil {
				return err
			}
			if st, err = tx.LoadState(ctx, leagueID); err != nil {
				return err
			}
		}
		if st.League.Source != league.SourceFPL {
			return errNotImported
		}
		// An automatic re-sync resets only a league that still follows FPL
		// Draft: one switched to play here while it fetched keeps the moves
		// made since (checked under the league's lock).
		if o.auto && !st.League.FollowsFPL() {
			return errNotFollowing
		}
		// The trades made here while the league follows FPL Draft, for
		// their verdict once FPL's rosters are applied (docs/adr/0019),
		// read under the league's lock: a trade executed meanwhile is
		// either here or waits for this sync to commit.
		// The waiver and free-agent moves made here, and the lineups, are
		// read and settled the same way.
		var (
			prior     []league.Trade
			priorTxns []league.Txn
		)
		if create == nil {
			if prior, err = tx.Trades(ctx, leagueID); err != nil {
				return err
			}
			if priorTxns, err = tx.Transactions(ctx, leagueID); err != nil {
				return err
			}
		}
		before := slices.Clone(st.Game.Lineups)
		cancelled = Reset(st, plan, now)
		Apply(st, plan, w, now)
		s.settleAppTrades(ctx, st, prior, w, now)
		s.settleAppMoves(ctx, st, priorTxns, w, now)
		lineups = s.replacedLineups(ctx, before, st, plan, w, since)
		if create != nil {
			if _, owns := st.League.TeamOf(create.UserID); !owns {
				mine := Seats(st)[plan.Seats[create.Seat-1].ExternalID]
				for i := range st.League.Teams {
					if t := &st.League.Teams[i]; t.ID == mine && t.OwnerID == "" {
						t.OwnerID = create.UserID
					}
				}
			}
		}
		for _, t := range st.League.Teams {
			if _, ok := st.League.ClaimLink(t.ID); !ok && t.OwnerID == "" {
				if _, err := league.IssueClaimInvite(ctx, tx, st.League, t.ID, now); err != nil {
					return err
				}
			}
		}
		return tx.SaveState(ctx, st)
	})
	if err != nil {
		return nil, err
	}
	// The verdicts are stored: their notices go now, whatever fails next
	// (a later sync sends any that did not).
	s.notifySettled(ctx, leagueID)
	s.notifyUndoneMoves(ctx, leagueID, lineups, s.now())

	scorer := &league.Scorer{Leagues: s.Leagues, Stats: s.Stats, Rules: scoring.StandardLineup(), Log: s.Log, Notify: s.Notify}
	for gw := plan.Settings.StartGameweek; gw <= min(w.UpcomingGW(now)-1, plan.Settings.EndGameweek); gw++ {
		if _, _, err := scorer.RescoreLeague(ctx, leagueID, gw); err != nil {
			return nil, err
		}
	}
	// The fingerprint is of the world the picks were read in (which
	// gameweeks, finished or not); verify against the world the scores
	// were made from (rescored rows included).
	fp := fingerprint(snap, w, now, true)
	if w, err = league.LoadWorld(ctx, s.Stats); err != nil {
		return nil, err
	}
	st, err := s.Leagues.State(ctx, leagueID)
	if err != nil {
		return nil, err
	}
	rep := Verify(snap, plan, st, w, now)
	if err := s.Store.SaveReport(ctx, leagueID, rep); err != nil {
		return nil, err
	}
	rec, err := s.Store.Sync(ctx, leagueID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		rec = &SyncRecord{LeagueID: leagueID}
	}
	rec.FollowSince = since
	done := s.now()
	rec.LastAttemptAt, rec.LastSyncedAt, rec.LastError, rec.Pending, rec.RequestedAt = &done, &now, "", "", nil
	rec.Note = ""
	if create == nil {
		// An automatic re-sync says only what it cancelled (the first one
		// after follow mode was turned on): no notice every few hours.
		if !o.auto || cancelled != (Cancelled{}) {
			rec.Note = cancelled.Note()
		}
		if n := bf.note(); n != "" {
			rec.Note = strings.TrimSpace(rec.Note + " " + n)
		}
	}
	rec.Fingerprint, rec.Failures, rec.RetryAt = fp, 0, nil
	if err := s.Store.SaveSync(ctx, *rec); err != nil {
		return nil, err
	}
	if s.Notify != nil {
		s.Notify.Notify(ctx, league.Change{LeagueID: leagueID, Kind: league.ChangeLeague})
	}
	if create == nil {
		s.announce(ctx, st, w, now, since)
	}
	return &rep, nil
}

// Report returns the league's latest verification report, or nil.
func (s *Service) Report(ctx context.Context, leagueID string) (*Report, error) {
	return s.Store.LatestReport(ctx, leagueID)
}
