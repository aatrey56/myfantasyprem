-- Collected FPL data is kept forever (the prune job is off unless
-- SNAPSHOTS_KEEP is set) and stored once: a payload is deduplicated against
-- every earlier snapshot of its kind, gameweek and ref, not just the latest.
--
-- ref keys payloads that are neither global nor per gameweek: an FPL Draft
-- league id, a player's element id. '' for the rest.
--
-- A payload seen again after a different one (A, B, A) keeps its first row;
-- stat_snapshot_seen records each later sighting, so the timeline is the
-- union of stat_snapshots.fetched_at and stat_snapshot_seen.fetched_at.
-- Identical consecutive fetches record nothing, as before.

-- +goose Up
-- Old API instances may still be writing during a rolling deploy: block
-- their inserts (reads go on) until the unique index exists.
LOCK TABLE stat_snapshots IN SHARE ROW EXCLUSIVE MODE;

-- A constant default: a catalogue change, no table rewrite.
ALTER TABLE stat_snapshots ADD COLUMN ref text NOT NULL DEFAULT '';

CREATE TABLE stat_snapshot_seen (
    snapshot_id bigint NOT NULL REFERENCES stat_snapshots (id) ON DELETE CASCADE,
    kind        text NOT NULL,
    gameweek    int NULL,
    ref         text NOT NULL DEFAULT '',
    fetched_at  timestamptz NOT NULL,
    PRIMARY KEY (snapshot_id, fetched_at)
);
CREATE INDEX stat_snapshot_seen_kind_idx ON stat_snapshot_seen (kind, coalesce(gameweek, 0), ref, fetched_at DESC);

-- Existing duplicates (only A, B, A flips could make them): keep the
-- earliest row, record the others as sightings, carry their final flag
-- over, then delete them. Reads only the hash columns, never the payloads.
CREATE TEMP TABLE snapshot_dupes ON COMMIT DROP AS
SELECT id, keep_id, kind, gameweek, fetched_at, final
FROM (SELECT id, kind, gameweek, fetched_at, final,
             first_value(id) OVER (PARTITION BY kind, coalesce(gameweek, 0), payload_sha256
                                   ORDER BY fetched_at, id) AS keep_id
      FROM stat_snapshots) s
WHERE id <> keep_id;

INSERT INTO stat_snapshot_seen (snapshot_id, kind, gameweek, fetched_at)
SELECT keep_id, kind, gameweek, fetched_at FROM snapshot_dupes
ON CONFLICT DO NOTHING;

UPDATE stat_snapshots s SET final = true
WHERE NOT s.final AND s.id IN (SELECT keep_id FROM snapshot_dupes WHERE final);

DELETE FROM stat_snapshots WHERE id IN (SELECT id FROM snapshot_dupes);

-- Hashes only: small next to the jsonb, quick to build.
CREATE UNIQUE INDEX stat_snapshots_payload_key
    ON stat_snapshots (kind, coalesce(gameweek, 0), ref, payload_sha256);
CREATE INDEX stat_snapshots_ref_idx ON stat_snapshots (kind, coalesce(gameweek, 0), ref, fetched_at DESC);
DROP INDEX stat_snapshots_kind_idx;

-- +goose Down
CREATE INDEX stat_snapshots_kind_idx ON stat_snapshots (kind, gameweek, fetched_at DESC);
DROP INDEX stat_snapshots_ref_idx;
DROP INDEX stat_snapshots_payload_key;
DROP TABLE stat_snapshot_seen;
ALTER TABLE stat_snapshots DROP COLUMN ref;
