package stats

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"
)

// Archive stores one raw payload in stat_snapshots, deduplicated like an
// ingest's snapshots (Postgres.Archive, Memory.Archive).
type Archive interface {
	Archive(ctx context.Context, s Snapshot) error
}

// archiveQueue bounds the payloads waiting to be written; a fuller queue
// drops (and logs) rather than slow a fetch.
const archiveQueue = 256

// archiveTimeout bounds one write.
const archiveTimeout = 30 * time.Second

// DefaultArchiveDrain bounds Close. The API's HTTP shutdown and job stop
// take up to SHUTDOWN_TIMEOUT (10 s) each before it; with this the whole
// shutdown stays under the container's 30 s stop grace period.
const DefaultArchiveDrain = 5 * time.Second

// Archiver keeps every FPL payload, off the fetching goroutine: Add never
// blocks, never fails a fetch and makes no request. The store dedupes
// (a payload already stored for its key costs a lookup, not a row), so
// the ingest's own kinds (bootstrap, live) come through too: a bootstrap
// fetched outside an ingest (fixtures, the season's index) is kept, and
// one the ingest stores as well is stored once. Run it with Run; Close
// drains it.
type Archiver struct {
	store Archive
	log   *slog.Logger
	ch    chan Snapshot
	done  chan struct{}
	// Drain bounds Close (DefaultArchiveDrain); set before Run.
	Drain time.Duration

	ctx    context.Context // cancelled when the drain runs out
	cancel context.CancelFunc

	mu     sync.Mutex
	closed bool
}

// NewArchiver returns an Archiver writing to store.
func NewArchiver(store Archive, log *slog.Logger) *Archiver {
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Archiver{store: store, log: log, ch: make(chan Snapshot, archiveQueue), done: make(chan struct{}),
		Drain: DefaultArchiveDrain, ctx: ctx, cancel: cancel}
}

// Add queues a payload. It drops it when the queue is full or the
// Archiver closed.
func (a *Archiver) Add(s Snapshot) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	select {
	case a.ch <- s:
	default:
		a.log.Warn("fpl archive queue full, payload dropped", "kind", s.Kind, "gameweek", s.Gameweek, "ref", s.Ref)
	}
}

// Run writes queued payloads until Close.
func (a *Archiver) Run() {
	defer close(a.done)
	dropped := 0
	for s := range a.ch {
		if a.ctx.Err() != nil {
			dropped++
			continue
		}
		if err := a.write(s); err != nil {
			if a.ctx.Err() != nil {
				dropped++
				continue
			}
			a.log.Error("fpl archive write failed", "kind", s.Kind, "gameweek", s.Gameweek, "ref", s.Ref, "err", err)
		}
	}
	if dropped > 0 {
		a.log.Warn("fpl archive: drain ran out at shutdown, payloads dropped", "dropped", dropped, "drain", a.Drain)
	}
}

// Close stops accepting payloads and waits for the queued ones (Run must
// be running), at most Drain: then it cancels the write in flight, drops
// the rest and logs how many.
func (a *Archiver) Close() {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		close(a.ch)
	}
	a.mu.Unlock()
	t := time.NewTimer(a.Drain)
	defer t.Stop()
	select {
	case <-a.done:
	case <-t.C:
		a.cancel()
		<-a.done
	}
	a.cancel()
}

func (a *Archiver) write(s Snapshot) error {
	if !json.Valid(s.Payload) {
		a.log.Warn("fpl archive: payload is not JSON, not stored", "kind", s.Kind, "ref", s.Ref, "bytes", len(s.Payload))
		return nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, archiveTimeout)
	defer cancel()
	return a.store.Archive(ctx, s)
}
