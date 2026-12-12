package stats

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"
)

// Memory is the in-memory Repo, for unit tests and the database-less dev
// server.
type Memory struct {
	mu        sync.Mutex
	clubs     map[string]Club
	players   map[string]Player
	gameweeks map[int]Gameweek
	fixtures  map[string]Fixture
	rows      map[[2]string]PlayerFixture // by player, fixture
	gwStats   map[int]map[string]PlayerGameweek
	status    *Status
	poll      PollState
	rescore   map[int]int64        // gameweek -> mark version
	checked   map[int]bool         // StartsChecked
	version   int64                // the last mark version
	external  map[[3]string]string // provider, entity, external id -> id
	snapshots []memSnapshot        // stored payloads, oldest first
	snapIndex map[memSnapKey]int   // key and payload hash -> index in snapshots
	seen      []memSeen            // later sightings (stat_snapshot_seen)
	issued    map[int]int64        // gameweek -> last live ticket issued (Memory holds one season)
	ingested  map[int]int64        // gameweek -> highest live ticket applied
	// SnapshotCount counts stored (deduplicated) snapshots, for tests.
	SnapshotCount int
}

// memSnapKey is a payload's identity: kind, gameweek, ref and hash.
type memSnapKey struct {
	kind, ref string
	gameweek  int
	hash      [sha256.Size]byte
}

type memSnapshot struct {
	key       memSnapKey
	fetchedAt time.Time
	final     bool
}

type memSeen struct {
	snapshot  int // index in snapshots
	fetchedAt time.Time
}

var _ Repo = (*Memory)(nil)

// NewMemory returns an empty repository.
func NewMemory() *Memory {
	return &Memory{
		clubs:     map[string]Club{},
		players:   map[string]Player{},
		gameweeks: map[int]Gameweek{},
		fixtures:  map[string]Fixture{},
		rows:      map[[2]string]PlayerFixture{},
		gwStats:   map[int]map[string]PlayerGameweek{},
		rescore:   map[int]int64{},
		checked:   map[int]bool{},
		external:  map[[3]string]string{},
		snapIndex: map[memSnapKey]int{},
	}
}

func values[K comparable, V any](m map[K]V, less func(a, b V) int) []V {
	out := make([]V, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	slices.SortFunc(out, less)
	return out
}

func (m *Memory) Clubs(context.Context) ([]Club, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return values(m.clubs, func(a, b Club) int { return cmp.Compare(a.Name, b.Name) }), nil
}

func (m *Memory) Players(context.Context) ([]Player, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return values(m.players, func(a, b Player) int { return cmp.Compare(a.ID, b.ID) }), nil
}

func (m *Memory) Gameweeks(context.Context) ([]Gameweek, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return values(m.gameweeks, func(a, b Gameweek) int { return cmp.Compare(a.Number, b.Number) }), nil
}

func (m *Memory) Fixtures(context.Context) ([]Fixture, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return values(m.fixtures, compareFixtures), nil
}

// compareFixtures orders by kickoff (unscheduled last), then id.
func compareFixtures(a, b Fixture) int {
	switch {
	case a.KickoffAt == nil && b.KickoffAt != nil:
		return 1
	case a.KickoffAt != nil && b.KickoffAt == nil:
		return -1
	case a.KickoffAt != nil && !a.KickoffAt.Equal(*b.KickoffAt):
		return a.KickoffAt.Compare(*b.KickoffAt)
	}
	return cmp.Compare(a.ID, b.ID)
}

func (m *Memory) PlayerFixtures(_ context.Context, gw int) ([]PlayerFixture, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PlayerFixture
	for _, r := range m.rows {
		if gw == 0 || r.Gameweek == gw {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b PlayerFixture) int {
		return cmp.Or(cmp.Compare(a.Gameweek, b.Gameweek), cmp.Compare(a.PlayerID, b.PlayerID), cmp.Compare(a.FixtureID, b.FixtureID))
	})
	return out, nil
}

func (m *Memory) PlayerGameweeks(_ context.Context, gw int) ([]PlayerGameweek, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PlayerGameweek
	for g, players := range m.gwStats {
		if gw == 0 || g == gw {
			for _, p := range players {
				out = append(out, p)
			}
		}
	}
	slices.SortFunc(out, comparePlayerGameweeks)
	return out, nil
}

func (m *Memory) PlayerGameweeksOf(_ context.Context, playerID string) ([]PlayerGameweek, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PlayerGameweek
	for _, players := range m.gwStats {
		if p, ok := players[playerID]; ok {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, comparePlayerGameweeks)
	return out, nil
}

func comparePlayerGameweeks(a, b PlayerGameweek) int {
	return cmp.Or(cmp.Compare(a.Gameweek, b.Gameweek), cmp.Compare(a.PlayerID, b.PlayerID))
}

func (m *Memory) Status(context.Context) (Status, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status == nil {
		return Status{}, false, nil
	}
	return *m.status, true, nil
}

func (m *Memory) PollState(context.Context) (PollState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.poll, nil
}

func (m *Memory) SavePollState(_ context.Context, ps PollState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.poll = ps
	return nil
}

func (m *Memory) RescorePending(context.Context) ([]RescoreMark, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RescoreMark, 0, len(m.rescore))
	for g, v := range m.rescore {
		out = append(out, RescoreMark{Gameweek: g, Version: v})
	}
	slices.SortFunc(out, func(a, b RescoreMark) int { return cmp.Compare(a.Gameweek, b.Gameweek) })
	return out, nil
}

func (m *Memory) ClearRescore(_ context.Context, mk RescoreMark) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.rescore[mk.Gameweek]; ok && v == mk.Version {
		delete(m.rescore, mk.Gameweek)
	}
	return nil
}

