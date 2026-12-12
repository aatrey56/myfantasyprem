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
--
-- Rollback-safe: uniqueness is not enforced by an index. The writer
-- (stats.saveSnapshot) dedupes under an advisory lock per kind, gameweek
-- and ref, so an older API image (plain INSERT, dedupe against the latest
-- row only) still writes after `deploy.sh rollback`; the duplicates it may
-- adds are harmless: the newer writer, back in service, finds a payload by
-- its earliest copy and records sightings from there.

-- +goose Up
-- ADD COLUMN takes an ACCESS EXCLUSIVE lock, held until this migration
-- commits: reads and writes of stat_snapshots wait briefly (the dedupe
-- below reads the hash columns only). Taken up front so the lock is not
-- upgraded midway.
LOCK TABLE stat_snapshots IN ACCESS EXCLUSIVE MODE;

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

-- Existing duplicates (A, B, A flips stored A twice): keep the earliest
-- row, record the others as sightings, carry their final flag over, then
-- delete them. Reads only the hash columns, never the payloads.
CREATE TEMP TABLE snapshot_dupes ON COMMIT DROP AS
SELECT id, keep_id, kind, gameweek, ref, fetched_at, final
FROM (SELECT id, kind, gameweek, ref, fetched_at, final,
             first_value(id) OVER (PARTITION BY kind, coalesce(gameweek, 0), ref, payload_sha256
                                   ORDER BY fetched_at, id) AS keep_id
      FROM stat_snapshots) s
WHERE id <> keep_id;

INSERT INTO stat_snapshot_seen (snapshot_id, kind, gameweek, ref, fetched_at)
SELECT keep_id, kind, gameweek, ref, fetched_at FROM snapshot_dupes
ON CONFLICT DO NOTHING;

UPDATE stat_snapshots s SET final = true
WHERE NOT s.final AND s.id IN (SELECT keep_id FROM snapshot_dupes WHERE final);

DELETE FROM stat_snapshots WHERE id IN (SELECT id FROM snapshot_dupes);

-- Hashes only: small next to the jsonb, quick to build. Not unique (see
-- above): the writer's lookup of an earlier copy.
CREATE INDEX stat_snapshots_payload_idx
    ON stat_snapshots (kind, coalesce(gameweek, 0), ref, payload_sha256);
CREATE INDEX stat_snapshots_ref_idx ON stat_snapshots (kind, coalesce(gameweek, 0), ref, fetched_at DESC);
DROP INDEX stat_snapshots_kind_idx;

-- +goose Down
-- Sightings become rows again (a copy of the payload per sighting, at its
-- time, oldest first so ids follow time), as the older writer stored them:
-- the A, B, A timeline survives the drop.
INSERT INTO stat_snapshots (kind, gameweek, ref, fetched_at, payload_sha256, payload, final)
SELECT s.kind, s.gameweek, s.ref, v.fetched_at, s.payload_sha256, s.payload, s.final
FROM stat_snapshot_seen v JOIN stat_snapshots s ON s.id = v.snapshot_id
ORDER BY v.fetched_at, v.snapshot_id;
CREATE INDEX stat_snapshots_kind_idx ON stat_snapshots (kind, gameweek, fetched_at DESC);
DROP INDEX stat_snapshots_ref_idx;
DROP INDEX stat_snapshots_payload_idx;
DROP TABLE stat_snapshot_seen;
ALTER TABLE stat_snapshots DROP COLUMN ref;
