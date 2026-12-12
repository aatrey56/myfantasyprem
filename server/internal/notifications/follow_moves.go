package notifications

import (
	"fmt"
	"slices"
	"strings"

	"github.com/aatrey56/myfantasyprem/server/internal/league"
)

// MovesUndoneEvent is the one notice to a team's manager listing the
// waiver and free-agent moves made here that one sync undid in a league
// that follows FPL Draft (docs/adr/0019): moves are the feed entries the
// sync added (Txn.FollowState TradeUndoneBySync), all of that team. Its key
// is the entries' first id, so the notice goes once however often a sync
// sends it again. Nothing for an open seat or no moves.
func MovesUndoneEvent(l *league.League, teamID string, moves []league.Txn, name Names) []Notification {
	user := ownerOf(l, teamID)
	if user == "" || len(moves) == 0 {
		return nil
	}
	moves = slices.Clone(moves)
	slices.SortFunc(moves, func(a, b league.Txn) int { return strings.Compare(a.ID, b.ID) })
	lines := make([]string, 0, len(moves))
	for _, x := range moves {
		lines = append(lines, MoveText(x, name))
	}
	title, body := "Move undone by the FPL Draft sync",
		"The FPL Draft sync undid your move: "+lines[0]+". It wasn't made in FPL Draft."
	if len(moves) > 1 {
		title = "Moves undone by the FPL Draft sync"
		body = fmt.Sprintf("The FPL Draft sync undid %d of your moves: %s. They weren't made in FPL Draft.",
			len(moves), strings.Join(lines, "; "))
	}
	return []Notification{{UserID: user, LeagueID: l.ID, Type: FollowSyncUndone, Title: title, Body: body,
		URL: "/leagues/" + l.ID + "/players/waivers", Key: "moves_undone:" + moves[0].ID}}
}

// MoveText describes a waiver or free-agent move ("claimed X, dropping Y").
func MoveText(x league.Txn, name Names) string {
	verb := "signed"
	if x.Kind == league.TxnWaiver {
		verb = "claimed"
	}
	if x.PlayerOut == "" {
		return verb + " " + name(x.PlayerIn)
	}
	return fmt.Sprintf("%s %s, dropping %s", verb, name(x.PlayerIn), name(x.PlayerOut))
}

// LineupReplacedEvent tells a team's manager, once per gameweek, that the
// FPL Draft sync replaced the lineup they saved here with their FPL Draft
// lineup (docs/adr/0019).
func LineupReplacedEvent(l *league.League, teamID string, gw int) []Notification {
	user := ownerOf(l, teamID)
	if user == "" {
		return nil
	}
	return []Notification{{UserID: user, LeagueID: l.ID, Type: FollowSyncUndone,
		Title: "Lineup replaced by FPL Draft",
		Body:  fmt.Sprintf("Your GW %d lineup was replaced by your FPL Draft lineup.", gw),
		URL:   "/leagues/" + l.ID + "/team",
		Key:   fmt.Sprintf("lineup_replaced:%s:%s:%d", l.ID, teamID, gw)}}
}