func (m *Memory) StartsChecked(context.Context) (map[int]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.checked), nil
}

func (m *Memory) MarkStartsChecked(_ context.Context, gw int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checked[gw] = true
	return nil
}

func (m *Memory) ExternalIDs(_ context.Context, provider, entity string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for k, v := range m.external {
		if k[0] == provider && k[1] == entity {
			out[k[2]] = v
		}
	}
	return out, nil
}

// sameRow compares the values an ingest produces (not Rev).
func sameRow(a, b PlayerFixture) bool {
	if !slices.Equal(a.Breakdown, b.Breakdown) {
		return false
	}
	a.Rev, b.Rev = 0, 0
	a.Breakdown, b.Breakdown = nil, nil
	return reflect.DeepEqual(a, b)
}

func (m *Memory) LiveTicket(_ context.Context, gw int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.issued == nil {
		m.issued = map[int]int64{}
	}
	m.issued[gw]++
	return m.issued[gw], nil
}

func (m *Memory) LiveIssued(_ context.Context) (map[int]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[int]int64{}
	maps.Copy(out, m.issued)
	return out, nil
}

func (m *Memory) Apply(_ context.Context, b Batch) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mp := range b.Mappings {
		if id, ok := m.external[[3]string{b.Provider, mp.Entity, mp.ExternalID}]; ok && id != mp.ID {
			return ErrIDTaken
		}
	}
	// Under m.mu, like the rows it guards: the check and the write are one.
	if lv := b.Live; lv != nil {
		if lv.Ticket > 0 && m.ingested[lv.Gameweek] > lv.Ticket {
			return ErrStale
		}
		if m.ingested == nil {
			m.ingested = map[int]int64{}
		}
		if lv.Base != nil {
			var rows []PlayerFixture
			for _, r := range m.rows {
				if r.Gameweek == lv.Gameweek {
					rows = append(rows, r)
				}
			}
			if lv.Base.moved(rows, func(id string) string { return m.fixtures[id].Status }) {
				return errBaseMoved
			}
		}
		m.ingested[lv.Gameweek] = max(m.ingested[lv.Gameweek], lv.Ticket)
	}
	for _, mp := range b.Mappings {
		m.external[[3]string{b.Provider, mp.Entity, mp.ExternalID}] = mp.ID
	}
	for _, c := range b.Clubs {
		m.clubs[c.ID] = c
	}
	for _, p := range b.Players {
		if !b.SetPiecesKnown {
			p.SetPieces = m.players[p.ID].SetPieces
		}
		m.players[p.ID] = p
	}
	for _, g := range b.Gameweeks {
		m.gameweeks[g.Number] = g
	}
	for _, f := range b.Fixtures {
		if old, ok := m.fixtures[f.ID]; ok && b.FixturesAsOf != nil && m.ingested[f.Gameweek] > b.FixturesAsOf[f.Gameweek] && old.Started() {
			// Only live progress outranks the season; an unplayed fixture
			// takes the season's status.
			f.Status, f.HomeScore, f.AwayScore = old.Status, old.HomeScore, old.AwayScore
		}
		m.fixtures[f.ID] = f
	}
	if b.Status != nil {
		st := *b.Status
		m.status = &st
	}
	if b.Live != nil {
		keep := map[[2]string]bool{}
		for _, r := range b.Live.Rows {
			k := [2]string{r.PlayerID, r.FixtureID}
			keep[k] = true
			r.Gameweek = b.Live.Gameweek
			old, ok := m.rows[k]
			switch {
			case !ok:
				r.Rev = 1
			case sameRow(old, r):
				continue
			default:
				r.Rev = old.Rev + 1
			}
			m.rows[k] = r
		}
		for k, r := range m.rows {
			if r.Gameweek == b.Live.Gameweek && !keep[k] {
				delete(m.rows, k)
			}
		}
		if b.Live.Players != nil {
			players := map[string]PlayerGameweek{}
			for _, p := range b.Live.Players {
				p.Gameweek = b.Live.Gameweek
				players[p.PlayerID] = p
			}
			m.gwStats[b.Live.Gameweek] = players
		}
	}
	for _, g := range b.Rescore {
		m.version++
		m.rescore[g] = m.version
	}
	for _, s := range b.Snapshots {
		m.saveSnapshot(s)
	}
	return nil
}

