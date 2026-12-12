// Runs deploy/backup/backup.sh and restore.sh against a temp directory with
// stubbed pg_dump / pg_restore / psql / rclone / wget on PATH. Run with
// `npm run test:scripts`.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  utimesSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { test } from 'node:test';

const lib = resolve('deploy/backup/lib.sh');

/** A sandbox: stub tools on PATH that log their calls to calls.log. */
function sandbox({ tables = '3' } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'backup-test-'));
  const bin = join(root, 'bin');
  const local = join(root, 'backups');
  mkdirSync(bin);
  mkdirSync(local);
  const stub = (name, body) => {
    writeFileSync(join(bin, name), `#!/bin/sh\necho "${name} $*" >>"${root}/calls.log"\n${body}\n`);
    chmodSync(join(bin, name), 0o755);
  };
  stub('psql', `echo ${tables}`);
  stub(
    'pg_dump',
    'while [ $# -gt 0 ]; do [ "$1" = --file ] && f=$2; shift; done; echo "PGDMP fake dump" >"$f"',
  );
  stub('pg_restore', 'echo "; Data for Name: users; TABLE DATA public users"');
  stub(
    'sha256sum',
    'if [ -x /usr/bin/sha256sum ]; then exec /usr/bin/sha256sum "$@"; fi; exec shasum -a 256 "$@"',
  );
  stub('wget', 'true');
  stub('rclone', 'true');
  const run = (script, args = [], env = {}) =>
    spawnSync('sh', [resolve(`deploy/backup/${script}`), ...args], {
      encoding: 'utf8',
      env: {
        PATH: `${bin}:${process.env.PATH}`,
        BACKUP_LIB: lib,
        BACKUP_LOCAL_DIR: local,
        PGHOST: 'h',
        PGUSER: 'u',
        PGDATABASE: 'db',
        ...env,
      },
    });
  const calls = () =>
    existsSync(join(root, 'calls.log')) ? readFileSync(join(root, 'calls.log'), 'utf8') : '';
  const dumps = () =>
    readdirSync(local)
      .filter((f) => f.endsWith('.dump'))
      .sort();
  /** n old dumps db-20260101T031500Z.dump .. db-2026010nT031500Z.dump, each with a checksum. */
  const seed = (n) => {
    for (let i = 1; i <= n; i++) {
      const name = `db-202601${String(i).padStart(2, '0')}T031500Z.dump`;
      writeFileSync(join(local, name), 'old');
      writeFileSync(join(local, `${name}.sha256`), 'x');
    }
  };
  return { root, local, run, calls, dumps, seed };
}

const S3 = {
  BACKUP_S3_ENDPOINT: 'http://minio',
  BACKUP_S3_ACCESS_KEY_ID: 'k',
  BACKUP_S3_SECRET_ACCESS_KEY: 's',
  BACKUP_S3_BUCKET: 'b',
};

test('local-only: dumps, verifies, writes the checksum, never uploads, pings the heartbeat', () => {
  const sb = sandbox();
  const r = sb.run('backup.sh', [], { BACKUP_HEARTBEAT_URL: 'http://hc/x' });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stderr, /off-site upload skipped: R2 not configured/);
  assert.equal(sb.dumps().length, 1);
  assert.equal(r.stdout.trim(), sb.dumps()[0]);
  assert.ok(existsSync(join(sb.local, `${sb.dumps()[0]}.sha256`)));
  assert.match(sb.calls(), /pg_restore --list/);
  assert.match(sb.calls(), /pg_dump --format=custom --compress=zstd:level=9,long /);
  assert.doesNotMatch(sb.calls(), /rclone/);
  assert.match(sb.calls(), /wget .* http:\/\/hc\/x$/m);
});

test('local-only when no R2 variables are set beyond the example bucket', () => {
  const sb = sandbox();
  const r = sb.run('backup.sh', [], { BACKUP_S3_BUCKET: 'b', BACKUP_S3_ENDPOINT: 'http://minio' });
  assert.equal(r.status, 0, r.stderr);
  assert.doesNotMatch(sb.calls(), /rclone/);
});

test('half an R2 configuration fails instead of quietly staying local', () => {
  for (const missing of ['BACKUP_S3_BUCKET', 'BACKUP_S3_ACCESS_KEY_ID']) {
    const sb = sandbox();
    const r = sb.run('backup.sh', [], { ...S3, [missing]: '' });
    assert.notEqual(r.status, 0, missing);
    assert.match(r.stderr, /half configured/, missing);
    assert.equal(sb.dumps().length, 0, missing);
  }
});

test('keeps the newest 7 dumps by default, the one just written included', () => {
  const sb = sandbox();
  sb.seed(9); // January 1-9, all older than today's stamp
  const r = sb.run('backup.sh');
  assert.equal(r.status, 0, r.stderr);
  const kept = sb.dumps();
  assert.equal(kept.length, 7);
  // the 6 newest seeded dumps (Jan 4-9) and the new one; Jan 1-3 are gone
  assert.deepEqual(
    kept.slice(0, 6),
    [4, 5, 6, 7, 8, 9].map((d) => `db-2026010${d}T031500Z.dump`),
  );
  assert.equal(kept[6], r.stdout.trim());
  for (const d of [1, 2, 3])
    assert.ok(!existsSync(join(sb.local, `db-2026010${d}T031500Z.dump.sha256`)));
  assert.ok(existsSync(join(sb.local, `${kept[6]}.sha256`)));
});

