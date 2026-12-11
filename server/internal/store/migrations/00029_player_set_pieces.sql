-- Each player's place in the club's set-piece orders (1 = first choice),
-- from classic FPL's bootstrap; NULL when not on that list.

-- +goose Up
ALTER TABLE players
    ADD COLUMN penalties_order smallint NULL CHECK (penalties_order >= 1),
    ADD COLUMN corners_order   smallint NULL CHECK (corners_order >= 1),
    ADD COLUMN direct_fk_order smallint NULL CHECK (direct_fk_order >= 1);

-- +goose Down
ALTER TABLE players DROP COLUMN direct_fk_order, DROP COLUMN corners_order, DROP COLUMN penalties_order;
