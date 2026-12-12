package store_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/aatrey56/myfantasyprem/server/internal/ids"

	"github.com/aatrey56/myfantasyprem/server/internal/store"
	"github.com/aatrey56/myfantasyprem/server/internal/store/storetest"
)

// The migration applies, rolls back to empty and applies again, and the
// database enforces the rules the architecture puts on it.
func TestOpenCapsPool(t *testing.T) {
	_, url := storetest.NewWithURL(t)
	for _, c := range []struct{ give, want int32 }{{0, store.DefaultMaxConns}, {3, 3}} {
		pool, err := store.Open(context.Background(), url, c.give)
		if err != nil {
			t.Fatal(err)
		}
		if got := pool.Config().MaxConns; got != c.want {
			t.Errorf("Open(%d): MaxConns = %d, want %d", c.give, got, c.want)
		}
		pool.Close()
	}
}

func TestMigrationsRoundTripAndConstraints(t *testing.T) {
	pool, url := storetest.NewWithURL(t)
	ctx := context.Background()

	if err := store.MigrateDown(ctx, url, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustExec(`INSERT INTO seasons (id) VALUES ('2026-27')`)
	mustExec(`INSERT INTO clubs (id, season, code, name) VALUES ('clb_1', '2026-27', 'NOR', 'Northgate')`)
	mustExec(`INSERT INTO players (id, display_name, position, club_id, availability, draft_rank)
	          VALUES ('plr_01k7m2xq8v00000000000000a1', 'R. Calder', 'MID', 'clb_1', 'available', 1)`)
	mustExec(`INSERT INTO leagues (id, name, season, status) VALUES ('lg_01k7m2xq8rfv3c9a4t6wbn5hdy', 'L', '2026-27', 'in_season')`)
	for _, tm := range []string{"tm_01k7m2xq8s0000000000000001", "tm_01k7m2xq8s0000000000000002"} {
		mustExec(`INSERT INTO teams (id, league_id, name, joined_at) VALUES ($1, 'lg_01k7m2xq8rfv3c9a4t6wbn5hdy', 'T', now())`, tm)
	}

	// One owner per player per gameweek: [1, 5) and [5, ∞) are fine...
	mustExec(`INSERT INTO roster_slots (league_id, team_id, player_id, from_gw, to_gw, acquired_via)
	          VALUES ('lg_01k7m2xq8rfv3c9a4t6wbn5hdy', 'tm_01k7m2xq8s0000000000000001', 'plr_01k7m2xq8v00000000000000a1', 1, 5, 'draft')`)
	mustExec(`INSERT INTO roster_slots (league_id, team_id, player_id, from_gw, acquired_via)
	          VALUES ('lg_01k7m2xq8rfv3c9a4t6wbn5hdy', 'tm_01k7m2xq8s0000000000000002', 'plr_01k7m2xq8v00000000000000a1', 5, 'trade')`)
	// ...but a second open-ended slot overlaps.
	_, err := pool.Exec(ctx, `INSERT INTO roster_slots (league_id, team_id, player_id, from_gw, acquired_via)
	          VALUES ('lg_01k7m2xq8rfv3c9a4t6wbn5hdy', 'tm_01k7m2xq8s0000000000000001', 'plr_01k7m2xq8v00000000000000a1', 7, 'waiver')`)
	if !store.IsExclusionViolation(err) {
		t.Fatalf("overlapping roster slot: err = %v, want exclusion violation", err)
	}

	// ADR 0006: a NULL season does not let the same external id map twice.
	mustExec(`INSERT INTO player_external_id (player_id, provider, external_id, match_method, confidence)
	          VALUES ('plr_01k7m2xq8v00000000000000a1', 'fpl', '9000068', 'exact_key', 1)`)
	_, err = pool.Exec(ctx, `INSERT INTO player_external_id (player_id, provider, external_id, match_method, confidence)
	          VALUES ('plr_01k7m2xq8v00000000000000a1', 'fpl', '9000068', 'exact_key', 1)`)
	if !store.IsUniqueViolation(err) {
		t.Fatalf("duplicate external id: err = %v, want unique violation", err)
	}

	// Public id patterns are enforced.
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, display_name) VALUES ('usr_1', 'x')`); err == nil {
		t.Fatal("malformed user id accepted")
	}
}

// ADR 0009: cmd/migrate, cmd/seed and cmd/api may all migrate at once.
// Concurrent migrators on an empty database must serialise on a lock, so
// every one succeeds and the schema is applied once. The race is timing
// dependent, so several fresh databases are raced.
func TestConcurrentMigrationsSerialise(t *testing.T) {
	admin := storetest.URL(t)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		conn, err := pgx.Connect(ctx, admin)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	const rounds, n = 10, 8
	for round := range rounds {
		name := "mfp_mig_" + strings.ToLower(ids.ULID())
		exec("CREATE DATABASE " + name)
		t.Cleanup(func() { exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
		u, err := url.Parse(admin)
		if err != nil {
			t.Fatal(err)
		}
		u.Path = "/" + name

		errs := make(chan error, n)
		start := make(chan struct{})
		for range n {
			go func() {
				<-start
				errs <- store.Migrate(ctx, u.String())
			}()
		}
		close(start)
		for range n {
			if err := <-errs; err != nil {
				t.Errorf("round %d: concurrent migrate: %v", round, err)
			}
		}
		var buf bytes.Buffer
		if err := store.MigrationStatus(ctx, u.String(), &buf); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "pending") {
			t.Errorf("round %d: migrations left pending:\n%s", round, buf.String())
		}
	}
}

// Migration 8 gives a league drafted mid-season before the draft recorded
// its first gameweek a startGameweek of its first matchup's gameweek, and
// leaves a league that started at gameweek 1 alone.
func TestMigrationRecordsLeagueFirstGameweek(t *testing.T) {
	pool, url := storetest.NewWithURL(t)
	ctx := context.Background()
	if err := store.MigrateDown(ctx, url, 7); err != nil {
		t.Fatal(err)
	}
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustExec(`INSERT INTO seasons (id) VALUES ('2026-27')`)
	leagues := map[string]int{"lg_01k7m2xq8rfv3c9a4t6wbn5hd1": 8, "lg_01k7m2xq8rfv3c9a4t6wbn5hd2": 1}
	n := 0
	for id, first := range leagues {
		n++
		team := fmt.Sprintf("tm_01k7m2xq8s000000000000000%d", n)
		mustExec(`INSERT INTO leagues (id, name, season, status) VALUES ($1, 'L', '2026-27', 'in_season')`, id)
		mustExec(`INSERT INTO teams (id, league_id, name, joined_at) VALUES ($1, $2, 'T', now())`, team, id)
		// (waiverOrder and tradeReview set, so migrations 13 and 24 add no version of their own.)
		mustExec(`INSERT INTO league_settings (league_id, version, settings) VALUES ($1, 1, '{"teamCount": 4, "startGameweek": 1, "endGameweek": 38, "waiverOrder": "rolling", "tradeReview": "commissioner"}')`, id)
		for gw := first; gw <= first+1; gw++ {
			mustExec(`INSERT INTO matchups (id, league_id, gameweek, home_team_id) VALUES ($1, $2, $3, $4)`,
				fmt.Sprintf("mu_01k7m2xq8s00000000000000%d%d", n, gw%10), id, gw, team)
		}
	}
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	for id, first := range leagues {
		var start, count int
		if err := pool.QueryRow(ctx, `SELECT (settings ->> 'startGameweek')::int FROM league_settings
		    WHERE league_id = $1 ORDER BY version DESC LIMIT 1`, id).Scan(&start); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM league_settings WHERE league_id = $1`, id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if start != first {
			t.Errorf("%s: startGameweek %d, want %d", id, start, first)
		}
		if want := map[bool]int{true: 2, false: 1}[first > 1]; count != want {
			t.Errorf("%s: %d settings versions, want %d", id, count, want)
		}
	}
}

