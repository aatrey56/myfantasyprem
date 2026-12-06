package mirror_test

import (
	"testing"

	"github.com/aatrey56/myfantasyprem/server/internal/league"
)

// playHere turns follow mode off (ADR 0018), as a commissioner whose
// league moves onto this site does: the league is then playable here.
func playHere(t *testing.T, e *env, owner, leagueID string) {
	t.Helper()
	off := false
	l, err := league.NewService(e.leagues, e.now).Update(ctx, owner, leagueID, nil, league.SettingsInput{FollowFPL: &off})
	if err != nil || l.FollowsFPL() {
		t.Fatalf("stop following: %+v %v", l, err)
	}
}
