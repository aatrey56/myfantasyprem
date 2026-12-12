package trades

import (
	"testing"

	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/leaguetest"
	"github.com/aatrey56/myfantasyprem/server/internal/scoring"
	"github.com/aatrey56/myfantasyprem/server/internal/stats"
)

// In a league that follows FPL Draft (docs/adr/0019) a trade accepted while
// the gameweek is locked waits as accepted, with nothing to do on it and
// nothing for CloseDue; once the gameweek is over it goes through the
// league's review (none here: processed at once). A league played only
// here processes it at once.
func TestTradeAcceptedInALockedGameweekWaits(t *testing.T) {
	leaguetest.Each(t, func(t *testing.T, e *leaguetest.Env) {
		ctx := e.Ctx
		f := newFixture(t, e, 4, league.ReviewNone)
		s := f.s
		cur := f.w.CurrentGW(e.Clock.Now())
		if g := f.w.Gameweeks[cur]; cur < 1 || g.Finished || g.DataChecked {
			t.Fatalf("gameweek %d is not locked: %+v", cur, g)
		}
		trade := func(k int) league.Trade {
			t.Helper()
			_, tr, err := s.Propose(ctx, f.users[0], f.l.ID, f.teams[1], []string{f.at(t, 0, scoring.DEF)[k]}, []string{f.at(t, 1, scoring.DEF)[k]}, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, tr, err = s.Accept(ctx, f.users[1], f.l.ID, tr.ID); err != nil {
				t.Fatal(err)
			}
			return tr
		}
		if tr := trade(0); tr.Status != league.TradeProcessed {
			t.Fatalf("native league, locked gameweek = %+v", tr)
		}
		err := e.Repo.Tx(ctx, func(tx league.Tx) error {
			l, err := tx.Load(ctx, f.l.ID)
			if err != nil {
				return err
			}
			l.Source, l.FPLLeagueID, l.Settings.FollowFPL = league.SourceFPL, 90001, true
			return tx.Save(ctx, l)
		})
		if err != nil {
			t.Fatal(err)
		}
		waiting := trade(1)
		if waiting.Status != league.TradeAccepted || waiting.ProcessedAt != nil {
			t.Fatalf("following, locked gameweek = %+v", waiting)
		}
		if acts := Actions(waiting, f.l, f.users[2], f.teams[2]); len(acts) != 0 {
			t.Errorf("actions on a waiting trade = %v", acts)
		}
		if n, err := s.CloseDue(ctx, f.l.ID); n != 0 || err != nil {
			t.Fatalf("close while locked: %d %v", n, err)
		}
		g := f.w.Gameweeks[cur]
		g.Finished, g.DataChecked = true, true
		if err := e.Stats.Apply(ctx, stats.Batch{Gameweeks: []stats.Gameweek{g}}); err != nil {
			t.Fatal(err)
		}
		if n, err := s.CloseDue(ctx, f.l.ID); n != 1 || err != nil {
			t.Fatalf("close once the gameweek is over: %d %v", n, err)
		}
		_, got, _ := s.Get(ctx, f.users[0], f.l.ID, waiting.ID)
		if got.Status != league.TradeProcessed || got.FollowState != league.TradeExecutedInApp {
			t.Errorf("waiting trade = %+v", got)
		}
	})
}

// A trade waiting for a locked gameweek fails once it is over when the
// league's trade deadline passed meanwhile.
func TestWaitingTradePastTheDeadlineFails(t *testing.T) {
	leaguetest.Each(t, func(t *testing.T, e *leaguetest.Env) {
		ctx := e.Ctx
		f := newFixture(t, e, 4, league.ReviewLeagueVote)
		s := f.s
		cur := f.w.CurrentGW(e.Clock.Now())
		follow := func(deadline *int) {
			t.Helper()
			err := e.Repo.Tx(ctx, func(tx league.Tx) error {
				l, err := tx.Load(ctx, f.l.ID)
				if err != nil {
					return err
				}
				l.Source, l.FPLLeagueID, l.Settings.FollowFPL, l.Settings.TradeDeadlineGW = league.SourceFPL, 90001, true, deadline
				return tx.Save(ctx, l)
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		follow(nil)
		_, tr, err := s.Propose(ctx, f.users[0], f.l.ID, f.teams[1], []string{f.at(t, 0, scoring.MID)[0]}, []string{f.at(t, 1, scoring.MID)[0]}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, tr, err = s.Accept(ctx, f.users[1], f.l.ID, tr.ID); err != nil || tr.Status != league.TradeAccepted {
			t.Fatalf("accept while locked = %+v %v", tr, err)
		}
		follow(&cur)
		g := f.w.Gameweeks[cur]
		g.Finished, g.DataChecked = true, true
		if err := e.Stats.Apply(ctx, stats.Batch{Gameweeks: []stats.Gameweek{g}}); err != nil {
			t.Fatal(err)
		}
		if n, err := s.CloseDue(ctx, f.l.ID); n != 1 || err != nil {
			t.Fatalf("close: %d %v", n, err)
		}
		if _, got, _ := s.Get(ctx, f.users[0], f.l.ID, tr.ID); got.Status != league.TradeFailed || got.FailureReason != league.TradeFailDeadline {
			t.Errorf("trade = %+v", got)
		}
		if _, _, err := s.Propose(ctx, f.users[0], f.l.ID, f.teams[1], []string{f.at(t, 0, scoring.FWD)[0]}, []string{f.at(t, 1, scoring.FWD)[0]}, ""); slug(err) != "trade-deadline" {
			t.Errorf("propose past the deadline: %v", err)
		}
	})
}
