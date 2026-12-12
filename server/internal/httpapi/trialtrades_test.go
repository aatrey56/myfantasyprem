package httpapi

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"
	"github.com/aatrey56/myfantasyprem/server/internal/league"
	"github.com/aatrey56/myfantasyprem/server/internal/mirror"
	"github.com/aatrey56/myfantasyprem/server/internal/store/storetest"
)

// A trade made here and confirmed by FPL Draft's trade (docs/adr/0019) is
// one trade: the trade list and the feed show the one made here (marked
// confirmed_in_fpl) and hide the FPL twin and its feed entry. Another FPL
// trade still shows.
func TestConfirmedTradeIsListedOnce(t *testing.T) {
	for _, store := range []string{"memory", "postgres"} {
		t.Run(store, func(t *testing.T) {
			var pool *pgxpool.Pool
			if store == "postgres" {
				pool = storetest.New(t)
			}
			srv, clock := newTestServerOn(pool)
			realStats(t, srv, clock)
			opts := testOptions()
			h := newHandler(opts, newRoutes(opts, srv))
			ctx := context.Background()
			commish := userOf(t, srv, testToken)
			member := userOf(t, srv, signIn(srv, "Priya N.", "priya-"+store+"@example.com"))
			l := importedLeague(t, srv, commish, member, true)
			w, err := league.SeasonWorld(ctx, srv.stats)
			if err != nil {
				t.Fatal(err)
			}
			players := slices.Sorted(maps.Keys(w.Players))[:4]
			a, b := l.Teams[0].ID, l.Teams[1].ID
			now := clock.Now()
			trade := func(at time.Time, from, to string, offered, requested string, follow string) league.Trade {
				return league.Trade{ID: ids.New("trd"), OfferingTeamID: from, ReceivingTeamID: to, Offered: []string{offered},
					Requested: []string{requested}, Status: league.TradeProcessed, CreatedAt: at, ExpiresAt: at, ProcessedAt: &at,
					EffectiveGW: 6, Votes: map[string]string{}, FollowState: follow}
			}
			here := trade(now.Add(-3*time.Hour), a, b, players[0], players[1], league.TradeExecutedInApp)
			twin := trade(now.Add(-2*time.Hour), b, a, players[1], players[0], "")
			other := trade(now.Add(-time.Hour), a, b, players[2], players[3], "")
			feed := map[string]string{}
			err = srv.leagues.Repo().Tx(ctx, func(tx league.Tx) error {
				st, err := tx.LoadState(ctx, l.ID)
				if err != nil {
					return err
				}
				for i, tr := range []league.Trade{here, twin, other} {
					st.Trades = append(st.Trades, tr)
					x := league.Txn{ID: ids.New("txn"), Kind: league.TxnTrade, Gameweek: 6, OccurredAt: *tr.ProcessedAt, TradeID: tr.ID,
						Status: tr.Status, OfferingTeamID: tr.OfferingTeamID, ReceivingTeamID: tr.ReceivingTeamID,
						Offered: tr.Offered, Requested: tr.Requested, FollowState: tr.FollowState}
					st.NewTxns = append(st.NewTxns, x)
					feed[tr.ID] = x.ID
					if i > 0 {
						st.SetRef(league.RefTrade, mirror.Provider, tr.ID, tr.ID)
					}
				}
				return tx.SaveState(ctx, st)
			})
			if err != nil {
				t.Fatal(err)
			}
			// The sync's verdict, as SettleAppTrades leaves it.
			err = srv.leagues.Repo().Tx(ctx, func(tx league.Tx) error {
				st, err := tx.LoadState(ctx, l.ID)
				if err != nil {
					return err
				}
				st.TradeFollow = map[string]league.FollowMark{here.ID: {State: league.TradeConfirmedInFPL, ConfirmedBy: twin.ID}}
				return tx.SaveState(ctx, st)
			})
			if err != nil {
				t.Fatal(err)
			}

			var list TradeListResponse
			rec := do(h, http.MethodGet, "/v1/leagues/"+l.ID+"/trades", "")
			if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("trades = %d %s", rec.Code, rec.Body)
			}
			var got []string
			for _, tr := range list.Data {
				got = append(got, tr.Id)
				if tr.Id == here.ID && (tr.FollowState == nil || *tr.FollowState != ConfirmedInFpl) {
					t.Errorf("trade made here = %+v", tr)
				}
			}
			if want := []string{other.ID, here.ID}; !slices.Equal(got, want) {
				t.Errorf("trades = %v, want %v (twin %s)", got, want, twin.ID)
			}

			var txns struct {
				Data []struct {
					ID string `json:"id"`
				} `json:"data"`
			}
			rec = do(h, http.MethodGet, "/v1/leagues/"+l.ID+"/transactions?kind=trade", "")
			if err := json.Unmarshal(rec.Body.Bytes(), &txns); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("transactions = %d %s", rec.Code, rec.Body)
			}
			got = nil
			for _, x := range txns.Data {
				got = append(got, x.ID)
			}
			if want := []string{feed[other.ID], feed[here.ID]}; !slices.Equal(got, want) {
				t.Errorf("feed = %v, want %v (twin's %s)", got, want, feed[twin.ID])
			}
		})
	}
}
