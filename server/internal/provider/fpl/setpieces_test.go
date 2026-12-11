package fpl

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/provider"
)

func setPiecesByCode(t *testing.T, c *Client) map[string]provider.SetPieces {
	t.Helper()
	b, err := c.Bootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]provider.SetPieces{}
	for _, p := range b.Players {
		out[p.ExternalID] = p.SetPieces
	}
	return out
}

func order(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// Draft's bootstrap leaves the set-piece orders null, so they come from
// classic's, joined on code. A 0 order is "not on the list".
func TestBootstrapTakesSetPiecesFromClassicByCode(t *testing.T) {
	got := setPiecesByCode(t, dirClient())
	for code, want := range map[string][3]int{
		"1003": {1, 2, 0}, // Calder: penalties 1st, corners 2nd
		"1004": {2, 0, 1}, // Okafor: penalties 2nd, direct free kicks 1st
		"1001": {0, 0, 0}, // Brandt: penalties_order 0
		"1002": {0, 0, 0}, // Marlow: none
	} {
		sp := got[code]
		if g := [3]int{order(sp.Penalties), order(sp.CornersAndIndirectFreekicks), order(sp.DirectFreekicks)}; g != want {
			t.Errorf("player %s set pieces = %v, want %v", code, g, want)
		}
	}
	if sp := got["1001"]; sp != (provider.SetPieces{}) {
		t.Errorf("a 0 order is kept: %+v", sp)
	}
}

// A classic outage never blocks the Draft sync: the last good orders are
// kept, and before any good read the players have none.
func TestBootstrapKeepsLastSetPiecesWhenClassicFails(t *testing.T) {
	fsys := testFS(t, nil)
	good := fsys["classic/bootstrap-static.json"]
	delete(fsys, "classic/bootstrap-static.json")
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	c := New(Options{Transport: DirTransport{FS: fsys}, Logger: quiet(), MinInterval: -1,
		Now: func() time.Time { return now }})
	if sp := setPiecesByCode(t, c)["1003"]; sp != (provider.SetPieces{}) {
		t.Errorf("no classic yet: %+v", sp)
	}
	fsys["classic/bootstrap-static.json"] = good
	if sp := setPiecesByCode(t, c)["1003"]; order(sp.Penalties) != 1 {
		t.Fatalf("classic back: %+v", sp)
	}
	fsys["classic/bootstrap-static.json"] = &fstest.MapFile{Data: []byte(`{"elements": []}`)}
	now = now.Add(2 * time.Hour) // the good read is stale: classic is read again
	if sp := setPiecesByCode(t, c)["1003"]; order(sp.Penalties) != 1 || order(sp.CornersAndIndirectFreekicks) != 2 {
		t.Errorf("classic invalid: last good orders lost: %+v", sp)
	}
}

// SetPiecesKnown says whether the orders are a real read: false only when
// classic fails before any good read (e.g. after a restart).
func TestBootstrapSetPiecesKnown(t *testing.T) {
	fsys := testFS(t, nil)
	good := fsys["classic/bootstrap-static.json"]
	delete(fsys, "classic/bootstrap-static.json")
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	c := New(Options{Transport: DirTransport{FS: fsys}, Logger: quiet(), MinInterval: -1,
		Now: func() time.Time { return now }})
	known := func() bool {
		t.Helper()
		b, err := c.Bootstrap(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return b.SetPiecesKnown
	}
	if known() {
		t.Error("classic failed with no last good read: known")
	}
	fsys["classic/bootstrap-static.json"] = good
	if !known() {
		t.Error("classic read: not known")
	}
	delete(fsys, "classic/bootstrap-static.json")
	now = now.Add(2 * time.Hour)
	if !known() {
		t.Error("classic failed after a good read: last good orders not known")
	}
}

// Bootstrap runs in the Draft sync and mid-match in live scoring: a good
// classic read serves the set pieces for an hour before classic is read
// again.
func TestBootstrapReusesARecentClassicRead(t *testing.T) {
	s, c, _ := newServer(t, nil)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	c.opts.Now = func() time.Time { return now }
	const classic = "/classic/api/bootstrap-static/"
	for _, step := range []struct {
		after time.Duration
		hits  int
	}{
		{0, 1},                // first read
		{59 * time.Minute, 1}, // 59 minutes old: reused
		{time.Minute, 2},      // 60 minutes old: read again
		{time.Minute, 2},      // 1 minute old: reused
	} {
		now = now.Add(step.after)
		if sp := setPiecesByCode(t, c)["1003"]; order(sp.Penalties) != 1 {
			t.Fatalf("set pieces = %+v", sp)
		}
		if got := s.hits[classic]; got != step.hits {
			t.Errorf("after +%v: classic hits = %d, want %d", step.after, got, step.hits)
		}
	}
	if s.hits["/api/bootstrap-static"] != 4 {
		t.Errorf("Draft hits = %d, want 4", s.hits["/api/bootstrap-static"])
	}
}

// A classic failure costs one attempt: no retry, no backoff and no
// Retry-After wait, however long classic asks for.
func TestBootstrapTriesClassicOnceWithoutWaiting(t *testing.T) {
	s, c, ns := newServer(t, func(w http.ResponseWriter, r *http.Request, _ int) bool {
		if strings.HasPrefix(r.URL.Path, "/classic/") {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
		return false
	})
	b, err := c.Bootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if b.SetPiecesKnown {
		t.Error("classic failed with no last good read: known")
	}
	if got := s.hits["/classic/api/bootstrap-static/"]; got != 1 {
		t.Errorf("classic attempts = %d, want 1", got)
	}
	if len(ns.waits) != 0 {
		t.Errorf("waits = %v, want none", ns.waits)
	}
	// Not cached as a good read: the next Bootstrap tries classic again.
	if _, err := c.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.hits["/classic/api/bootstrap-static/"]; got != 2 {
		t.Errorf("classic attempts after a retry = %d, want 2", got)
	}
}

// deadlines records how long each request had left, by host.
type deadlines struct {
	next http.RoundTripper
	mu   sync.Mutex
	left map[string]time.Duration
}

func (d *deadlines) RoundTrip(r *http.Request) (*http.Response, error) {
	if dl, ok := r.Context().Deadline(); ok {
		d.mu.Lock()
		d.left[r.URL.Host+r.URL.Path] = time.Until(dl)
		d.mu.Unlock()
	}
	return d.next.RoundTrip(r)
}

// The classic set-piece read gets at most 5s; Draft keeps its 15s Timeout.
func TestBootstrapBoundsClassicTo5s(t *testing.T) {
	tr := &deadlines{next: DirTransport{FS: os.DirFS("testdata")}, left: map[string]time.Duration{}}
	c := New(Options{Transport: tr, Logger: quiet(), MinInterval: -1})
	if _, err := c.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	classic := tr.left[classicHost+"/api/bootstrap-static/"]
	if classic <= 4*time.Second || classic > 5*time.Second {
		t.Errorf("classic time left = %v, want just under 5s", classic)
	}
	draft := tr.left["draft.premierleague.com/api/bootstrap-static"]
	if draft <= 14*time.Second || draft > 15*time.Second {
		t.Errorf("Draft time left = %v, want just under 15s (left: %v)", draft, tr.left)
	}
}

// An order that is not a positive integer drops only that order; the
// codes still index classic ids, so previous-season history keeps working.
func TestOddSetPieceOrdersDoNotBreakTheClassicIndex(t *testing.T) {
	fsys := testFS(t, nil)
	body := string(fsys["classic/bootstrap-static.json"].Data)
	for old, odd := range map[string]string{
		`"penalties_order": 1,`:                        `"penalties_order": "1",`,
		`"corners_and_indirect_freekicks_order": 2,`:   `"corners_and_indirect_freekicks_order": 2.5,`,
		`"direct_freekicks_order": 1`:                  `"direct_freekicks_order": {"n": 1}`,
		`"corners_and_indirect_freekicks_order": null`: `"corners_and_indirect_freekicks_order": -3`,
	} {
		if strings.Count(body, old) != 1 {
			t.Fatalf("fixture: %q appears %d times", old, strings.Count(body, old))
		}
		body = strings.Replace(body, old, odd, 1)
	}
	fsys["classic/bootstrap-static.json"] = &fstest.MapFile{Data: []byte(body)}
	c := New(Options{Transport: DirTransport{FS: fsys}, Logger: quiet(), MinInterval: -1})
	got := setPiecesByCode(t, c)
	// Calder (1003): "1", 2.5 and null all mean "not on the list".
	if sp := got["1003"]; sp != (provider.SetPieces{}) {
		t.Errorf("Calder = %+v, want none", sp)
	}
	// Okafor (1004): penalties 2 kept; -3 and an object dropped.
	if sp := got["1004"]; order(sp.Penalties) != 2 || sp.CornersAndIndirectFreekicks != nil || sp.DirectFreekicks != nil {
		t.Errorf("Okafor = %+v, want penalties 2 only", sp)
	}
	if seasons, err := c.SeasonHistory(ctx, "1003"); err != nil || len(seasons) == 0 {
		t.Errorf("history: %d seasons, err %v", len(seasons), err)
	}
}
