-- A trade made and executed here while its league follows FPL Draft, with
-- trades in the app on (docs/adr/0019): executed_in_app, then what a sync
-- found (confirmed_in_fpl or undone_by_sync). NULL for every other trade.
--
-- A re-sync keeps these trades (and their feed entries) instead of
-- dropping the moves made here. Rollback-safe: an older API image ignores
-- the column; its re-syncs drop those trades like any other local move.

-- +goose Up
ALTER TABLE trades ADD COLUMN follow_state text NULL;

-- +goose Down
ALTER TABLE trades DROP COLUMN IF EXISTS follow_state;
