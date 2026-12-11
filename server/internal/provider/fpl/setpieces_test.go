package fpl

import (
	"testing"
	"testing/fstest"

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
	c := New(Options{Transport: DirTransport{FS: fsys}, Logger: quiet(), MinInterval: -1, MaxAttempts: 1})
	if sp := setPiecesByCode(t, c)["1003"]; sp != (provider.SetPieces{}) {
		t.Errorf("no classic yet: %+v", sp)
	}
	fsys["classic/bootstrap-static.json"] = good
	if sp := setPiecesByCode(t, c)["1003"]; order(sp.Penalties) != 1 {
		t.Fatalf("classic back: %+v", sp)
	}
	fsys["classic/bootstrap-static.json"] = &fstest.MapFile{Data: []byte(`{"elements": []}`)}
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
	c := New(Options{Transport: DirTransport{FS: fsys}, Logger: quiet(), MinInterval: -1, MaxAttempts: 1})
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
	if !known() {
		t.Error("classic failed after a good read: last good orders not known")
	}
}
