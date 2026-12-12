package stats

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/store/storetest"
)

// Pruning keeps the newest n snapshots per kind and gameweek and every
// final one.
func TestPruneSnapshots(t *testing.T) {
	pool := storetest.New(t)
	repo := NewPostgres(pool)
	ctx := context.Background()
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	gw := func(n int, checked bool) Gameweek {
		return Gameweek{Number: n, Name: fmt.Sprint("Gameweek ", n), DeadlineAt: base, WaiverDeadlineAt: base, TradeDeadlineAt: base, DataChecked: checked}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO seasons (id) VALUES ($1)`, Season); err != nil {
		t.Fatal(err)
	}
	if err := repo.Apply(ctx, Batch{Gameweeks: []Gameweek{gw(1, false), gw(2, false)}}); err != nil {
		t.Fatal(err)
	}
	snap := func(g, i int) Snapshot {
		return Snapshot{Kind: "live", Gameweek: g, FetchedAt: base.Add(time.Duration(i) * time.Minute), Payload: []byte(fmt.Sprintf(`{"n":%d}`, i))}
	}
	for i := range 5 {
		if err := repo.Apply(ctx, Batch{Snapshots: []Snapshot{snap(1, i), snap(2, i)}}); err != nil {
			t.Fatal(err)
		}
	}
	// Gameweek 1 is checked: its next snapshot is final.
	if err := repo.Apply(ctx, Batch{Gameweeks: []Gameweek{gw(1, true)}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Apply(ctx, Batch{Snapshots: []Snapshot{snap(1, 9)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PruneSnapshots(ctx, 0); err == nil {
		t.Fatal("PruneSnapshots(0) deleted; want it refused (keep everything is the default)")
	}
	n, err := repo.PruneSnapshots(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	// gw1: 6 snapshots, the newest is final and in the newest 2 -> 4 go.
	// gw2: 5 snapshots, keep 2 -> 3 go.
	if n != 7 {
		t.Fatalf("pruned %d, want 7", n)
	}
	var left, final int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE final) FROM stat_snapshots`).Scan(&left, &final); err != nil {
		t.Fatal(err)
	}
	if left != 4 || final != 1 {
		t.Fatalf("left %d (final %d)", left, final)
	}
	// A final snapshot outside the newest n stays.
	for i := 10; i < 13; i++ {
		if err := repo.Apply(ctx, Batch{Snapshots: []Snapshot{snap(1, i)}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.PruneSnapshots(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE final) FROM stat_snapshots WHERE gameweek = 1`).Scan(&final); err != nil {
		t.Fatal(err)
	}
	if final != 4 {
		t.Fatalf("final snapshots of gameweek 1 = %d, want 4", final)
	}
}

// A payload is as new as its latest observation, row or sighting: after
// A, B, A pruning to one keeps A. Equal times break the same way in both
// stores: a sighting beats a row, then the later row wins.
func TestPruneSnapshotsByLatestObservation(t *testing.T) {
	impls(t, func(t *testing.T, repo Repo) {
		base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
		arch := func(kind string, gw, i int, name string) {
			t.Helper()
			if err := repo.(Archive).Archive(ctx, Snapshot{Kind: kind, Gameweek: gw, FetchedAt: base.Add(time.Duration(i) * time.Minute),
				Payload: payload(name)}); err != nil {
				t.Fatal(err)
			}
		}
		arch("live", 1, 0, "A")
		arch("live", 1, 1, "B")
		arch("live", 1, 2, "A") // a sighting: A is the newest
		arch("game", 0, 5, "A")
		arch("game", 0, 5, "B") // same time, later row: B is the newest
		arch("event_status", 0, 0, "A")
		arch("event_status", 0, 1, "B")
		arch("event_status", 0, 1, "A") // a sighting at B's time: A is the newest
		if got := timeline(t, repo, "event_status", 0, ""); fmt.Sprint(got) != "[A B A again]" {
			t.Fatalf("event_status before pruning: %v", got)
		}
		n, err := repo.(interface {
			PruneSnapshots(context.Context, int) (int, error)
		}).PruneSnapshots(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if n != 3 {
			t.Fatalf("pruned %d, want 3 (live B, game A, event_status B)", n)
		}
		for _, c := range []struct {
			kind string
			gw   int
			want string
		}{
			{"live", 1, "[A A again]"},
			{"game", 0, "[B]"},
			{"event_status", 0, "[A A again]"},
		} {
			if got := fmt.Sprint(timeline(t, repo, c.kind, c.gw, "")); got != c.want {
				t.Errorf("%s after pruning: %s, want %s", c.kind, got, c.want)
			}
		}
		// The memory store's indexes survive the compaction: A again is
		// still a sighting of the kept row, B a new row.
		arch("live", 1, 3, "B")
		arch("live", 1, 4, "A")
		if got := fmt.Sprint(timeline(t, repo, "live", 1, "")); got != "[A A again B A again]" {
			t.Errorf("live after pruning and two fetches: %s", got)
		}
	})
}
