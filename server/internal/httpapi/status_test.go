package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/demo"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/scoring"
	"github.com/aatrey56/myfantasyprem/server/internal/stats"
)

// The Status tab's endpoints against the demo world (server/internal/demo:
// gameweeks 1-6 final, 7 live, 8 with a double and a blank), on memory and
// Postgres. The concrete values were read off the demo data and are
// cross-checked against independent computations where one exists.

// beforeGW8 is Wednesday 14 October 2026: gameweek 7 live, gameweek 8's
// deadline (Saturday 17 October 12:30) and waiver deadline (Friday 16
// October 12:30) still ahead.
var beforeGW8 = time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)

func TestLeagueStatusOnTheDemoWorld(t *testing.T) {
	eachDemo(t, func(t *testing.T, f demoFixture) {
		f.clock.t = beforeGW8
		target := "/v1/leagues/" + f.league + "/status"
		var res LeagueStatusPageResponse
		if rec := f.get(t, f.token, target, &res); rec.Code != 200 {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
		page := res.Data
		if page.Gameweek != 7 || res.Meta.ScoreState == nil || *res.Meta.ScoreState != ScoreStateLive {
			t.Errorf("gameweek %d, score state %v", page.Gameweek, res.Meta.ScoreState)
		}

		// Attention: four of the demo team's starters play for the two
		// clubs whose gameweek 8 match was postponed.
		want := []StatusAttentionItem{{
			Kind: "starters_without_fixture", Severity: "critical", Message: "4 starters have no game in GW 8",
			Count: 4, Gameweek: ptr(8),
		}}
		if !equalJSON(t, page.Attention, want) {
			t.Errorf("attention = %s", mustJSON(t, page.Attention))
		}
		blank := 0
		for _, e := range teamOf(t, f, f.token, f.mine.ID).Roster {
			if e.Slot <= 11 && len(f.srv.mustWorld(t).ClubFixtures(f.srv.mustWorld(t).Players[e.Player.Id].ClubID, 8)) == 0 {
				blank++
			}
		}
		if blank != 4 {
			t.Errorf("%d starters in blank clubs, the strip says 4", blank)
		}

		// Injuries: flagged players whose news is newer than the end of the
		// last finished gameweek (6: its last match, 28 September 20:00,
		// plus two hours; all five demo notes are), those owned here first,
		// each group by season minutes, with the chance from FPL's news.
		if end := lastGameweekEnd(f.srv.mustWorld(t)); !end.Equal(time.Date(2026, 9, 28, 22, 0, 0, 0, time.UTC)) {
			t.Errorf("last gameweek ended %v", end)
		}
		type inj struct {
			Name, Availability string
			Chance             any
			Owner              string
		}
		var injuries []inj
		for _, i := range page.Injuries {
			in := inj{Name: i.Player.DisplayName, Availability: string(i.Player.Availability), Chance: nil}
			if i.ChanceOfPlaying != nil {
				in.Chance = *i.ChanceOfPlaying
			}
			if i.Owner != nil {
				in.Owner = i.Owner.Name
			}
			injuries = append(injuries, in)
		}
		wantInj := []inj{
			{"A. Tanaka", "doubtful", 75, "Park the Bus"},       // owned, 601 minutes
			{"C. Osei", "suspended", 0, "Sunday League Heroes"}, // owned, none
			{"D. Castellan", "doubtful", 50, ""},                // free, 610
			{"B. Fairbairn", "injured", 0, ""},                  // free, none: out first,
			{"E. Thorne", "unavailable", 0, ""},                 // then by name
		}
		if fmt.Sprint(injuries) != fmt.Sprint(wantInj) {
			t.Errorf("injuries = %v\nwant       %v", injuries, wantInj)
		}

		// Top available: ten per position by form, nobody rostered, the
		// next three gameweeks of fixtures.
		if len(page.TopAvailable) != 40 {
			t.Fatalf("top available has %d players", len(page.TopAvailable))
		}
		owned := f.game.OwnerAt(8)
		perPos := map[Position]int{}
		for i, a := range page.TopAvailable {
			perPos[a.Player.Position]++
			if _, ok := owned[a.Player.Id]; ok || a.RosterStatus == RosterStatusRostered {
				t.Errorf("%s is rostered", a.Player.DisplayName)
			}
			if a.Form == nil {
				t.Fatalf("%s has no form in gameweek 7", a.Player.DisplayName)
			}
			if i > 0 && *a.Form > *page.TopAvailable[i-1].Form {
				t.Errorf("not best first at %d: %v after %v", i, *a.Form, *page.TopAvailable[i-1].Form)
			}
			var gws []int
			for _, u := range a.Upcoming {
				gws = append(gws, u.Gameweek)
			}
			if !slices.Equal(gws, []int{8, 9, 10}) {
				t.Errorf("%s upcoming gameweeks %v", a.Player.DisplayName, gws)
			}
		}
		for pos, n := range perPos {
			if n != 10 {
				t.Errorf("%s: %d players", pos, n)
			}
		}
		top := page.TopAvailable[0]
		// Gameweek 7 is live and gameweek 8's waivers have not run, so
		// unowned players are locked until that run (16 Oct 12:30).
		clears := time.Date(2026, 10, 16, 12, 30, 0, 0, time.UTC)
		// Sorensen's club (team 6) played three matches in form's window
		// (gameweek 3's fell before it) and he scored 29: 29 / 3 = 9.7.
		if top.Player.DisplayName != "B. Sorensen" || top.Player.Position != FWD || *top.Form != 9.7 ||
			top.RosterStatus != RosterStatusLocked || top.WaiverClearsAt == nil || !top.WaiverClearsAt.Equal(clears) {
			t.Errorf("top available = %s %s form %v %s %v", top.Player.DisplayName, top.Player.Position, *top.Form, top.RosterStatus, top.WaiverClearsAt)
		}
		// Form is his points over his club's matches in the window, which
		// the player card lists; the card's form is the same.
		w := f.srv.mustWorld(t)
		for _, a := range page.TopAvailable[:12] {
			var card PlayerDetailResponse
			f.get(t, f.token, "/v1/leagues/"+f.league+"/players/"+a.Player.Id, &card)
			want := demoForm(w, card.Data, demoFormFrom, demoFormTo)
			if math.Abs(float64(*a.Form)-want) > 1e-6 || card.Data.Form == nil || *card.Data.Form != *a.Form {
				t.Errorf("%s form %v, card form %v, want %v", a.Player.DisplayName, *a.Form, valueOf(card.Data.Form), want)
			}
		}

		// A trade offer to the demo team and one of its waiver claims join
		// the strip.
		theirs, mine := samePosition(t, f, f.theirs.ID, f.mine.ID, owned)
		body := `{"receivingTeamId":"` + f.mine.ID + `","offeredPlayerIds":["` + theirs + `"],"requestedPlayerIds":["` + mine + `"]}`
		if rec := doAs(f.h, f.other, "POST", "/v1/leagues/"+f.league+"/trades", body, "Idempotency-Key", "status-trade-1"); rec.Code != 201 {
			t.Fatalf("propose = %d %s", rec.Code, rec.Body)
		}
		add, drop := waiverPair(t, f, owned)
		body = `{"addPlayerId":"` + add + `","dropPlayerId":"` + drop + `"}`
		if rec := doAs(f.h, f.token, "POST", "/v1/leagues/"+f.league+"/waivers/claims", body, "Idempotency-Key", "status-claim-1"); rec.Code != 201 {
			t.Fatalf("claim = %d %s", rec.Code, rec.Body)
		}
		f.get(t, f.token, target, &res)
		want = append(want,
			StatusAttentionItem{Kind: "trade_offers", Severity: "warning", Message: "1 trade offer waiting for you", Count: 1},
			StatusAttentionItem{Kind: "pending_waivers", Severity: "info", Message: "1 waiver claim pending", Count: 1, Gameweek: ptr(8)})
		if !equalJSON(t, res.Data.Attention, want) {
			t.Errorf("attention = %s", mustJSON(t, res.Data.Attention))
		}
		// The offering manager sees no offer to accept.
		var theirsPage LeagueStatusPageResponse
		f.get(t, f.other, target, &theirsPage)
		for _, a := range theirsPage.Data.Attention {
			if a.Kind == "trade_offers" || a.Kind == "pending_waivers" {
				t.Errorf("the other manager sees %s", a.Message)
			}
		}

		// After the deadline the strip is about gameweek 9.
		f.clock.t = time.Date(2026, 10, 17, 12, 45, 0, 0, time.UTC)
		f.get(t, f.token, target, &res)
		for _, a := range res.Data.Attention {
			if a.Gameweek != nil && *a.Gameweek != 9 {
				t.Errorf("after the deadline: %s (gameweek %d)", a.Message, *a.Gameweek)
			}
		}
		if g := res.Data.TopAvailable[0].Upcoming[0].Gameweek; g != 9 {
			t.Errorf("after the deadline upcoming starts at %d", g)
		}
	})
}

// A league that follows FPL Draft is played here (ADR 0019): its attention
// items are the same as a league played only here.
func TestLeagueStatusFollowingFPLKeepsAttention(t *testing.T) {
	eachDemo(t, func(t *testing.T, f demoFixture) {
		f.clock.t = beforeGW8
		ctx := context.Background()
		var before LeagueStatusPageResponse
		if rec := f.get(t, f.token, "/v1/leagues/"+f.league+"/status", &before); rec.Code != 200 {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
		err := f.srv.leagues.Repo().Tx(ctx, func(tx league.Tx) error {
			l, err := tx.Load(ctx, f.league)
			if err != nil {
				return err
			}
			l.Source, l.FPLLeagueID, l.Settings.FollowFPL = league.SourceFPL, 90001, true
			return tx.Save(ctx, l)
		})
		if err != nil {
			t.Fatal(err)
		}
		var res LeagueStatusPageResponse
		if rec := f.get(t, f.token, "/v1/leagues/"+f.league+"/status", &res); rec.Code != 200 {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
		if len(before.Data.Attention) == 0 || mustJSON(t, res.Data.Attention) != mustJSON(t, before.Data.Attention) {
			t.Errorf("attention while following = %s, want %s", mustJSON(t, res.Data.Attention), mustJSON(t, before.Data.Attention))
		}
	})
}

// rankChange is each manager's move in the table with gameweek 6, the
// last completed one, worked out here from the matchups (win 3, draw 1,
// then points for).
func TestLeagueStatusRankChange(t *testing.T) {
	eachDemo(t, func(t *testing.T, f demoFixture) {
		g, err := f.srv.leagues.Repo().Game(context.Background(), f.league)
		if err != nil {
			t.Fatal(err)
		}
		ranks := func(last int) map[string]int { return handRanks(g, last) }
		before, after := ranks(5), ranks(6)
		l, err := f.srv.leagues.Get(context.Background(), f.users[0], f.league)
		if err != nil {
			t.Fatal(err)
		}
		moved := 0
		got := map[string]int{}
		for _, uid := range f.users {
			var res LeagueStatusPageResponse
			if rec := f.get(t, f.tokenOf(t, uid), "/v1/leagues/"+f.league+"/status", &res); rec.Code != 200 {
				t.Fatalf("status = %d %s", rec.Code, rec.Body)
			}
			team, _ := l.TeamOf(uid)
			got[team.Name] = res.Data.RankChange
			if want := before[team.ID] - after[team.ID]; res.Data.RankChange != want {
				t.Errorf("%s: rank change %d, want %d (%d -> %d)", team.Name, res.Data.RankChange, want, before[team.ID], after[team.ID])
			}
			if res.Data.RankChange != 0 {
				moved++
			}
		}
		if moved == 0 {
			t.Errorf("nobody moved in gameweek 6: %v", got)
		}
		want := map[string]int{"Bench Warmers": 1, "Clean Sheet Club": -2, "Expected Toulouse": 0, "Gaffer's Army": -2,
			"Late Winners": -1, "Net Busters": 3, "Park the Bus": -1, "Sunday League Heroes": 0, "Top Bins": 2}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("rank changes = %v\nwant %v", got, want)
		}
	})
}

func TestLeagueStatusBeforeTheDraft(t *testing.T) {
	f := newDemoFixture(t)
	var lr LeagueResponse
	rec := doAs(f.h, f.token, "POST", "/v1/leagues", `{"name":"Later","teamCount":4,"teamName":"Mine"}`)
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &lr) != nil {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	rec = doAs(f.h, f.token, "GET", "/v1/leagues/"+lr.Data.League.Id+"/status", "")
	if rec.Code != 409 || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("pre-draft status = %d %s", rec.Code, rec.Body)
	}
	if rec := doAs(f.h, f.other, "GET", "/v1/leagues/"+lr.Data.League.Id+"/status", ""); rec.Code != 403 {
		t.Fatalf("outsider = %d", rec.Code)
	}
}

func TestGameweekAwardsOnTheDemoWorld(t *testing.T) {
	eachDemo(t, func(t *testing.T, f demoFixture) {
		var a GameweekAwardsResponse
		if rec := f.get(t, f.token, "/v1/gameweeks/6/awards", &a); rec.Code != 200 {
			t.Fatalf("awards = %d %s", rec.Code, rec.Body)
		}
		d := a.Data
		if d.Gameweek != 6 || d.State != ScoreStateFinal || a.Meta.ScoreState == nil || *a.Meta.ScoreState != ScoreStateFinal {
			t.Errorf("gameweek %d state %s", d.Gameweek, d.State)
		}
		if d.PlayerOfTheWeek == nil || d.PlayerOfTheWeek.Player.DisplayName != "B. Moreau" ||
			d.PlayerOfTheWeek.Stats != (AwardStats{Points: 20, Bonus: 3, Bps: 58, Goals: 2, Assists: 1, DefensiveContribution: 12, CleanSheets: 0, Minutes: 90}) {
			t.Errorf("player of the week = %s", mustJSON(t, d.PlayerOfTheWeek))
		}
		var team []string
		for _, p := range d.TeamOfTheWeek {
			team = append(team, fmt.Sprintf("%s %s %d", p.Player.Position, p.Player.DisplayName, p.Stats.Points))
		}
		wantTeam := []string{
			"GKP E. Calder 9",
			"DEF C. Castellan 15", "DEF C. Delacroix 10", "DEF E. Vasquez 10",
			"MID B. Moreau 20", "MID D. Moreau 15", "MID B. Ketteridge 12", "MID C. Sutcliffe 12", "MID A. Kovacs 12",
			"FWD D. Lockhart 12", "FWD B. Sorensen 12",
		}
		if !slices.Equal(team, wantTeam) {
			t.Errorf("team of the week =\n%q\nwant\n%q", team, wantTeam)
		}

		// The same rules over the whole pool, rebuilt from the player cards
		// of everyone who played: nobody outranks the Player of the Week.
		w := f.srv.mustWorld(t)
		for id, rows := range w.Rows[6] {
			pts := 0
			for _, r := range rows {
				pts += r.Points
			}
			if pts > d.PlayerOfTheWeek.Stats.Points {
				t.Errorf("%s scored %d, more than the Player of the Week", w.Players[id].DisplayName, pts)
			}
		}

		// The live gameweek, and gameweeks that have not started.
		if rec := f.get(t, f.token, "/v1/gameweeks/7/awards", &a); rec.Code != 200 || a.Data.State != ScoreStateLive ||
			a.Data.PlayerOfTheWeek.Player.DisplayName != "A. Rask" || len(a.Data.TeamOfTheWeek) != 11 {
			t.Errorf("gameweek 7 = %d %s", rec.Code, mustJSON(t, a.Data.PlayerOfTheWeek))
		}
		for _, gw := range []string{"8", "9", "38"} {
			if rec := f.get(t, f.token, "/v1/gameweeks/"+gw+"/awards", nil); rec.Code != 404 {
				t.Errorf("gameweek %s = %d, want 404", gw, rec.Code)
			}
		}
		if rec := doAnon(f.h, "GET", "/v1/gameweeks/6/awards", ""); rec.Code != 401 {
			t.Errorf("anonymous = %d", rec.Code)
		}

		var list PlayerOfTheWeekListResponse
		if rec := f.get(t, f.token, "/v1/awards/players-of-the-week", &list); rec.Code != 200 {
			t.Fatalf("players of the week = %d %s", rec.Code, rec.Body)
		}
		var got []string
		for _, p := range list.Data {
			got = append(got, fmt.Sprintf("%d %s %s %d", p.Gameweek, p.State, p.Award.Player.DisplayName, p.Award.Stats.Points))
		}
		wantList := []string{
			"1 final A. Ferreira 20", "2 final C. Verhoeven 15", "3 final A. Ibarra 13", "4 final D. Verhoeven 16",
			"5 final C. Mazur 15", "6 final B. Moreau 20", "7 live A. Rask 17",
		}
		if !slices.Equal(got, wantList) {
			t.Errorf("players of the week =\n%q\nwant\n%q", got, wantList)
		}
	})
}

// The player card's per-game stats are the demo feed's own numbers: every
// field, for players who played gameweek 6, compared with the raw
// event/6/live.json; bonus and DC points with the points breakdown.
func TestPlayerGameStatsOnTheDemoWorld(t *testing.T) {
	eachDemo(t, func(t *testing.T, f demoFixture) {
		ctx := context.Background()
		var boot struct {
			Elements []struct {
				ID   int `json:"id"`
				Code int `json:"code"`
			} `json:"elements"`
		}
		var live struct {
			Elements map[string]struct {
				Stats map[string]any `json:"stats"`
			} `json:"elements"`
		}
		readJSON(t, "bootstrap-static.json", &boot)
		readJSON(t, "event/6/live.json", &live)
		ids, err := f.srv.stats.ExternalIDs(ctx, demo.ProviderName, "player")
		if err != nil {
			t.Fatal(err)
		}
		checked := 0
		for _, e := range boot.Elements {
			raw := live.Elements[strconv.Itoa(e.ID)].Stats
			if raw["minutes"].(float64) == 0 || e.ID%7 != 0 { // a sample, to keep the test quick
				continue
			}
			pid := ids[strconv.Itoa(e.Code)]
			var card PlayerDetailResponse
			if rec := f.get(t, f.token, "/v1/leagues/"+f.league+"/players/"+pid, &card); rec.Code != 200 {
				t.Fatalf("player = %d %s", rec.Code, rec.Body)
			}
			var gw PlayerGameweek
			for _, g := range card.Data.Gameweeks {
				if g.Gameweek == 6 {
					gw = g
				}
			}
			s := gw.Stats
			num := func(k string) float64 { v, _ := raw[k].(float64); return v }
			dec := func(k string) float64 { v, _ := strconv.ParseFloat(raw[k].(string), 64); return v }
			ints := map[string]*int{
				"goals_scored": s.GoalsScored, "assists": s.Assists, "clean_sheets": s.CleanSheets,
				"goals_conceded": s.GoalsConceded, "own_goals": s.OwnGoals, "penalties_saved": s.PenaltiesSaved,
				"penalties_missed": s.PenaltiesMissed, "yellow_cards": s.YellowCards, "red_cards": s.RedCards,
				"saves": s.Saves, "bps": s.Bps, "recoveries": s.Recoveries, "tackles": s.Tackles,
				"defensive_contribution": s.DefensiveContribution,
			}
			for k, v := range ints {
				if v == nil || float64(*v) != num(k) {
					t.Errorf("element %d %s = %v, feed %v", e.ID, k, valueOf(v), num(k))
				}
			}
			if s.Cbit == nil || float64(*s.Cbit) != num("clearances_blocks_interceptions")+num("tackles") {
				t.Errorf("element %d cbit = %v", e.ID, valueOf(s.Cbit))
			}
			floats := map[string]*float32{
				"influence": s.Influence, "creativity": s.Creativity, "threat": s.Threat, "ict_index": s.IctIndex,
				"expected_goals": s.ExpectedGoals, "expected_assists": s.ExpectedAssists,
				"expected_goal_involvements": s.ExpectedGoalInvolvements, "expected_goals_conceded": s.ExpectedGoalsConceded,
			}
			for k, v := range floats {
				if v == nil || *v != float32(dec(k)) {
					t.Errorf("element %d %s = %v, feed %s", e.ID, k, valueOf(v), raw[k])
				}
			}
			bonus, dc := 0, 0
			for _, fx := range gw.Fixtures {
				for _, l := range fx.Breakdown {
					switch l.Stat {
					case "bonus":
						bonus += l.Value
					case "defensive_contribution":
						dc += l.Points
					}
				}
			}
			if s.Bonus == nil || *s.Bonus != bonus || float64(bonus) != num("bonus") || s.DefensiveContributionPoints == nil ||
				*s.DefensiveContributionPoints != dc {
				t.Errorf("element %d bonus %v DC points %v, breakdown %d and %d", e.ID, valueOf(s.Bonus), valueOf(s.DefensiveContributionPoints), bonus, dc)
			}
			if card.Data.PositionRank == nil || *card.Data.PositionRank < 1 {
				t.Errorf("element %d position rank %v", e.ID, card.Data.PositionRank)
			}
			checked++
		}
		if checked < 20 {
			t.Fatalf("checked only %d players", checked)
		}

		// B. Moreau, gameweek 6's Player of the Week: the best midfielder
		// of the season so far is ranked against midfielders only.
		w := f.srv.mustWorld(t)
		totals := seasonTotals(w)
		for id, p := range w.Players {
			if p.DisplayName != "B. Moreau" {
				continue
			}
			var card PlayerDetailResponse
			f.get(t, f.token, "/v1/leagues/"+f.league+"/players/"+id, &card)
			want := 1
			for o, q := range w.Players {
				if q.Position == p.Position && totals[o].points > totals[id].points {
					want++
				}
			}
			if card.Data.PositionRank == nil || *card.Data.PositionRank != want {
				t.Errorf("B. Moreau position rank %v, want %d", card.Data.PositionRank, want)
			}
		}
	})
}

// The players list sorted by form: best first, each form his points over
// his club's matches in form's window, from the player card.
func TestPlayersByFormOnTheDemoWorld(t *testing.T) {
	eachDemo(t, func(t *testing.T, f demoFixture) {
		f.clock.t = beforeGW8
		var res PlayerListResponse
		if rec := f.get(t, f.token, "/v1/leagues/"+f.league+"/players?sort=form&limit=100", &res); rec.Code != 200 {
			t.Fatalf("players = %d %s", rec.Code, rec.Body)
		}
		if len(res.Data) != 100 {
			t.Fatalf("%d players", len(res.Data))
		}
		for i, p := range res.Data {
			if p.Form == nil {
				t.Fatalf("%s has no form", p.Player.DisplayName)
			}
			if i > 0 && *p.Form > *res.Data[i-1].Form {
				t.Errorf("not best first at %d: %v after %v", i, *p.Form, *res.Data[i-1].Form)
			}
		}
		// Worked out by hand from internal/demo/data: Moreau's club played
		// three matches in the window, he scored 26.
		if res.Data[1].Player.DisplayName != "B. Moreau" || *res.Data[1].Form != 8.7 {
			t.Errorf("second = %s %v, want B. Moreau 8.7 (26 / 3)", res.Data[1].Player.DisplayName, *res.Data[1].Form)
		}
		w := f.srv.mustWorld(t)
		for _, p := range res.Data[:8] {
			var card PlayerDetailResponse
			f.get(t, f.token, "/v1/leagues/"+f.league+"/players/"+p.Player.Id, &card)
			if want := demoForm(w, card.Data, demoFormFrom, demoFormTo); math.Abs(float64(*p.Form)-want) > 1e-6 {
				t.Errorf("%s form %v, want %v", p.Player.DisplayName, *p.Form, want)
			}
		}
	})
}

// Form's window on the demo world with gameweek 7 live: the 30 days up to
// gameweek 6's last kickoff (internal/demo/data: Monday 28 September
// 20:00), so gameweek 3's matches up to Saturday 29 August 20:00 fall
// out. demoPrevFrom opens the 30 days before, formChange's base.
var (
	demoFormTo   = time.Date(2026, 9, 28, 20, 0, 0, 0, time.UTC)
	demoFormFrom = demoFormTo.Add(-30 * 24 * time.Hour)
	demoPrevFrom = demoFormFrom.Add(-30 * 24 * time.Hour)
)

// demoForm is FPL's form rule worked from a player card: his points in the
// matches that kicked off after from and by to, over his club's finished
// matches in that span (one he missed still counts), one decimal.
func demoForm(w *league.World, card PlayerDetail, from, to time.Time) float64 {
	in := func(k time.Time) bool { return k.After(from) && !k.After(to) }
	points, matches := 0, 0
	for _, g := range card.Gameweeks {
		for _, fx := range g.Fixtures {
			if in(fx.KickoffAt) {
				points += fx.Points
			}
		}
	}
	club := w.Players[card.Player.Id].ClubID
	for _, fx := range w.Fixtures {
		if fx.Over() && fx.KickoffAt != nil && in(*fx.KickoffAt) && (fx.HomeClubID == club || fx.AwayClubID == club) {
			matches++
		}
	}
	if matches == 0 {
		return math.NaN()
	}
	return math.Floor(float64(points)/float64(matches)*10+0.5) / 10
}

// seasonTotals shows FPL's form for the season's form gameweek (the live
// one, or the next once it finished): FPL's own value when the source has
// one and a match has finished, else points per match of the player's
// club over the 30 days up to the last finished match before it. Form
// change and projections (computedForms) always use the computed value.
func TestSeasonTotalsForm(t *testing.T) {
	day := func(m time.Month, d int) *time.Time { k := time.Date(2026, m, d, 15, 0, 0, 0, time.UTC); return &k }
	// Club c plays every Saturday from 15 August (gameweeks 1-7) and again
	// on Wednesday 23 September (gameweek 6's double). Club d plays once,
	// in gameweek 6.
	fixtures := []stats.Fixture{
		{ID: "f1", Gameweek: 1, HomeClubID: "c", AwayClubID: "x", KickoffAt: day(8, 15)},
		{ID: "f2", Gameweek: 2, HomeClubID: "c", AwayClubID: "x", KickoffAt: day(8, 22)},
		{ID: "f3", Gameweek: 3, HomeClubID: "c", AwayClubID: "x", KickoffAt: day(8, 29)},
		{ID: "f4", Gameweek: 4, HomeClubID: "c", AwayClubID: "x", KickoffAt: day(9, 5)},
		{ID: "f5", Gameweek: 5, HomeClubID: "c", AwayClubID: "x", KickoffAt: day(9, 12)},
		{ID: "f6", Gameweek: 6, HomeClubID: "c", AwayClubID: "x", KickoffAt: day(9, 19)},
		{ID: "f6b", Gameweek: 6, HomeClubID: "x", AwayClubID: "c", KickoffAt: day(9, 23)},
		{ID: "f6d", Gameweek: 6, HomeClubID: "d", AwayClubID: "x", KickoffAt: day(9, 19)},
		{ID: "f7", Gameweek: 7, HomeClubID: "c", AwayClubID: "x", KickoffAt: day(9, 26)},
	}
	row := func(fx string, gw, pts, mins int) stats.PlayerFixture {
		return stats.PlayerFixture{FixtureID: fx, Gameweek: gw, Points: pts, Stats: scoring.FixtureStats{Minutes: mins}}
	}
	// p (club c): 3, 8, 4, 0 without minutes, 9, the double 2 + 5, and 20
	// in gameweek 7, which a live gameweek 7 does not count. q moved from
	// c to d: 6 for c in gameweek 5, no row for d's match.
	rows := map[int]map[string][]stats.PlayerFixture{
		1: {"p": {row("f1", 1, 3, 90)}}, 2: {"p": {row("f2", 2, 8, 90)}}, 3: {"p": {row("f3", 3, 4, 90)}},
		4: {"p": {row("f4", 4, 0, 0)}}, 5: {"p": {row("f5", 5, 9, 90)}, "q": {row("f5", 5, 6, 90)}},
		6: {"p": {row("f6", 6, 2, 90), row("f6b", 6, 5, 90)}}, 7: {"p": {row("f7", 7, 20, 90)}},
	}
	six := 6.0
	for _, tc := range []struct {
		name     string
		player   string
		fplForm  *float64
		current  int
		finished bool
		// over are fixtures of the live gameweek already finished.
		over []string
		want *float32
		// wantComputed is computedForms' form for the form gameweek
		// (Expected points; nil: none), only given with an FPL form,
		// else it is want. wantChange is formChange, checked when set.
		wantComputed *float64
		wantChange   *float32
	}{
		// Gameweek 6's double on 23 September ends the window, which opens
		// after 24 August: gameweeks 3-6, five matches.
		// The 30 days before it (after 25 July, up to 24 August): gameweeks
		// 1-2, (3 + 8) / 2 = 5.5, so the change is 4 - 5.5 = -1.5.
		{"gameweek 7 live: (4 + 0 + 9 + 2 + 5) / 5", "p", nil, 7, false, nil, ptr(float32(4)), ptr(4.0), ptr(float32(-1.5))},
		{"gameweek 6 finished: the same, for gameweek 7", "p", nil, 6, true, nil, ptr(float32(4)), nil, nil},
		{"gameweek 6 live: up to 12 September, (3 + 8 + 4 + 0 + 9) / 5", "p", nil, 6, false, nil, ptr(float32(4.8)), nil, nil},
		{"gameweek 3: (3 + 8) / 2", "p", nil, 3, false, nil, ptr(float32(5.5)), nil, nil},
		{"gameweek 2: gameweek 1's points", "p", nil, 2, false, nil, ptr(float32(3)), nil, nil},
		{"gameweek 1 finished: still gameweek 1's points, for gameweek 2", "p", nil, 1, true, nil, ptr(float32(3)), nil, nil},
		{"gameweek 1 live: no form", "p", nil, 1, false, nil, nil, nil, nil},
		{"FPL's own form stands", "p", &six, 7, false, nil, ptr(float32(6)), ptr(4.0), nil},
		{"but not before any match has finished", "p", &six, 1, false, nil, nil, nil, nil},
		// Gameweek 7 live, its match (20 points) finished: FPL's form
		// already counts it, but Expected and formChange stay on the
		// computed windows (4, and 4 - 5.5), never FPL's 6 - 5.5.
		{"gameweek 7 live with a match over: FPL's form shows, the rest is computed", "p", &six, 7, false, []string{"f7"}, ptr(float32(6)), ptr(4.0), ptr(float32(-1.5))},
		// Gameweek 1 live with its match over: the form gameweek is still 1,
		// so nothing is computed yet, but FPL's form is shown.
		{"gameweek 1 live with a match over: FPL's form", "p", &six, 1, false, []string{"f1"}, ptr(float32(6)), nil, nil},
		{"gameweek 1 live with a match over, no FPL form: none yet", "p", nil, 1, false, []string{"f1"}, nil, nil, nil},
		{"a transfer: his old club's match he played and his new club's, (6 + 0) / 2", "q", nil, 7, false, nil, ptr(float32(3)), nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := slices.Clone(fixtures)
			for i := range fx {
				if fx[i].Gameweek < tc.current || fx[i].Gameweek == tc.current && tc.finished || slices.Contains(tc.over, fx[i].ID) {
					fx[i].Status = stats.FixtureFinished
				}
			}
			w := &league.World{
				Status:    stats.Status{Current: tc.current},
				Players:   map[string]stats.Player{"p": {ID: "p", ClubID: "c", FPLForm: tc.fplForm}, "q": {ID: "q", ClubID: "d"}},
				Gameweeks: map[int]stats.Gameweek{tc.current: {Number: tc.current, Finished: tc.finished}},
				Fixtures:  fx,
				Rows:      rows,
			}
			totals := seasonTotals(w)[tc.player]
			got := totals.contractForm()
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Errorf("form = %v, want %v", deref32(got), deref32(tc.want))
			}
			c := computedForms(w, formGameweek(w))[tc.player]
			if tc.fplForm == nil && tc.want != nil {
				tc.wantComputed = ptr(float64(*tc.want))
			}
			if tc.wantComputed == nil && c.hasForm {
				t.Errorf("computed form = %v, want none", c.form)
			}
			if tc.wantComputed != nil && (!c.hasForm || float32(c.form) != float32(*tc.wantComputed)) {
				t.Errorf("computed form = %v (%v), want %v", c.form, c.hasForm, *tc.wantComputed)
			}
			if tc.wantChange != nil {
				if ch := totals.contractFormChange(); ch == nil || *ch != *tc.wantChange {
					t.Errorf("formChange = %v, want %v", deref32(ch), *tc.wantChange)
				}
			}
		})
	}
}

