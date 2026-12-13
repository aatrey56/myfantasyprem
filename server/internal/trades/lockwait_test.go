package trades

import (
	"slices"
	"testing"
	"time"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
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

// The commissioner's approval while the gameweek is locked, in a league
// that follows FPL Draft, is recorded and waits: the trade stays in review
// with no actions left on it, and CloseDue processes it once the gameweek
// is over, never mid-gameweek.
func TestCommissionerApprovalInALockedGameweekWaits(t *testing.T) {
	leaguetest.Each(t, func(t *testing.T, e *leaguetest.Env) {
		ctx := e.Ctx
		f := newFixture(t, e, 4, league.ReviewCommissioner)
		s := f.s
		cur := f.w.CurrentGW(e.Clock.Now())
		// In review before the league follows FPL Draft (accepted while
		// unlocked, as far as the review goes).
		_, tr, err := s.Propose(ctx, f.users[1], f.l.ID, f.teams[2], []string{f.at(t, 1, scoring.MID)[0]}, []string{f.at(t, 2, scoring.MID)[0]}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, tr, err = s.Accept(ctx, f.users[2], f.l.ID, tr.ID); err != nil || tr.Status != league.TradeInReview {
			t.Fatalf("accept = %+v %v", tr, err)
		}
		err = e.Repo.Tx(ctx, func(tx league.Tx) error {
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
		_, got, err := s.Review(ctx, f.users[0], f.l.ID, tr.ID, DecisionApprove, "fine")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != league.TradeInReview || got.DecidedBy != f.users[0] || got.ProcessedAt != nil {
			t.Fatalf("approved while locked = %+v", got)
		}
		if acts := Actions(got, f.l, f.users[0], f.teams[0]); len(acts) != 0 {
			t.Errorf("actions on an approved, waiting trade = %v", acts)
		}
		if _, _, err := s.Review(ctx, f.users[0], f.l.ID, tr.ID, DecisionVeto, ""); slug(err) != "trade-review-closed" {
			t.Errorf("second review: %v", err)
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
		_, got, _ = s.Get(ctx, f.users[1], f.l.ID, tr.ID)
		if got.Status != league.TradeProcessed || got.FollowState != league.TradeExecutedInApp || got.DecidedBy != f.users[0] {
			t.Errorf("trade = %+v", got)
		}
	})
}

// A trade waiting for a locked gameweek that FPL Draft processed meanwhile
// (a sync imported the same trade, same teams, players and directions,
// processed after the acceptance here, and moved the players): once the
// gameweek is over it is processed here as confirmed by FPL's trade, not
// failed because the players already moved (docs/adr/0019).
func TestWaitingTradeProcessedInFPLMeanwhileIsConfirmed(t *testing.T) {
	leaguetest.Each(t, func(t *testing.T, e *leaguetest.Env) {
		ctx := e.Ctx
		f := newFixture(t, e, 4, league.ReviewNone)
		s := f.s
		cur := f.w.CurrentGW(e.Clock.Now())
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
		give, get := f.at(t, 0, scoring.MID)[0], f.at(t, 1, scoring.MID)[0]
		_, tr, err := s.Propose(ctx, f.users[0], f.l.ID, f.teams[1], []string{give}, []string{get}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, tr, err = s.Accept(ctx, f.users[1], f.l.ID, tr.ID); err != nil || tr.Status != league.TradeAccepted {
			t.Fatalf("accept while locked = %+v %v", tr, err)
		}
		// FPL Draft processes the same trade; a sync imports it and moves
		// the players.
		e.Clock.Advance(time.Hour)
		now := e.Clock.Now()
		twin := league.Trade{ID: ids.New("trd"), OfferingTeamID: f.teams[0], ReceivingTeamID: f.teams[1],
			Offered: []string{give}, Requested: []string{get}, Status: league.TradeProcessed, CreatedAt: now,
			ExpiresAt: now, RespondedAt: &now, ProcessedAt: &now, ReviewMode: league.ReviewCommissioner, EffectiveGW: cur + 1,
			Votes: map[string]string{}}
		err = e.Repo.Tx(ctx, func(tx league.Tx) error {
			st, err := tx.LoadState(ctx, f.l.ID)
			if err != nil {
				return err
			}
			st.Trades = append(st.Trades, twin)
			st.SetRef(league.RefTrade, "fpl", "777", twin.ID)
			st.Game.Release(f.teams[0], give, cur+1)
			st.Game.Release(f.teams[1], get, cur+1)
			st.Game.Acquire(f.teams[1], give, cur+1, "trade")
			st.Game.Acquire(f.teams[0], get, cur+1, "trade")
			return tx.SaveState(ctx, st)
		})
		if err != nil {
			t.Fatal(err)
		}
		g := f.w.Gameweeks[cur]
		g.Finished, g.DataChecked = true, true
		if err := e.Stats.Apply(ctx, stats.Batch{Gameweeks: []stats.Gameweek{g}}); err != nil {
			t.Fatal(err)
		}
		if n, err := s.CloseDue(ctx, f.l.ID); n != 1 || err != nil {
			t.Fatalf("close once the gameweek is over: %d %v", n, err)
		}
		_, got, _ := s.Get(ctx, f.users[0], f.l.ID, tr.ID)
		if got.Status != league.TradeProcessed || got.FollowState != league.TradeConfirmedInFPL || got.ConfirmedBy != twin.ID ||
			got.FailureReason != "" {
			t.Errorf("trade = %+v", got)
		}
		roster := e.State(t, f.l.ID).Game.RosterAt(f.teams[0], cur+1)
		if !slices.Contains(roster, get) || slices.Contains(roster, give) {
			t.Errorf("team 0 roster = %v", roster)
		}
	})
}
