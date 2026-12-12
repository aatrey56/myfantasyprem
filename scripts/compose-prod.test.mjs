// Checks deploy/compose.prod.yml against the Go commands it runs. Run with
// `npm run test:scripts`.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const compose = readFileSync('deploy/compose.prod.yml', 'utf8');

/** A service's `environment:` as {NAME: value text}, read from the file's layout. */
function environment(service) {
  const lines = compose.split('\n');
  const start = lines.indexOf(`  ${service}:`);
  assert.notEqual(start, -1, `no service ${service}`);
  const env = {};
  let inEnv = false;
  for (const line of lines.slice(start + 1)) {
    if (/^ {0,2}\S/.test(line)) break; // the next service or top-level key
    if (/^ {4}\S/.test(line)) inEnv = line === '    environment:';
    const m = inEnv && line.match(/^ {6}([A-Z0-9_]+): (.*?)(\s+#.*)?$/);
    if (m) env[m[1]] = m[2];
  }
  return env;
}

// The admin tool reads FPL like the API (fetch-history, backfill,
// shadow-check): with the API's POLLER_SOURCE=demo it must not call FPL.
test('the admin service gets every variable cmd/admin reads, as the API has it', () => {
  const src = readFileSync('server/cmd/admin/main.go', 'utf8');
  const reads = [...new Set([...src.matchAll(/getenv\("([A-Z0-9_]+)"\)/g)].map((m) => m[1]))];
  assert.ok(reads.includes('POLLER_SOURCE'), `cmd/admin reads ${reads}`);
  const admin = environment('admin');
  const api = environment('api');
  for (const name of reads) {
    assert.ok(name in admin, `admin lacks ${name}`);
    if (name in api) assert.equal(admin[name], api[name], `${name} differs from the API's`);
  }
});

test('the API passes the FPL endpoints through', () => {
  const api = environment('api');
  for (const name of ['POLLER_SOURCE', 'FPL_BASE_URL', 'FPL_CLASSIC_BASE_URL', 'FPL_USER_AGENT']) {
    assert.ok(name in api, `api lacks ${name}`);
  }
});

test('the backup service passes the local retention count and the S3 settings', () => {
  const backup = environment('backup');
  assert.equal(backup.BACKUP_LOCAL_KEEP, '${BACKUP_LOCAL_KEEP:-7}');
  for (const name of [
    'BACKUP_S3_ACCESS_KEY_ID',
    'BACKUP_S3_BUCKET',
    'BACKUP_S3_ENDPOINT',
    'BACKUP_S3_SECRET_ACCESS_KEY',
  ]) {
    assert.match(backup[name] ?? '', /:-}$/, `${name} must default to empty (local-only backups)`);
  }
});

// The web bundle is several MB of JS: Caddy must compress it (and the HTML,
// CSS and API JSON) for every route, so `encode` sits at the site level,
// before any handle.
test('Caddy compresses every response with zstd and gzip', () => {
  const caddy = readFileSync('deploy/caddy/Caddyfile', 'utf8');
  const site = caddy.slice(caddy.indexOf('{$DOMAIN} {'));
  const encode = site.search(/^\tencode zstd gzip$/m);
  assert.notEqual(encode, -1, 'no site-level `encode zstd gzip`');
  assert.ok(encode < site.indexOf('\thandle'), '`encode` must come before the handles');
});