func deref32(f *float32) any {
	if f == nil {
		return nil
	}
	return *f
}

// ------------------------------------------------------------ helpers

func (s *Server) mustWorld(t *testing.T) *league.World {
	t.Helper()
	w, err := s.world(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func teamOf(t *testing.T, f demoFixture, token, teamID string) TeamDetail {
	t.Helper()
	var res TeamDetailResponse
	if rec := f.get(t, token, "/v1/leagues/"+f.league+"/teams/"+teamID, &res); rec.Code != 200 {
		t.Fatalf("team = %d %s", rec.Code, rec.Body)
	}
	return res.Data
}

// samePosition finds a player of each team at the same position.
func samePosition(t *testing.T, f demoFixture, from, to string, owned map[string]string) (string, string) {
	t.Helper()
	w := f.srv.mustWorld(t)
	var a, b []string
	for id, team := range owned {
		switch team {
		case from:
			a = append(a, id)
		case to:
			b = append(b, id)
		}
	}
	slices.Sort(a)
	slices.Sort(b)
	for _, x := range a {
		for _, y := range b {
			if w.Players[x].Position == w.Players[y].Position && w.Players[x].Position == scoring.MID {
				return x, y
			}
		}
	}
	t.Fatal("no pair")
	return "", ""
}

// waiverPair is an unowned defender to add and one of the demo team's to
// drop.
func waiverPair(t *testing.T, f demoFixture, owned map[string]string) (add, drop string) {
	t.Helper()
	w := f.srv.mustWorld(t)
	var ids []string
	for id := range w.Players {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		p := w.Players[id]
		if p.Position != scoring.DEF || p.Availability != "available" {
			continue
		}
		if _, ok := owned[id]; !ok && add == "" {
			add = id
		}
		if owned[id] == f.mine.ID && drop == "" {
			drop = id
		}
	}
	return add, drop
}

func readJSON(t *testing.T, name string, out any) {
	t.Helper()
	b, err := fs.ReadFile(demo.FS(), name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatal(err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func equalJSON(t *testing.T, a, b any) bool { return mustJSON(t, a) == mustJSON(t, b) }

func valueOf[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// handRanks is the table after gameweek last, worked out from the counted
// matchups (win 3, draw 1, then points for).
func handRanks(g *league.Game, last int) map[string]int {
	type row struct {
		id     string
		lp, pf int
	}
	rows := map[string]*row{}
	for _, m := range g.Matchups {
		if m.Gameweek > last || m.State == scoring.StateUpcoming || m.State == scoring.StateLive {
			continue
		}
		for _, side := range []struct {
			id      string
			for_, v int
		}{{m.HomeTeamID, m.HomePoints, m.AwayPoints}, {m.AwayTeamID, m.AwayPoints, m.HomePoints}} {
			if side.id == "" {
				continue
			}
			r := rows[side.id]
			if r == nil {
				r = &row{id: side.id}
				rows[side.id] = r
			}
			r.pf += side.for_
			switch scoring.H2H(side.for_, side.v) {
			case scoring.Win:
				r.lp += 3
			case scoring.Draw:
				r.lp++
			}
		}
	}
	var list []*row
	for _, r := range rows {
		list = append(list, r)
	}
	slices.SortFunc(list, func(a, b *row) int {
		return cmp.Or(cmp.Compare(b.lp, a.lp), cmp.Compare(b.pf, a.pf), cmp.Compare(a.id, b.id))
	})
	out := map[string]int{}
	for i, r := range list {
		out[r.id] = i + 1
	}
	return out
}

// A gameweek FPL finished whose matchups were never scored (still live)
// is not in the table, so it is neither in a team's results nor the
// gameweek the rank change is measured over: here gameweek 6 is left
// live, so the results are 1-5 and the rank change is the move with 5.
func TestUnscoredGameweekLeavesTeamResultsAndRankChange(t *testing.T) {
	eachDemo(t, func(t *testing.T, f demoFixture) {
		ctx := context.Background()
		repo := f.srv.leagues.Repo()
		g, err := repo.Game(ctx, f.league)
		if err != nil {
			t.Fatal(err)
		}
		var scores []league.TeamScore
		var ms []league.Matchup
		for _, s := range g.Scores {
			if s.Gameweek == 6 {
				s.State = scoring.StateLive
				scores = append(scores, s)
			}
		}
		for _, m := range g.MatchupsIn(6) {
			m.State = scoring.StateLive
			ms = append(ms, m)
		}
		if _, err := repo.SaveScores(ctx, f.league, 6, scores, ms); err != nil {
			t.Fatal(err)
		}
		if g, err = repo.Game(ctx, f.league); err != nil {
			t.Fatal(err)
		}
		before, after := handRanks(g, 4), handRanks(g, 5)
		l, err := f.srv.leagues.Get(ctx, f.users[0], f.league)
		if err != nil {
			t.Fatal(err)
		}
		for _, uid := range f.users {
			team, _ := l.TeamOf(uid)
			var res LeagueStatusPageResponse
			if rec := f.get(t, f.tokenOf(t, uid), "/v1/leagues/"+f.league+"/status", &res); rec.Code != 200 {
				t.Fatalf("status = %d %s", rec.Code, rec.Body)
			}
			if want := before[team.ID] - after[team.ID]; res.Data.RankChange != want {
				t.Errorf("%s: rank change %d, want %d (the move with gameweek 5)", team.Name, res.Data.RankChange, want)
			}
			var detail TeamDetailResponse
			if rec := f.get(t, f.tokenOf(t, uid), "/v1/leagues/"+f.league+"/teams/"+team.ID, &detail); rec.Code != 200 {
				t.Fatalf("team = %d %s", rec.Code, rec.Body)
			}
			if len(detail.Data.Results) != 5 || detail.Data.Record.Played != 5 {
				t.Errorf("%s: %d results, played %d; want 5 and 5 (gameweek 6 unscored)",
					team.Name, len(detail.Data.Results), detail.Data.Record.Played)
			}
			for _, r := range detail.Data.Results {
				if r.Gameweek == 6 {
					t.Errorf("%s: unscored gameweek 6 in the results", team.Name)
				}
			}
		}
	})
}