// Migration 13 gives existing imported leagues FPL's reverse-standings
// waiver order and existing native leagues the rolling order they were
// made with, each in a new settings version; a league that already has
// the setting is left alone.
func TestMigrationSetsWaiverOrder(t *testing.T) {
	pool, url := storetest.NewWithURL(t)
	ctx := context.Background()
	if err := store.MigrateDown(ctx, url, 12); err != nil {
		t.Fatal(err)
	}
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustExec(`INSERT INTO seasons (id) VALUES ('2026-27')`)
	type want struct {
		order    string
		versions int
	}
	leagues := map[string]struct {
		source, settings string
		want             want
	}{
		// (tradeReview set, so migration 24 adds no version of its own, and
		// followFpl on the imported league, so neither does migration 26.)
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd1": {"native", `{"teamCount": 4, "tradeReview": "commissioner"}`, want{"rolling", 2}},
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd2": {"fpl_import", `{"teamCount": 12, "tradeReview": "commissioner", "followFpl": true}`, want{"reverse_standings", 2}},
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd3": {"native", `{"teamCount": 4, "waiverOrder": "reverse_standings", "tradeReview": "commissioner"}`, want{"reverse_standings", 1}},
	}
	for id, l := range leagues {
		mustExec(`INSERT INTO leagues (id, name, season, status, source) VALUES ($1, 'L', '2026-27', 'in_season', $2)`, id, l.source)
		mustExec(`INSERT INTO league_settings (league_id, version, settings) VALUES ($1, 1, $2)`, id, l.settings)
	}
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	for id, l := range leagues {
		var got want
		if err := pool.QueryRow(ctx, `SELECT settings ->> 'waiverOrder', (SELECT count(*) FROM league_settings WHERE league_id = $1)
		    FROM league_settings WHERE league_id = $1 ORDER BY version DESC LIMIT 1`, id).Scan(&got.order, &got.versions); err != nil {
			t.Fatal(err)
		}
		if got != l.want {
			t.Errorf("%s league: %+v, want %+v", l.source, got, l.want)
		}
	}
}

