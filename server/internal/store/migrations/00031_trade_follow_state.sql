-- A trade made and executed here while its league follows FPL Draft, with
-- trades in the app on (docs/adr/0019): executed_in_app, then what a sync
-- found (confirmed_in_fpl or undone_by_sync). NULL for every other trade.
-- confirmed_by is the trade imported from FPL Draft that confirmed it (its
-- twin, listed and announced once); follow_notified the verdict whose
-- notice went out (a later sync sends one that has not).
--
-- A re-sync keeps these trades (and their feed entries) instead of
-- dropping the moves made here. Rollback-safe: an older API image ignores
-- the columns; its re-syncs drop those trades like any other local move.

-- +goose Up
ALTER TABLE trades ADD COLUMN follow_state text NULL;
ALTER TABLE trades ADD COLUMN confirmed_by text NULL;
ALTER TABLE trades ADD COLUMN follow_notified text NULL;

-- +goose Down
ALTER TABLE trades DROP COLUMN IF EXISTS follow_notified;
ALTER TABLE trades DROP COLUMN IF EXISTS confirmed_by;
ALTER TABLE trades DROP COLUMN IF EXISTS follow_state;
