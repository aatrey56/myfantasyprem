package notifications

import (
	"slices"
	"testing"

	"github.com/aatrey56/myfantasyprem/server/internal/league"
)

// A trade made here that an FPL Draft sync undid (docs/adr/0019): its two
// managers hear it once, with its own key, on top of the processed ones
// they already had (same keys, so not sent again).
func TestTradeUndoneBySyncNotifiesBothManagers(t *testing.T) {
	l := fourTeams()
	tr := league.Trade{ID: "trd_1", OfferingTeamID: "tmA", ReceivingTeamID: "tmB", Offered: []string{"1"}, Requested: []string{"2"},
		Status: league.TradeProcessed, FollowState: league.TradeExecutedInApp}
	before := TradeEvents(l, tr, name)
	tr.FollowState = league.TradeUndoneBySync
	after := TradeEvents(l, tr, name)
	if len(after) != len(before)+2 {
		t.Fatalf("undone adds %v", who(after[len(before):]))
	}
	for i, n := range before {
		if after[i].Key != n.Key {
			t.Errorf("key %d changed: %s, was %s", i, after[i].Key, n.Key)
		}
	}
	extra := after[len(before):]
	if got := who(extra); !slices.Equal(got, []string{"uA:trade_failed", "uB:trade_failed"}) {
		t.Errorf("undone = %v", got)
	}
	for _, n := range extra {
		if n.Key != "trade:trd_1:undone_by_sync" || n.Title != "Trade undone by the FPL Draft sync" ||
			n.Body != "Your trade (P1 for P2) was undone by the FPL Draft sync: it wasn't made in FPL Draft." {
			t.Errorf("notification = %+v", n)
		}
	}
}
