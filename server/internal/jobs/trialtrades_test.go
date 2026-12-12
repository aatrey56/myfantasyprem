package jobs

import (
	"testing"

	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/leaguetest"
	"github.com/aatrey56/myfantasyprem/server/internal/trades"
)

// Trades in the app (docs/adr/0019): a league that follows FPL Draft
// always makes and executes its trades here under its own trade rules
// (offer, decline, withdraw, accept into the league vote, the vote, the
// commissioner's review, the tick closing the window), marking each
// executed trade and its feed entry executed_in_app. Every other move stays
// refused.
func TestTradesInAppInFollowLeague(t *testing.T) {
	leaguetest.Each(t, func(t *testing.T, e *leaguetest.Env) {
		r := runner(e, &leaguetest.Notes{})
		w := e.World(t)
		l, users := e.InSeason(t, 4, league.SettingsInput{})
		err := e.Repo.Tx(e.Ctx, func(tx league.Tx) error {
			lg, err := tx.Load(e.Ctx, l.ID)
			if err != nil {
				return err
			}
			lg.Source, lg.FPLLeagueID, lg.Settings.FollowFPL = league.SourceFPL, 90001, true
			return tx.Save(e.Ctx, lg)
		})
		if err != nil {
			t.Fatal(err)
		}
		st := e.State(t, l.ID)
		ta, tb, tc, td := l.Teams[0].ID, l.Teams[1].ID, l.Teams[2].ID, l.Teams[3].ID
		pair := func(from, to string, skip int) (string, string) {
			give := st.Game.RosterAt(from, 8)[skip]
			for _, p := range st.Game.RosterAt(to, 8) {
				if w.Players[p].Position == w.Players[give].Position {
					return give, p
				}
			}
			t.Fatal("no pair")
			return "", ""
		}

		lg := st.League
		if !lg.FollowsFPL() {
			t.Fatalf("league = %+v", lg)
		}
		a1, b1 := pair(ta, tb, 1)

		// Offer, decline and withdraw.
		_, declined, err := r.Trades().Propose(e.Ctx, users[0], l.ID, tb, []string{a1}, []string{b1}, "")
		if err != nil {
			t.Fatalf("propose: %v", err)
		}
		if acts := trades.Actions(declined, lg, users[1], tb); len(acts) != 2 {
			t.Errorf("receiver's actions = %v", acts)
		}
		if _, declined, err = r.Trades().Decline(e.Ctx, users[1], l.ID, declined.ID); err != nil || declined.Status != league.TradeDeclined {
			t.Fatalf("decline = %+v %v", declined, err)
		}
		_, withdrawn, err := r.Trades().Propose(e.Ctx, users[0], l.ID, tb, []string{a1}, []string{b1}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, withdrawn, err = r.Trades().Withdraw(e.Ctx, users[0], l.ID, withdrawn.ID); err != nil || withdrawn.Status != league.TradeWithdrawn {
			t.Fatalf("withdraw = %+v %v", withdrawn, err)
		}

		// Accepted into the league's vote (its normal rule), voted on,
		// executed by the tick once the window closes.
		_, voted, err := r.Trades().Propose(e.Ctx, users[0], l.ID, tb, []string{a1}, []string{b1}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, voted, err = r.Trades().Accept(e.Ctx, users[1], l.ID, voted.ID); err != nil || voted.Status != league.TradeInReview {
			t.Fatalf("accept = %+v %v", voted, err)
		}
		if _, _, err := r.Trades().Vote(e.Ctx, users[2], l.ID, voted.ID, trades.VoteAllow); err != nil {
			t.Errorf("vote: %v", err)
		}
		// The commissioner's review of another trade.
		c1, d1 := pair(tc, td, 1)
		_, reviewed, err := r.Trades().Propose(e.Ctx, users[2], l.ID, td, []string{c1}, []string{d1}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, reviewed, err = r.Trades().Accept(e.Ctx, users[3], l.ID, reviewed.ID); err != nil {
			t.Fatal(err)
		}
		if _, reviewed, err = r.Trades().Review(e.Ctx, users[0], l.ID, reviewed.ID, trades.DecisionApprove, ""); err != nil ||
			reviewed.Status != league.TradeProcessed || reviewed.FollowState != league.TradeExecutedInApp {
			t.Fatalf("commissioner approves = %+v %v", reviewed, err)
		}

		// Every other move stays FPL Draft's.
		lu := league.EffectiveLineup(st.Game, w, ta, 8)
		moves := map[string]error{"lineup": r.Lineups().Set(e.Ctx, users[0], l.ID, ta, 8, lu.Slots[:11], lu.Slots[11:])}
		owned := st.Game.OwnerAt(8)
		var free string
		for id, p := range w.Players {
			if _, ok := owned[id]; !ok && p.Position == w.Players[a1].Position {
				free = id
				break
			}
		}
		mine := st.Game.RosterAt(ta, 8)
		_, _, moves["claim"] = r.Waivers().CreateClaim(e.Ctx, users[0], l.ID, free, mine[2])
		_, _, moves["free agent"] = r.Waivers().AddFreeAgent(e.Ctx, users[0], l.ID, free, mine[2])
		_, moves["team name"] = e.Leagues.RenameTeam(e.Ctx, users[1], l.ID, tb, "New Name")
		review := league.ReviewCommissioner
		_, moves["trade review"] = e.Leagues.Update(e.Ctx, users[0], l.ID, nil, league.SettingsInput{TradeReview: &review})
		for what, err := range moves {
			if slugOf(err) != "league-follows-fpl" {
				t.Errorf("%s in a following league: %v", what, err)
			}
		}

		e.Clock.Set(*voted.ReviewEndsAt)
		if res, err := r.Tick(e.Ctx); err != nil || res.TradesClosed != 1 || res.WaiverRuns != 0 {
			t.Fatalf("tick = %+v %v", res, err)
		}
		tr, err := e.Repo.Trade(e.Ctx, l.ID, voted.ID)
		if err != nil || tr.Status != league.TradeProcessed || tr.FollowState != league.TradeExecutedInApp {
			t.Fatalf("voted trade after the window = %+v %v", tr, err)
		}
		after := e.State(t, l.ID)
		if !after.Game.Holds(tb, a1) || !after.Game.Holds(ta, b1) || !after.Game.Holds(td, c1) || !after.Game.Holds(tc, d1) {
			t.Error("the players did not move")
		}
		txns, err := e.Repo.Transactions(e.Ctx, l.ID)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, x := range txns {
			if x.Kind == league.TxnTrade && (x.TradeID == voted.ID || x.TradeID == reviewed.ID) {
				n++
				if x.FollowState != league.TradeExecutedInApp {
					t.Errorf("feed entry = %+v", x)
				}
			}
		}
		if n != 2 {
			t.Errorf("%d feed entries for the trades", n)
		}
	})
}
