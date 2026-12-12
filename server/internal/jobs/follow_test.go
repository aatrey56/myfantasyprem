package jobs

import (
	"errors"
	"slices"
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

// An imported league that follows FPL Draft is played here too
// (docs/adr/0019): every move works, claims made before it followed
// included, and the tick runs its waivers and closes its trade windows
// (once the locked gameweek is over). Only the league name and the
// settings FPL Draft owns answer league-follows-fpl. Turning follow mode
// off allows those again.
func TestFollowingLeaguePlaysHereAndTheTickRunsIt(t *testing.T) {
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
		_, _, moves["update claim"] = r.Waivers().UpdateClaim(e.Ctx, users[0], l.ID, claim.ID, mine[1])
		_, _, moves["reorder claims"] = r.Waivers().Reorder(e.Ctx, users[0], l.ID, []string{claim.ID})
		_, moves["team name"] = e.Leagues.RenameTeam(e.Ctx, users[1], l.ID, tb, "New Name")
		for what, err := range moves {
			if err != nil {
				t.Errorf("%s while following: %v", what, err)
			}
		}
		refused := map[string]error{}
		_, refused["league name"] = e.Leagues.Update(e.Ctx, users[0], l.ID, &name, league.SettingsInput{})
		_, refused["trade review"] = e.Leagues.Update(e.Ctx, users[0], l.ID, nil, league.SettingsInput{TradeReview: &review})
		_, refused["waiver order"] = e.Leagues.Update(e.Ctx, users[0], l.ID, nil, league.SettingsInput{WaiverOrder: &order})
		for what, err := range refused {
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
		if acts := trades.Actions(voted, lg, users[0], ta); len(acts) == 0 {
			t.Errorf("no actions while following")
		}
		if _, _, err := r.Trades().Withdraw(e.Ctx, users[0], l.ID, offer.ID); err != nil {
			t.Errorf("withdraw while following: %v", err)
		}

		// Past the waiver deadline: the tick runs the waivers (the claim
		// wins, marked as made here) and, the gameweek being locked, the
		// trade whose vote is over waits for it to end.
		e.Clock.Set(w.Gameweeks[8].WaiverDeadlineAt.Add(time.Minute))
		res, err := r.Tick(e.Ctx)
		if err != nil {
			t.Fatal(err)
		}
		if res.WaiverRuns != 1 || res.Errors != 0 {
			t.Fatalf("tick on a following league = %+v", res)
		}
		if c, _ := e.Repo.Claims(e.Ctx, l.ID, ta); len(c) != 1 || c[0].Status != league.ClaimWon {
			t.Errorf("claims after the tick = %+v", c)
		}
		txns, _ := e.Repo.Transactions(e.Ctx, l.ID)
		if i := slices.IndexFunc(txns, func(x league.Txn) bool { return x.Kind == league.TxnWaiver }); i < 0 ||
			txns[i].FollowState != league.TradeExecutedInApp {
			t.Errorf("feed after the waiver run = %+v", txns)
		}
		e.Clock.Set(w.Gameweeks[8].DeadlineAt.Add(time.Hour))
		if res, err := r.Tick(e.Ctx); err != nil || res.TradesClosed != 0 {
			t.Fatalf("tick while gameweek 8 is locked = %+v %v", res, err)
		}
		finishGW(t, e, 8)
		if res, err := r.Tick(e.Ctx); err != nil || res.TradesClosed != 1 {
			t.Fatalf("tick once gameweek 8 is over = %+v %v", res, err)
		}
		if tr, err := e.Repo.Trade(e.Ctx, l.ID, voted.ID); err != nil || tr.Status != league.TradeProcessed || tr.FollowState != league.TradeExecutedInApp {
			t.Errorf("trade after the tick = %+v %v", tr, err)
		}

		// Played here only: the settings FPL Draft owns can change.
		off := false
		if _, err := e.Leagues.Update(e.Ctx, users[0], l.ID, &name, league.SettingsInput{FollowFPL: &off, TradeReview: &review}); err != nil {
			t.Fatalf("stop following and rename at once: %v", err)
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
