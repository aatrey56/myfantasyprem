package stats

import "testing"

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
