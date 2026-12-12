package stats

import (
	"crypto/sha256"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

// timeline lists the observations of one key, oldest first: the stored
// payloads ("A") and their later sightings ("A again"), with final ones
// marked "A*".
func timeline(t *testing.T, repo Repo, kind string, gw int, ref string) []string {
	t.Helper()
	type obs struct {
		at   time.Time
		name string
	}
	var out []obs
	switch r := repo.(type) {
	case *Memory:
		r.mu.Lock()
		for _, s := range r.snapshots {
			if s.key.kind == kind && s.key.gameweek == gw && s.key.ref == ref {
				out = append(out, obs{s.fetchedAt, payloadName(s.key, s.final)})
			}
		}
		for _, v := range r.seen {
			if k := r.snapshots[v.snapshot].key; k.kind == kind && k.gameweek == gw && k.ref == ref {
				out = append(out, obs{v.fetchedAt, payloadName(k, false) + " again"})
			}
		}
		r.mu.Unlock()
	case *Postgres:
		rows, err := r.pool.Query(ctx,
			`SELECT fetched_at, payload->>'v' || CASE WHEN final THEN '*' ELSE '' END FROM stat_snapshots
			 WHERE kind = $1 AND coalesce(gameweek, 0) = $2 AND ref = $3
			 UNION ALL
			 SELECT v.fetched_at, s.payload->>'v' || ' again' FROM stat_snapshot_seen v JOIN stat_snapshots s ON s.id = v.snapshot_id
			 WHERE v.kind = $1 AND coalesce(v.gameweek, 0) = $2 AND v.ref = $3`, kind, gw, ref)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var o obs
			if err := rows.Scan(&o.at, &o.name); err != nil {
				t.Fatal(err)
			}
			out = append(out, o)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	slices.SortStableFunc(out, func(a, b obs) int { return a.at.Compare(b.at) })
	names := make([]string, len(out))
	for i, o := range out {
		names[i] = o.name
	}
	return names
}

// payloadName finds the test payload {"v":"A"} whose hash is k's.
func payloadName(k memSnapKey, final bool) string {
	for _, n := range []string{"A", "B", "C"} {
		if k.hash == sha256.Sum256(payload(n)) {
			if final {
				return n + "*"
			}
			return n
		}
	}
	return "?"
}

func payload(name string) []byte { return []byte(`{"v":"` + name + `"}`) }

// Every payload is stored once per kind, gameweek and ref, however often
// it is fetched: an identical payload twice is one row. A payload that
// comes back after another (A, B, A) keeps its one row and gains a
// sighting, so the order of what FPL said survives; an identical
// consecutive fetch records nothing. Archive dedupes the same way.
func TestSnapshotsStoredOnce(t *testing.T) {
	impls(t, func(t *testing.T, repo Repo) {
		base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
		at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }
		gw := func(checked bool) Gameweek {
			return Gameweek{Number: 5, Name: "Gameweek 5", DeadlineAt: base, WaiverDeadlineAt: base, TradeDeadlineAt: base, DataChecked: checked}
		}
		if err := repo.Apply(ctx, Batch{Gameweeks: []Gameweek{gw(false)}}); err != nil {
			t.Fatal(err)
		}
		live := func(i int, name string) {
			t.Helper()
			if err := repo.Apply(ctx, Batch{Snapshots: []Snapshot{{Kind: "live", Gameweek: 5, FetchedAt: at(i), Payload: payload(name)}}}); err != nil {
				t.Fatal(err)
			}
		}
		live(0, "A")
		live(1, "A")
		if got := timeline(t, repo, "live", 5, ""); fmt.Sprint(got) != "[A]" {
			t.Fatalf("A twice: %v, want one row", got)
		}
		live(2, "B")
		live(3, "A")
		live(4, "A")
		live(5, "B")
		if got := timeline(t, repo, "live", 5, ""); fmt.Sprint(got) != "[A B A again B again]" {
			t.Fatalf("A A B A A B: %v", got)
		}
		// Checked: the payload taken now is final, even an earlier copy.
		if err := repo.Apply(ctx, Batch{Gameweeks: []Gameweek{gw(true)}}); err != nil {
			t.Fatal(err)
		}
		live(6, "A")
		if got := timeline(t, repo, "live", 5, ""); fmt.Sprint(got) != "[A* B A again B again A again]" {
			t.Fatalf("after the check: %v", got)
		}

		a, ok := repo.(Archive)
		if !ok {
			t.Fatal("repo is not an Archive")
		}
		arch := func(i int, ref, name string) {
			t.Helper()
			if err := a.Archive(ctx, Snapshot{Kind: "league_details", Ref: ref, FetchedAt: at(i), Payload: payload(name)}); err != nil {
				t.Fatal(err)
			}
		}
		arch(0, "111", "A")
		arch(1, "111", "A")
		arch(1, "222", "A") // another league: its own row
		arch(2, "111", "C")
		arch(3, "111", "A")
		if got := timeline(t, repo, "league_details", 0, "111"); fmt.Sprint(got) != "[A C A again]" {
			t.Fatalf("league 111: %v", got)
		}
		if got := timeline(t, repo, "league_details", 0, "222"); fmt.Sprint(got) != "[A]" {
			t.Fatalf("league 222: %v", got)
		}
		// The same payload under another kind is its own row too.
		if got := timeline(t, repo, "live", 5, ""); len(got) != 5 {
			t.Fatalf("live after archiving: %v", got)
		}
	})
}

// The Archiver stores what the ingest does not, in the background: the
// ingest's kinds and non-JSON bodies are not stored, a repeated payload
// costs no write, and Close waits for the queue.
func TestArchiver(t *testing.T) {
	repo := NewMemory()
	var logs strings.Builder
	a := NewArchiver(repo, slog.New(slog.NewTextHandler(&logs, nil)))
	go a.Run()
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	a.Add(Snapshot{Kind: "bootstrap", FetchedAt: now, Payload: payload("A")})
	a.Add(Snapshot{Kind: "live", Gameweek: 3, FetchedAt: now, Payload: payload("A")})
	for i := range 3 {
		a.Add(Snapshot{Kind: "game", FetchedAt: now.Add(time.Duration(i) * time.Minute), Payload: payload("A")})
	}
	a.Add(Snapshot{Kind: "entry_picks", Gameweek: 3, Ref: "42", FetchedAt: now, Payload: payload("B")})
	a.Add(Snapshot{Kind: "element_summary", Ref: "7", FetchedAt: now, Payload: []byte("<html>")})
	a.Close()
	a.Add(Snapshot{Kind: "game", FetchedAt: now, Payload: payload("C")}) // after Close: dropped, no panic
	if repo.SnapshotCount != 2 {
		t.Fatalf("stored %d snapshots, want 2 (game, entry_picks)", repo.SnapshotCount)
	}
	if got := timeline(t, repo, "entry_picks", 3, "42"); fmt.Sprint(got) != "[B]" {
		t.Fatalf("entry picks: %v", got)
	}
	if !strings.Contains(logs.String(), "not JSON") {
		t.Fatalf("logs %q: want the non-JSON body reported", logs.String())
	}
}