// Migration 24 switches leagues still on the old default (no trade review)
// to a league vote of 24 hours and a third of the managers, in a new
// settings version; leagues that chose commissioner review or a vote
// (imported FPL leagues review by commissioner) are left alone, and trades
// already open stay as they are.
func TestMigrationSwitchesDefaultTradeReview(t *testing.T) {
	pool, url := storetest.NewWithURL(t)
	ctx := context.Background()
	if err := store.MigrateDown(ctx, url, 23); err != nil {
		t.Fatal(err)
	}
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustExec(`INSERT INTO seasons (id) VALUES ('2026-27')`)
	type want struct {
		review   string
		hours    int
		versions int
	}
	leagues := map[string]struct {
		settings string
		want     want
	}{
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd1": {`{"teamCount": 4, "tradeReview": "none", "reviewHours": 0, "vetoThreshold": 0.5}`, want{"league_vote", 24, 2}},
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd2": {`{"teamCount": 4}`, want{"league_vote", 24, 2}},
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd3": {`{"teamCount": 12, "tradeReview": "commissioner", "reviewHours": 24, "vetoThreshold": 0.5}`, want{"commissioner", 24, 1}},
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd4": {`{"teamCount": 8, "tradeReview": "league_vote", "reviewHours": 48, "vetoThreshold": 0.25}`, want{"league_vote", 48, 1}},
	}
	for id, l := range leagues {
		mustExec(`INSERT INTO leagues (id, name, season, status) VALUES ($1, 'L', '2026-27', 'in_season')`, id)
		mustExec(`INSERT INTO league_settings (league_id, version, settings) VALUES ($1, 1, $2)`, id, l.settings)
	}
	// Trades in the vote league: one in a vote, one in commissioner review,
	// one already processed.
	const voteLeague = "lg_01k7m2xq8rfv3c9a4t6wbn5hd4"
	mustExec(`INSERT INTO teams (id, league_id, name, joined_at) VALUES
	    ('tm_01k7m2xq8rfv3c9a4t6wbn5ht1', $1, 'A', now()), ('tm_01k7m2xq8rfv3c9a4t6wbn5ht2', $1, 'B', now())`, voteLeague)
	trades := map[string]struct {
		status, mode string
		frozen       *float64
	}{
		"trd_01k7m2xq8rfv3c9a4t6wbn5ht1": {"in_review", "league_vote", ptr(0.25)},
		"trd_01k7m2xq8rfv3c9a4t6wbn5ht2": {"in_review", "commissioner", nil},
		"trd_01k7m2xq8rfv3c9a4t6wbn5ht3": {"processed", "league_vote", nil},
	}
	for id, tr := range trades {
		mustExec(`INSERT INTO trades (id, league_id, offering_team_id, receiving_team_id, status, created_at, review_mode)
		    VALUES ($1, $2, 'tm_01k7m2xq8rfv3c9a4t6wbn5ht1', 'tm_01k7m2xq8rfv3c9a4t6wbn5ht2', $3, now(), $4)`, id, voteLeague, tr.status, tr.mode)
	}
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	// A trade already in a vote keeps the league's threshold from then on.
	for id, tr := range trades {
		var got *float64
		if err := pool.QueryRow(ctx, `SELECT veto_threshold FROM trades WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (tr.frozen == nil) || got != nil && *got != *tr.frozen {
			t.Errorf("%s %s trade: veto threshold %v, want %v", tr.status, tr.mode, got, tr.frozen)
		}
	}
	for id, l := range leagues {
		var (
			got       want
			threshold float64
		)
		if err := pool.QueryRow(ctx, `SELECT settings ->> 'tradeReview', (settings ->> 'reviewHours')::int, (settings ->> 'vetoThreshold')::float8,
		      (SELECT count(*) FROM league_settings WHERE league_id = $1)
		    FROM league_settings WHERE league_id = $1 ORDER BY version DESC LIMIT 1`, id).Scan(&got.review, &got.hours, &threshold, &got.versions); err != nil {
			t.Fatal(err)
		}
		if got != l.want {
			t.Errorf("%s: %+v, want %+v", l.settings, got, l.want)
		}
		if l.want.review == "league_vote" && l.want.versions == 2 && (threshold < 0.3333 || threshold > 0.3334) {
			t.Errorf("%s: veto threshold %v, want a third", l.settings, threshold)
		}
	}
	// Other settings of a switched league survive the new version.
	var teams int
	if err := pool.QueryRow(ctx, `SELECT (settings ->> 'teamCount')::int FROM league_settings
	    WHERE league_id = 'lg_01k7m2xq8rfv3c9a4t6wbn5hd1' ORDER BY version DESC LIMIT 1`).Scan(&teams); err != nil || teams != 4 {
		t.Errorf("teamCount after migration = %d, %v", teams, err)
	}
}

// Migration 26 makes every imported FPL league follow FPL Draft (ADR
// 0018), in a new settings version that keeps the rest of its settings;
// native leagues, and an imported league already following, are left
// alone. The sync record gains the automatic re-syncs' columns.
func TestMigrationFollowsFPLDraft(t *testing.T) {
	pool, url := storetest.NewWithURL(t)
	ctx := context.Background()
	if err := store.MigrateDown(ctx, url, 25); err != nil {
		t.Fatal(err)
	}
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustExec(`INSERT INTO seasons (id) VALUES ('2026-27')`)
	type want struct {
		follow   bool
		versions int
	}
	leagues := map[string]struct {
		source, settings string
		want             want
	}{
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd1": {"fpl_import", `{"teamCount": 12, "tradeReview": "commissioner", "reviewHours": 24}`, want{true, 2}},
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd2": {"fpl_import", `{"teamCount": 8, "tradeReview": "league_vote", "followFpl": true}`, want{true, 1}},
		"lg_01k7m2xq8rfv3c9a4t6wbn5hd3": {"native", `{"teamCount": 4, "tradeReview": "league_vote"}`, want{false, 1}},
	}
	for id, l := range leagues {
		mustExec(`INSERT INTO leagues (id, name, season, status, source) VALUES ($1, 'L', '2026-27', 'in_season', $2)`, id, l.source)
		mustExec(`INSERT INTO league_settings (league_id, version, settings) VALUES ($1, 1, $2)`, id, l.settings)
	}
	mustExec(`INSERT INTO mirror_sync (league_id, last_synced_at, note) VALUES ('lg_01k7m2xq8rfv3c9a4t6wbn5hd1', now(), 'Re-synced from FPL.')`)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	for id, l := range leagues {
		var got want
		var review string
		if err := pool.QueryRow(ctx, `SELECT coalesce((settings ->> 'followFpl')::boolean, false), settings ->> 'tradeReview',
		      (SELECT count(*) FROM league_settings WHERE league_id = $1)
		    FROM league_settings WHERE league_id = $1 ORDER BY version DESC LIMIT 1`, id).Scan(&got.follow, &review, &got.versions); err != nil {
			t.Fatal(err)
		}
		if got != l.want || review == "" {
			t.Errorf("%s %s: %+v (review %q), want %+v", l.source, l.settings, got, review, l.want)
		}
	}
	var (
		fingerprint *string
		failures    int
		retry       *time.Time
	)
	if err := pool.QueryRow(ctx, `SELECT fingerprint, failures, retry_at FROM mirror_sync WHERE league_id = 'lg_01k7m2xq8rfv3c9a4t6wbn5hd1'`).
		Scan(&fingerprint, &failures, &retry); err != nil || fingerprint != nil || failures != 0 || retry != nil {
		t.Errorf("sync record = %v %d %v %v", fingerprint, failures, retry, err)
	}
	// Every imported league follows from now: FPL's moves from before (the
	// last days', which members saw on FPL) are not announced.
	for id, l := range leagues {
		var since *time.Time
		err := pool.QueryRow(ctx, `SELECT follow_since FROM mirror_sync WHERE league_id = $1`, id).Scan(&since)
		if imported := l.source == "fpl_import"; imported && (err != nil || since == nil || time.Since(*since) > time.Minute) ||
			!imported && !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: follow since %v %v", l.source, since, err)
		}
	}
}

func ptr[T any](v T) *T { return &v }

// Migration 27 forgets history fetches that saved no seasons (FPL Draft
// has no history_past), so the job fetches those players again; a fetch
// with seasons is kept. Down changes nothing.
func TestMigrationForgetsEmptyHistoryFetches(t *testing.T) {
	pool, url := storetest.NewWithURL(t)
	ctx := context.Background()
	if err := store.MigrateDown(ctx, url, 25); err != nil {
		t.Fatal(err)
	}
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustExec(`INSERT INTO player_history_fetches (code, fetched_at) VALUES ('154561', now()), ('56979', now()), ('9000068', now())`)
	mustExec(`INSERT INTO player_seasons (code, season, total_points, fetched_at) VALUES ('154561', '2025/26', 162, now())`)
	fetched := func() string {
		t.Helper()
		var codes []string
		if err := pool.QueryRow(ctx, `SELECT coalesce(array_agg(code ORDER BY code), '{}') FROM player_history_fetches`).Scan(&codes); err != nil {
			t.Fatal(err)
		}
		return strings.Join(codes, ",")
	}
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	if got := fetched(); got != "154561" {
		t.Fatalf("fetches after migration: %s, want 154561", got)
	}
	var seasons int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM player_seasons`).Scan(&seasons); err != nil || seasons != 1 {
		t.Fatalf("player_seasons rows %d, %v", seasons, err)
	}
	if err := store.MigrateDown(ctx, url, 25); err != nil {
		t.Fatal(err)
	}
	if got := fetched(); got != "154561" {
		t.Fatalf("fetches after down: %s, want 154561", got)
	}
}

// Migration 30 stores snapshots once per kind, gameweek, ref and payload:
// existing duplicates (an A, B, A flip stored A twice) keep their earliest
// row, the later copies become sightings in stat_snapshot_seen, and a
// final copy makes the kept row final. Nothing else is touched. No index
// refuses a duplicate, so the previous image's plain INSERT still works
// after a rollback; down turns the sightings back into rows, so the
// timeline survives a round trip.
func TestMigrationDedupesSnapshots(t *testing.T) {
	pool, url := storetest.NewWithURL(t)
	ctx := context.Background()
	if err := store.MigrateDown(ctx, url, 29); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	ins := func(kind string, gw *int, min int, payload string, final bool) {
		t.Helper()
		if _, err := pool.Exec(ctx,
			`INSERT INTO stat_snapshots (kind, gameweek, fetched_at, payload_sha256, payload, final)
			 VALUES ($1, $2, $3, md5($4), $4::jsonb, $5)`, kind, gw, t0.Add(time.Duration(min)*time.Minute), payload, final); err != nil {
			t.Fatal(err)
		}
	}
	ins("live", ptr(3), 0, `{"a":1}`, false)
	ins("live", ptr(3), 1, `{"b":1}`, false)
	ins("live", ptr(3), 2, `{"a":1}`, false)
	ins("live", ptr(3), 3, `{"b":1}`, false)
	ins("live", ptr(3), 4, `{"a":1}`, true)
	ins("live", ptr(4), 0, `{"a":1}`, false) // another gameweek: not a duplicate
	ins("bootstrap", nil, 0, `{"x":1}`, false)
	ins("bootstrap", nil, 5, `{"x":1}`, false)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	type row struct {
		kind  string
		gw    int
		min   int
		final bool
		seen  string
	}
	snapshots := func() []row {
		t.Helper()
		rows, err := pool.Query(ctx,
			`SELECT s.kind, coalesce(s.gameweek, 0), extract(epoch FROM s.fetched_at - $1)::int / 60, s.final,
			        coalesce((SELECT string_agg((extract(epoch FROM v.fetched_at - $1)::int / 60)::text, ',' ORDER BY v.fetched_at)
			                  FROM stat_snapshot_seen v WHERE v.snapshot_id = s.id), '')
			 FROM stat_snapshots s ORDER BY s.kind, s.gameweek, s.fetched_at`, t0)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
			var x row
			return x, r.Scan(&x.kind, &x.gw, &x.min, &x.final, &x.seen)
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := []row{
		{"bootstrap", 0, 0, false, "5"},
		{"live", 3, 0, true, "2,4"},
		{"live", 3, 1, false, "3"},
		{"live", 4, 0, false, ""},
	}
	if got := snapshots(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after migration:\n got %v\nwant %v", got, want)
	}
	// The previous image's writer (a plain INSERT, deduplicated against
	// the latest row only) stores a copy after a rollback.
	if _, err := pool.Exec(ctx, `INSERT INTO stat_snapshots (kind, gameweek, fetched_at, payload_sha256, payload)
		SELECT kind, gameweek, $1, payload_sha256, payload FROM stat_snapshots WHERE kind = 'bootstrap'`,
		t0.Add(10*time.Minute)); err != nil {
		t.Fatalf("old writer's duplicate insert: %v", err)
	}
	if err := store.MigrateDown(ctx, url, 29); err != nil {
		t.Fatal(err)
	}
	// Down: every observation is a row again, in time order.
	var timeline string
	if err := pool.QueryRow(ctx,
		`SELECT string_agg(kind || coalesce(gameweek, 0) || '@' || (extract(epoch FROM fetched_at - $1)::int / 60) || '=' || payload::text,
		                   ' ' ORDER BY kind, gameweek, fetched_at)
		 FROM stat_snapshots`, t0).Scan(&timeline); err != nil {
		t.Fatal(err)
	}
	wantDown := `bootstrap0@0={"x": 1} bootstrap0@5={"x": 1} bootstrap0@10={"x": 1} ` +
		`live3@0={"a": 1} live3@1={"b": 1} live3@2={"a": 1} live3@3={"b": 1} live3@4={"a": 1} live4@0={"a": 1}`
	if timeline != wantDown {
		t.Fatalf("after down:\n got %s\nwant %s", timeline, wantDown)
	}
	// Up again: the same rows and sightings, the old writer's copy too.
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	want[0].seen = "5,10"
	if got := snapshots(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after down and up:\n got %v\nwant %v", got, want)
	}
}