// Archive is Postgres.Archive.
func (m *Memory) Archive(_ context.Context, s Snapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saveSnapshot(s)
	return nil
}

// saveSnapshot is the Postgres saveSnapshot: once per key and payload, a
// sighting when it comes back after another payload. Under m.mu.
func (m *Memory) saveSnapshot(s Snapshot) {
	k := memSnapKey{kind: s.Kind, ref: s.Ref, gameweek: s.Gameweek, hash: sha256.Sum256(s.Payload)}
	checked := s.Gameweek != 0 && m.gameweeks[s.Gameweek].DataChecked
	i, ok := m.snapIndex[k]
	if !ok {
		m.snapIndex[k] = len(m.snapshots)
		m.snapshots = append(m.snapshots, memSnapshot{key: k, fetchedAt: s.FetchedAt, final: checked})
		m.SnapshotCount++
		return
	}
	if checked {
		m.snapshots[i].final = true
	}
	same := func(o memSnapKey) bool { return o.kind == k.kind && o.gameweek == k.gameweek && o.ref == k.ref }
	var latest memObs
	for j, x := range m.snapshots {
		if same(x.key) {
			latest = latest.max(memObs{at: x.fetchedAt, snapshot: j, ok: true})
		}
	}
	for _, x := range m.seen {
		if same(m.snapshots[x.snapshot].key) {
			latest = latest.max(memObs{at: x.fetchedAt, seen: true, snapshot: x.snapshot, ok: true})
		}
	}
	if latest.snapshot != i && !slices.Contains(m.seen, memSeen{snapshot: i, fetchedAt: s.FetchedAt}) {
		m.seen = append(m.seen, memSeen{snapshot: i, fetchedAt: s.FetchedAt})
	}
}

// memObs is an observation of a payload: its row or a sighting.
type memObs struct {
	at       time.Time
	seen     bool // a sighting
	snapshot int  // index in snapshots (the id order)
	ok       bool
}

// compare orders observations as Postgres does: by time; on a tie a
// sighting after a row, then by id. Not ok is before everything.
func (o memObs) compare(p memObs) int {
	if o.ok != p.ok {
		if p.ok {
			return -1
		}
		return 1
	}
	return cmp.Or(o.at.Compare(p.at), boolCmp(o.seen, p.seen), cmp.Compare(o.snapshot, p.snapshot))
}

// max is the later observation.
func (o memObs) max(p memObs) memObs {
	if p.compare(o) > 0 {
		return p
	}
	return o
}

func boolCmp(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// PruneSnapshots is Postgres.PruneSnapshots.
func (m *Memory) PruneSnapshots(_ context.Context, keep int) (int, error) {
	if keep < 1 {
		return 0, errors.New("stats: PruneSnapshots needs keep >= 1")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	type group struct {
		kind, ref string
		gameweek  int
	}
	last := make([]memObs, len(m.snapshots))
	byGroup := map[group][]int{}
	for i, x := range m.snapshots {
		last[i] = memObs{at: x.fetchedAt, snapshot: i, ok: true}
		g := group{x.key.kind, x.key.ref, x.key.gameweek}
		byGroup[g] = append(byGroup[g], i)
	}
	for _, v := range m.seen {
		last[v.snapshot] = last[v.snapshot].max(memObs{at: v.fetchedAt, seen: true, snapshot: v.snapshot, ok: true})
	}
	drop := map[int]bool{}
	for _, idx := range byGroup {
		slices.SortFunc(idx, func(a, b int) int { return last[b].compare(last[a]) }) // newest first
		for _, i := range idx[min(keep, len(idx)):] {
			if !m.snapshots[i].final {
				drop[i] = true
			}
		}
	}
	if len(drop) == 0 {
		return 0, nil
	}
	moved := make([]int, len(m.snapshots))
	var kept []memSnapshot
	for i, x := range m.snapshots {
		if drop[i] {
			delete(m.snapIndex, x.key)
			continue
		}
		moved[i] = len(kept)
		m.snapIndex[x.key] = len(kept)
		kept = append(kept, x)
	}
	var seen []memSeen
	for _, v := range m.seen {
		if !drop[v.snapshot] {
			seen = append(seen, memSeen{snapshot: moved[v.snapshot], fetchedAt: v.fetchedAt})
		}
	}
	m.snapshots, m.seen = kept, seen
	return len(drop), nil
}
