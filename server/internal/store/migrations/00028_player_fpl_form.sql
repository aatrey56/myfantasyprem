-- FPL's own form for each player (bootstrap elements[].form: points per
-- match over the last 30 days), stored on every season sync so the player
-- list shows the value the official app shows. Null until the next sync,
-- and for sources without one (demo data); the server then computes the
-- same rule from the scored matches (statuspage.Form).

-- +goose Up
ALTER TABLE players ADD COLUMN fpl_form double precision;

-- +goose Down
ALTER TABLE players DROP COLUMN fpl_form;
