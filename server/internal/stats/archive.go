package stats

import (
	"context"
	"crypto/sha256"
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

// Archiver keeps every FPL payload the ingest does not store (league
// endpoints, classic FPL, gameweek status), off the fetching goroutine:
// Add never blocks, never fails a fetch and makes no request. A payload
// equal to the last one archived for its key is skipped without a query;
// the store dedupes the rest. Run it with Run; Close drains it.
type Archiver struct {
	store Archive
	log   *slog.Logger
	ch    chan Snapshot
	done  chan struct{}

	mu     sync.Mutex
	closed bool
	last   map[archiveKey][sha256.Size]byte // touched by Run only
}

type archiveKey struct {
	kind, ref string
	gameweek  int
}

// ingestKinds are stored by the ingest, in its transaction (with their
// final flag): the Archiver leaves them alone.
var ingestKinds = map[string]bool{"bootstrap": true, "live": true}

// NewArchiver returns an Archiver writing to store.
func NewArchiver(store Archive, log *slog.Logger) *Archiver {
	if log == nil {
		log = slog.Default()
	}
	return &Archiver{store: store, log: log, ch: make(chan Snapshot, archiveQueue), done: make(chan struct{}),
		last: map[archiveKey][sha256.Size]byte{}}
}

// Add queues a payload. It drops payloads of the ingest's kinds, and any
// when the queue is full or the Archiver closed.
func (a *Archiver) Add(s Snapshot) {
	if ingestKinds[s.Kind] {
		return
	}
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
	for s := range a.ch {
		a.write(s)
	}
}

// Close stops accepting payloads and waits for the queued ones (Run must
// be running).
func (a *Archiver) Close() {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		close(a.ch)
	}
	a.mu.Unlock()
	<-a.done
}

func (a *Archiver) write(s Snapshot) {
	k := archiveKey{kind: s.Kind, ref: s.Ref, gameweek: s.Gameweek}
	sum := sha256.Sum256(s.Payload)
	if prev, ok := a.last[k]; ok && prev == sum {
		return
	}
	if !json.Valid(s.Payload) {
		a.log.Warn("fpl archive: payload is not JSON, not stored", "kind", s.Kind, "ref", s.Ref, "bytes", len(s.Payload))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), archiveTimeout)
	defer cancel()
	if err := a.store.Archive(ctx, s); err != nil {
		a.log.Error("fpl archive write failed", "kind", s.Kind, "gameweek", s.Gameweek, "ref", s.Ref, "err", err)
		return
	}
	a.last[k] = sum
}