test('BACKUP_LOCAL_KEEP overrides the count, the new dump survives at 1', () => {
  const sb = sandbox();
  sb.seed(3);
  const r = sb.run('backup.sh', [], { BACKUP_LOCAL_KEEP: '1' });
  assert.equal(r.status, 0, r.stderr);
  assert.deepEqual(sb.dumps(), [r.stdout.trim()]);
});

test('tagged dumps are kept separately: a deploy burst cannot push out nightly dumps', () => {
  const sb = sandbox();
  sb.seed(2); // Jan 1-2 nightly
  for (let i = 10; i <= 14; i++)
    writeFileSync(join(sb.local, `db-202601${i}T120000Z-predeploy.dump`), 'old');
  const r = sb.run('backup.sh', [], { BACKUP_LOCAL_KEEP: '2', BACKUP_TAG: 'predeploy' });
  assert.equal(r.status, 0, r.stderr);
  // nightly: both kept (2 of 2); tagged: the new one and Jan 14
  assert.deepEqual(sb.dumps(), [
    'db-20260101T031500Z.dump',
    'db-20260102T031500Z.dump',
    'db-20260114T120000Z-predeploy.dump',
    r.stdout.trim(),
  ]);
});

test('a zero-padded BACKUP_LOCAL_KEEP is decimal, not octal', () => {
  for (const [value, kept] of [
    ['010', 10],
    ['08', 8],
  ]) {
    const sb = sandbox();
    sb.seed(12);
    const r = sb.run('backup.sh', [], { BACKUP_LOCAL_KEEP: value });
    assert.equal(r.status, 0, r.stderr);
    assert.equal(sb.dumps().length, kept, value);
  }
});

test('a failed dump leaves no partial file; old partials and orphan checksums are swept', () => {
  const sb = sandbox();
  const failing = sandbox();
  writeFileSync(join(failing.root, 'bin', 'pg_restore'), '#!/bin/sh\nexit 1\n');
  const r1 = failing.run('backup.sh');
  assert.notEqual(r1.status, 0);
  assert.deepEqual(readdirSync(failing.local), []);

  const old = join(sb.local, 'db-20260101T031500Z.dump.partial');
  writeFileSync(old, 'partial');
  const past = new Date(Date.now() - 3 * 86400_000);
  utimesSync(old, past, past);
  writeFileSync(join(sb.local, 'db-20260102T031500Z.dump.sha256'), 'orphan');
  const r2 = sb.run('backup.sh');
  assert.equal(r2.status, 0, r2.stderr);
  assert.ok(!existsSync(old));
  assert.ok(!existsSync(join(sb.local, 'db-20260102T031500Z.dump.sha256')));
  assert.ok(existsSync(join(sb.local, `${r2.stdout.trim()}.sha256`)));
});

test('an invalid BACKUP_LOCAL_KEEP falls back to 7', () => {
  const sb = sandbox();
  sb.seed(9);
  const r = sb.run('backup.sh', [], { BACKUP_LOCAL_KEEP: 'lots' });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stderr, /using 7/);
  assert.equal(sb.dumps().length, 7);
});

test('an empty database is skipped without a dump', () => {
  const sb = sandbox({ tables: '0' });
  const r = sb.run('backup.sh');
  assert.equal(r.status, 0, r.stderr);
  assert.equal(sb.dumps().length, 0);
});

test('with S3 set it uploads the dump and its checksum', () => {
  const sb = sandbox();
  const r = sb.run('backup.sh', [], S3);
  // The rclone stub lists nothing, so the remote size check fails the run;
  // the uploads before it are what this checks.
  assert.doesNotMatch(r.stderr, /off-site upload skipped/);
  assert.match(
    sb.calls(),
    /rclone copyto --s3-no-check-bucket \S+\.dump remote:b\/postgres\/db-\S+\.dump$/m,
  );
  assert.match(
    sb.calls(),
    /rclone copyto --s3-no-check-bucket \S+\.dump\.sha256 remote:b\/postgres\/db-\S+\.dump\.sha256$/m,
  );
});

test('restore.sh lists and restores from the local volume without S3', () => {
  const sb = sandbox();
  sb.run('backup.sh');
  const name = sb.dumps()[0];
  const list = sb.run('restore.sh', ['--list']);
  assert.equal(list.status, 0, list.stderr);
  assert.equal(list.stdout.trim(), name);
  const r = sb.run('restore.sh', ['latest']);
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stderr, new RegExp(`restoring ${name} into db_restore`));
  assert.doesNotMatch(sb.calls(), /rclone/);
  assert.notEqual(sb.run('restore.sh', ['db-nope.dump']).status, 0);
});

test('restore.sh --replace still needs RESTORE_CONFIRM=yes in local-only mode', () => {
  const sb = sandbox();
  sb.run('backup.sh');
  const r = sb.run('restore.sh', ['latest', '--replace']);
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /refusing --replace without RESTORE_CONFIRM=yes/);
  assert.doesNotMatch(sb.calls(), /RENAME/);
});
