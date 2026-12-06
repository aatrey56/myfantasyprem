-- Imported FPL Draft leagues follow FPL Draft (ADR 0018): moves are made
-- on FPL Draft and automatic re-syncs, planned from the FPL calendar,
-- mirror them here. Follow mode is a league setting (`followFpl` in the
-- settings document), on by default for an imported league; each imported
-- league gets a new settings version with it on. Native leagues are not
-- touched.
--
-- Open trades and pending claims made here before this migration are not
-- changed now: the server refuses new moves at once, and the league's first
-- automatic re-sync (within about three hours) cancels them like a
-- commissioner's re-sync does, with its notice.
--
-- mirror_sync keeps what the automatic re-syncs need: the fingerprint of
-- FPL's league at the last re-sync (an unchanged league is not re-synced
-- again), the automatic re-syncs that failed in a row, when the next
-- retry is due, and since when the league follows FPL Draft: FPL's moves
-- from before are not announced, so the first re-syncs after this deploy do
-- not tell members about the last days' moves they saw on FPL. Every
-- imported league starts following now.

-- +goose Up
INSERT INTO league_settings (league_id, version, settings)
SELECT s.league_id, s.version + 1, s.settings || jsonb_build_object('followFpl', true)
FROM (
    SELECT DISTINCT ON (league_id) league_id, version, settings
    FROM league_settings
    ORDER BY league_id, version DESC
) s
JOIN leagues l ON l.id = s.league_id
WHERE l.source = 'fpl_import'
  AND coalesce((s.settings ->> 'followFpl')::boolean, false) = false;

ALTER TABLE mirror_sync
    ADD COLUMN fingerprint  text NULL,
    ADD COLUMN failures     int NOT NULL DEFAULT 0 CHECK (failures >= 0),
    ADD COLUMN retry_at     timestamptz NULL,
    ADD COLUMN follow_since timestamptz NULL;

INSERT INTO mirror_sync (league_id, follow_since)
SELECT id, now() FROM leagues WHERE source = 'fpl_import'
ON CONFLICT (league_id) DO UPDATE SET follow_since = EXCLUDED.follow_since;

-- +goose Down
-- The earlier settings versions are kept; the newest one keeps followFpl,
-- which an older server ignores.
ALTER TABLE mirror_sync
    DROP COLUMN fingerprint,
    DROP COLUMN failures,
    DROP COLUMN retry_at,
    DROP COLUMN follow_since;
