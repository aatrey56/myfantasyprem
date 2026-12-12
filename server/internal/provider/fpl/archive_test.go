package fpl

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/aatrey56/myfantasyprem/server/internal/provider"
)

// Options.Archive sees every successful answer, raw and named; a failed
// one (404) is not passed on.
func TestArchiveHook(t *testing.T) {
	var mu sync.Mutex
	var got []string
	c := New(Options{Transport: DirTransport{FS: os.DirFS("testdata/real-gw6")}, Logger: quiet(), MinInterval: -1,
		Archive: func(r Response) {
			mu.Lock()
			defer mu.Unlock()
			if len(r.Body) == 0 || r.FetchedAt.IsZero() {
				t.Errorf("%s: empty body or time", r.Kind)
			}
			got = append(got, fmt.Sprintf("%s/%d/%s", r.Kind, r.Gameweek, r.Ref))
		}})
	if _, err := c.LeagueDetails(ctx, realLeague); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Trades(ctx, realLeague); err != nil {
		t.Fatal(err)
	}
	if _, err := c.LeagueDetails(ctx, "12345"); !errors.Is(err, provider.ErrNotFound) {
		t.Fatalf("unknown league: %v", err)
	}
	if fmt.Sprint(got) != "[league_details/0/90001 league_trades/0/90001 bootstrap/0/]" {
		t.Fatalf("archived %v", got)
	}
}

// classify names every endpoint the client reads.
func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		classic bool
		path    string
		want    string
	}{
		{false, "/bootstrap-static", "bootstrap/0/"},
		{false, "/game", "game/0/"},
		{false, "/pl/event-status", "event_status/0/"},
		{false, "/event/7/live", "live/7/"},
		{false, "/league/90001/details", "league_details/0/90001"},
		{false, "/league/90001/element-status", "league_element_status/0/90001"},
		{false, "/draft/90001/choices", "draft_choices/0/90001"},
		{false, "/draft/league/90001/transactions", "league_transactions/0/90001"},
		{false, "/draft/league/90001/trades", "league_trades/0/90001"},
		{false, "/entry/900001/event/6", "entry_picks/6/900001"},
		{true, "/bootstrap-static/", "classic_bootstrap/0/"},
		{true, "/element-summary/301/", "element_summary/0/301"},
		{false, "/something/new", "other/0//something/new"},
		{true, "/game", "other/0/classic:/game"},
	} {
		kind, gw, ref := classify(tc.classic, tc.path)
		if got := fmt.Sprintf("%s/%d/%s", kind, gw, ref); got != tc.want {
			t.Errorf("classify(%v, %q) = %s, want %s", tc.classic, tc.path, got, tc.want)
		}
	}
}
