package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/leaguetest"
	"github.com/aatrey56/myfantasyprem/server/internal/tradeblock"
	"github.com/aatrey56/myfantasyprem/server/internal/trades"
)

func slugOf(err error) string {
	var le *league.Error
	if errors.As(err, &le) {
		return le.Slug
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// staleRepo reads each league as it was before it followed FPL Draft
// (outside the transaction): a read that raced the switch.
type staleRepo struct{ league.Repo }

func (r staleRepo) State(ctx context.Context, leagueID string) (*league.State, error) {
	st, err := r.Repo.State(ctx, leagueID)
	if st != nil {
		l := *st.League
		l.Settings.FollowFPL = false
		st.League = &l
	}
	return st, err
}

// An imported league that follows FPL Draft (docs/adr/0018) refuses every
// move FPL Draft owns with league-follows-fpl, including on claims and
// trades made here before it followed, and the tick leaves them for the
// next re-sync: no waiver run, no trade window closed. Viewing and the
// trade block still work, and turning follow mode off plays it here again.
func TestFollowingLeagueRefusesMovesAndTheTickLeavesIt(t *testing.T) {
	leaguetest.Each(t, func(t *testing.T, e *leaguetest.Env) {
		r := runner(e, &leaguetest.Notes{})
		w := e.World(t)
		l, users := e.InSeason(t, 4, league.SettingsInput{})
		err := e.Repo.Tx(e.Ctx, func(tx league.Tx) error {
			lg, err := tx.Load(e.Ctx, l.ID)
			if err != nil {
				return err
			}
			lg.Source, lg.FPLLeagueID = league.SourceFPL, 90001
			return tx.Save(e.Ctx, lg)
		})
		if err != nil {
			t.Fatal(err)
		}
		st := e.State(t, l.ID)
		ta, tb, tc, td := l.Teams[0].ID, l.Teams[1].ID, l.Teams[2].ID, l.Teams[3].ID
		mine, theirs := st.Game.RosterAt(ta, 8), st.Game.RosterAt(tb, 8)
		owned := st.Game.OwnerAt(8)
		var free string
		for id, p := range w.Players {
			if _, ok := owned[id]; !ok && p.Position == w.Players[mine[1]].Position {
				free = id
				break
			}
		}

		// Moves made here while it did not follow FPL Draft yet.
		_, claim, err := r.Waivers().CreateClaim(e.Ctx, users[0], l.ID, free, mine[1])
		if err != nil {
			t.Fatal(err)
		}
		_, offer, err := r.Trades().Propose(e.Ctx, users[0], l.ID, tb, mine[:1], theirs[:1], "")
		if err != nil {
			t.Fatal(err)
		}
		give := st.Game.RosterAt(tc, 8)[0]
		var get string
		for _, p := range st.Game.RosterAt(td, 8) {
			if w.Players[p].Position == w.Players[give].Position {
				get = p
				break
			}
		}
		_, voted, err := r.Trades().Propose(e.Ctx, users[2], l.ID, td, []string{give}, []string{get}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, voted, err = r.Trades().Accept(e.Ctx, users[3], l.ID, voted.ID); err != nil || voted.Status != league.TradeInReview {
			t.Fatalf("accept = %+v %v", voted, err)
		}

		on := true
		if _, err := e.Leagues.Update(e.Ctx, users[0], l.ID, nil, league.SettingsInput{FollowFPL: &on}); err != nil {
			t.Fatal(err)
		}
		if got, _ := e.Repo.Get(e.Ctx, l.ID); got == nil || !got.FollowsFPL() {
			t.Fatalf("follows = %+v", got)
		}

		lu := league.EffectiveLineup(st.Game, w, ta, 8)
		name, review, order := "Renamed", league.ReviewCommissioner, league.WaiverRolling
		moves := map[string]error{
			"lineup": r.Lineups().Set(e.Ctx, users[0], l.ID, ta, 8, lu.Slots[:11], lu.Slots[11:]),
		}
		_, _, moves["claim"] = r.Waivers().CreateClaim(e.Ctx, users[0], l.ID, free, mine[2])
		_, _, moves["update claim"] = r.Waivers().UpdateClaim(e.Ctx, users[0], l.ID, claim.ID, mine[1])
		moves["cancel claim"] = r.Waivers().CancelClaim(e.Ctx, users[0], l.ID, claim.ID)
		_, _, moves["reorder claims"] = r.Waivers().Reorder(e.Ctx, users[0], l.ID, []string{claim.ID})
		_, _, moves["free agent"] = r.Waivers().AddFreeAgent(e.Ctx, users[0], l.ID, free, mine[1])
		_, _, moves["propose"] = r.Trades().Propose(e.Ctx, users[1], l.ID, ta, theirs[1:2], mine[1:2], "")
		_, _, moves["accept"] = r.Trades().Accept(e.Ctx, users[1], l.ID, offer.ID)
		_, _, moves["decline"] = r.Trades().Decline(e.Ctx, users[1], l.ID, offer.ID)
		_, _, moves["withdraw"] = r.Trades().Withdraw(e.Ctx, users[0], l.ID, offer.ID)
		_, _, moves["vote"] = r.Trades().Vote(e.Ctx, users[0], l.ID, voted.ID, trades.VoteVeto)
		_, _, moves["commissioner review"] = r.Trades().Review(e.Ctx, users[0], l.ID, voted.ID, trades.DecisionVeto, "")
		_, moves["team name"] = e.Leagues.RenameTeam(e.Ctx, users[1], l.ID, tb, "New Name")
		_, moves["league name"] = e.Leagues.Update(e.Ctx, users[0], l.ID, &name, league.SettingsInput{})
		_, moves["trade review"] = e.Leagues.Update(e.Ctx, users[0], l.ID, nil, league.SettingsInput{TradeReview: &review})
		_, moves["waiver order"] = e.Leagues.Update(e.Ctx, users[0], l.ID, nil, league.SettingsInput{WaiverOrder: &order})
		for what, err := range moves {
			if slugOf(err) != "league-follows-fpl" {
				t.Errorf("%s while following: %v", what, err)
			}
		}
		// The same values are no change; the trade block is not FPL's.
		cur := league.ReviewLeagueVote
		if _, err := e.Leagues.Update(e.Ctx, users[0], l.ID, &l.Name, league.SettingsInput{TradeReview: &cur}); err != nil {
			t.Errorf("unchanged settings while following: %v", err)
		}
		if _, _, err := tradeblock.New(e.Repo, e.Clock.Now, nil).Set(e.Ctx, users[0], l.ID, mine[3], "Open to offers", nil); err != nil {
			t.Errorf("trade block while following: %v", err)
		}
		lg, _ := e.Repo.Get(e.Ctx, l.ID)
		if acts := trades.Actions(voted, lg, users[0], ta); len(acts) != 0 {
			t.Errorf("actions while following = %v", acts)
		}

		// Past the waiver deadline and the review window: the tick leaves
		// the league to FPL Draft and the next re-sync.
		e.Clock.Set(w.Gameweeks[8].WaiverDeadlineAt.Add(25 * time.Hour))
		res, err := r.Tick(e.Ctx)
		if err != nil {
			t.Fatal(err)
		}
		if res.WaiverRuns != 0 || res.TradesClosed != 0 || res.Errors != 0 {
			t.Fatalf("tick on a following league = %+v", res)
		}
		after := e.State(t, l.ID)
		if c := after.Claim(claim.ID); c == nil || c.Status != league.ClaimPending {
			t.Errorf("claim after the tick = %+v", c)
		}
		if tr := after.Trade(voted.ID); tr == nil || tr.Status != league.TradeInReview {
			t.Errorf("trade in review after the tick = %+v", tr)
		}
		// The waiver run and the trade closing check follow mode again in
		// their transaction: a run asked for directly, or a close whose
		// first read predates the switch, does nothing.
		if ran, err := r.Waivers().Run(e.Ctx, l.ID, w.UpcomingGW(e.Clock.Now())); err != nil || ran {
			t.Errorf("waiver run of a following league = %v %v", ran, err)
		}
		if n, err := trades.New(staleRepo{e.Repo}, e.Stats, e.Clock.Now, nil).CloseDue(e.Ctx, l.ID); err != nil || n != 0 {
			t.Errorf("trades closed in a following league = %d %v", n, err)
		}
		after = e.State(t, l.ID)
		if c := after.Claim(claim.ID); c == nil || c.Status != league.ClaimPending {
			t.Errorf("claim after a direct run = %+v", c)
		}
		if tr := after.Trade(voted.ID); tr == nil || tr.Status != league.TradeInReview {
			t.Errorf("trade in review after a stale close = %+v", tr)
		}

		// Played here again: the moves work and the tick runs the waivers.
		off := false
		if _, err := e.Leagues.Update(e.Ctx, users[0], l.ID, &name, league.SettingsInput{FollowFPL: &off, TradeReview: &review}); err != nil {
			t.Fatalf("stop following and rename at once: %v", err)
		}
		if _, err := e.Leagues.RenameTeam(e.Ctx, users[1], l.ID, tb, "New Name"); err != nil {
			t.Errorf("team name after following: %v", err)
		}
		if res, err := r.Tick(e.Ctx); err != nil || res.WaiverRuns != 1 {
			t.Errorf("tick after following = %+v %v", res, err)
		}
	})
}

// Follow mode is for imported leagues only.
func TestFollowModeNeedsAnImportedLeague(t *testing.T) {
	leaguetest.Each(t, func(t *testing.T, e *leaguetest.Env) {
		on := true
		l, users := e.InSeason(t, 4, league.SettingsInput{})
		if _, err := e.Leagues.Update(e.Ctx, users[0], l.ID, nil, league.SettingsInput{FollowFPL: &on}); slugOf(err) != "not-imported" {
			t.Errorf("follow a native league: %v", err)
		}
		u := e.User(t)
		if _, err := e.Leagues.Create(e.Ctx, u, "Another League", 4, "Mine", league.SettingsInput{FollowFPL: &on}); slugOf(err) != "not-imported" {
			t.Errorf("create a following native league: %v", err)
		}
		if got, _ := e.Repo.Get(e.Ctx, l.ID); got.Settings.FollowFPL {
			t.Error("a native league follows FPL")
		}
	})
}
