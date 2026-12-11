package stats

import (
	"testing"

	"github.com/aatrey56/myfantasyprem/server/internal/provider"
)

// The set-piece orders (provider/fpl/testdata/classic) are stored and read
// back; a player on no list has none.
func TestSeasonIngestStoresSetPieces(t *testing.T) {
	impls(t, func(t *testing.T, repo Repo) {
		ingestAll(t, repo)
		ids := playerIDs(t, repo)
		players, err := repo.Players(ctx)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]Player{}
		for _, p := range players {
			byID[p.ID] = p
		}
		calder, okafor, marlow := byID[ids["1003"]].SetPieces, byID[ids["1004"]].SetPieces, byID[ids["1002"]].SetPieces
		if calder.Penalties == nil || *calder.Penalties != 1 || calder.CornersAndIndirectFreekicks == nil ||
			*calder.CornersAndIndirectFreekicks != 2 || calder.DirectFreekicks != nil {
			t.Errorf("Calder = %+v", calder)
		}
		if okafor.Penalties == nil || *okafor.Penalties != 2 || okafor.CornersAndIndirectFreekicks != nil ||
			okafor.DirectFreekicks == nil || *okafor.DirectFreekicks != 1 {
			t.Errorf("Okafor = %+v", okafor)
		}
		if marlow.Penalties != nil || marlow.CornersAndIndirectFreekicks != nil || marlow.DirectFreekicks != nil {
			t.Errorf("Marlow = %+v", marlow)
		}
	})
}

// Set pieces read while classic FPL is down (SetPiecesKnown false) keep
// each player's stored orders, and a new player gets none; a known read
// writes them, and a known nil clears one (a player dropped off a list).
func TestSeasonIngestSetPiecesKnown(t *testing.T) {
	impls(t, func(t *testing.T, repo Repo) {
		in, src, st := ingestAll(t, repo)
		fixtures, err := src.Fixtures(ctx)
		if err != nil {
			t.Fatal(err)
		}
		season := func(known bool, edit func(code string, sp *provider.SetPieces)) map[string]provider.SetPieces {
			t.Helper()
			b, err := src.Bootstrap(ctx)
			if err != nil {
				t.Fatal(err)
			}
			newcomer := b.Players[0]
			newcomer.ExternalID = "9999"
			b.Players = append(b.Players, newcomer)
			b.SetPiecesKnown = known
			for i := range b.Players {
				edit(b.Players[i].ExternalID, &b.Players[i].SetPieces)
			}
			if err := in.Season(ctx, b, fixtures, st); err != nil {
				t.Fatal(err)
			}
			ids := playerIDs(t, repo)
			players, err := repo.Players(ctx)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]provider.SetPieces{}
			for code, id := range ids {
				for _, p := range players {
					if p.ID == id {
						out[code] = p.SetPieces
					}
				}
			}
			return out
		}
		three := 3
		got := season(false, func(code string, sp *provider.SetPieces) {
			*sp = provider.SetPieces{}
			if code == "9999" || code == "1002" {
				sp.Penalties = &three
			}
		})
		if sp := got["1003"]; order(sp.Penalties) != 1 || order(sp.CornersAndIndirectFreekicks) != 2 {
			t.Errorf("unknown: Calder's stored orders lost: %+v", sp)
		}
		if sp := got["1002"]; sp != (provider.SetPieces{}) {
			t.Errorf("unknown: Marlow's orders written: %+v", sp)
		}
		if sp := got["9999"]; sp != (provider.SetPieces{}) {
			t.Errorf("unknown: new player got orders: %+v", sp)
		}
		got = season(true, func(code string, sp *provider.SetPieces) {
			switch code {
			case "1003":
				*sp = provider.SetPieces{}
			case "1002":
				sp.Penalties = &three
			}
		})
		if sp := got["1003"]; sp != (provider.SetPieces{}) {
			t.Errorf("known nil: Calder's orders not cleared: %+v", sp)
		}
		if sp := got["1002"]; order(sp.Penalties) != 3 {
			t.Errorf("known: Marlow's order not written: %+v", sp)
		}
		if sp := got["1004"]; order(sp.Penalties) != 2 || order(sp.DirectFreekicks) != 1 {
			t.Errorf("known: Okafor = %+v", sp)
		}
	})
}

func order(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}
