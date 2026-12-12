package notifications

import (
	"testing"

	"github.com/aatrey56/myfantasyprem/server/internal/league"
)

// The moves one sync undid reach their manager as one notice, keyed by the
// first entry so a resend is the same notice; an open seat hears nothing.
func TestMovesUndoneEvent(t *testing.T) {
	l := fourTeams()
	moves := []league.Txn{
		{ID: "txn2", Kind: league.TxnFreeAgent, TeamID: "tmA", PlayerIn: "3", PlayerOut: "4"},
		{ID: "txn1", Kind: league.TxnWaiver, TeamID: "tmA", PlayerIn: "1", PlayerOut: "2"},
	}
	ns := MovesUndoneEvent(l, "tmA", moves, name)
	if len(ns) != 1 {
		t.Fatalf("notices = %+v", ns)
	}
	n := ns[0]
	want := "The FPL Draft sync undid 2 of your moves: claimed P1, dropping P2; signed P3, dropping P4. They weren't made in FPL Draft."
	if n.UserID != "uA" || n.Type != FollowSyncUndone || n.Key != "moves_undone:txn1" || n.Body != want ||
		n.Title != "Moves undone by the FPL Draft sync" {
		t.Errorf("notice = %+v", n)
	}
	one := MovesUndoneEvent(l, "tmA", moves[:1], name)
	if len(one) != 1 || one[0].Body != "The FPL Draft sync undid your move: signed P3, dropping P4. It wasn't made in FPL Draft." {
		t.Errorf("one move = %+v", one)
	}
	if got := MovesUndoneEvent(l, "tmD", moves, name); got != nil {
		t.Errorf("open seat = %+v", got)
	}
	lu := LineupReplacedEvent(l, "tmB", 9)
	if len(lu) != 1 || lu[0].UserID != "uB" || lu[0].Key != "lineup_replaced:"+league1+":tmB:9" ||
		lu[0].Body != "Your GW 9 lineup was replaced by your FPL Draft lineup." {
		t.Errorf("lineup = %+v", lu)
	}
}
