-- Players' previous seasons were read from FPL Draft, whose element-summary
-- has no history_past, so every player fetched then was recorded with no
-- seasons (player_history_fetches without player_seasons rows) and the
-- history job skips them until next season. They are now read from classic
-- FPL. Forgetting those fetches makes the job (on the API's start and
-- hourly) fetch them again; a player with genuinely no past seasons is
-- fetched once more, which is harmless.

-- +goose Up
DELETE FROM player_history_fetches f
WHERE NOT EXISTS (SELECT 1 FROM player_seasons s WHERE s.code = f.code);

-- +goose Down
-- Nothing to undo: the forgotten fetches are redone by the job.
SELECT 1;
