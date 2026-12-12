// Runs deploy/updates-sync.sh on temp folders, and deploy.sh (a copy, so its
// .release files stay in the sandbox) with a stub docker: `deploy.sh updates`
// runs the sync script on the host in place of busybox; `deploy`/`build`
// check NO_PULL and BUILD_SRC. Run with `npm run test:scripts`.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { test } from 'node:test';

const sync = resolve('deploy/updates-sync.sh');
const owner = `${process.getuid()}:${process.getgid()}`;
const id = (n) => `0000000${n}-0000-4000-8000-000000000000`;

/** An update folder as updates:publish writes it, created on day n of October. */
function addUpdate(dir, runtime, n) {
  const out = join(dir, runtime, id(n));
  mkdirSync(join(out, '_expo'), { recursive: true });
  writeFileSync(join(out, '_expo/bundle.hbc'), `bundle ${n}`);
  writeFileSync(
    join(out, 'update.json'),
    JSON.stringify(
      {
        id: id(n),
        createdAt: new Date(Date.UTC(2026, 9, n)).toISOString(),
        runtimeVersion: runtime,
      },
      null,
      2,
    ),
  );
}

const ls = (d) => (existsSync(d) ? readdirSync(d).sort() : []);

test('updates-sync copies new updates, keeps existing ones and prunes to the newest KEEP', () => {
  const root = mkdtempSync(join(tmpdir(), 'updates-sync-'));
  const src = join(root, 'src');
  const dest = join(root, 'dest');
  for (const n of [1, 2, 3]) addUpdate(dest, 'r1', n);
  addUpdate(dest, 'r0', 1);
  writeFileSync(join(dest, 'r1', id(3), 'marker'), 'old copy');
  addUpdate(src, 'r1', 3); // already there: left alone
  addUpdate(src, 'r1', 4);
  addUpdate(src, 'r2', 5); // a new runtime version
  mkdirSync(join(src, 'r1', 'not-an-id'));
  mkdirSync(join(src, '..bad'));

  const r = spawnSync('sh', [sync, src, dest, owner, '2'], { encoding: 'utf8' });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /added r1\/00000004/);
  assert.match(r.stdout, /kept r1\/00000003.*already there/);
  assert.match(r.stdout, /removed r1\/00000001/);
  assert.match(r.stdout, /removed r1\/00000002/);
  assert.match(r.stdout, /2 update\(s\) added/);
  assert.deepEqual(ls(join(dest, 'r1')), [id(3), id(4)]);
  assert.equal(readFileSync(join(dest, 'r1', id(3), 'marker'), 'utf8'), 'old copy');
  assert.deepEqual(ls(join(dest, 'r2')), [id(5)]);
  assert.deepEqual(ls(join(dest, 'r0')), [id(1)]); // not in this publish: untouched
  assert.ok(!existsSync(join(dest, '..bad')));
  const bundle = join(dest, 'r1', id(4), '_expo/bundle.hbc');
  assert.equal(readFileSync(bundle, 'utf8'), 'bundle 4');
  assert.equal(statSync(bundle).mode & 0o004, 0o004, 'readable by others');
});

test('updates-sync keeps 5 by default and refuses KEEP 0', () => {
  const root = mkdtempSync(join(tmpdir(), 'updates-sync-'));
  const src = join(root, 'src');
  const dest = join(root, 'dest');
  for (const n of [1, 2, 3, 4, 5, 6]) addUpdate(src, 'r1', n);
  const r = spawnSync('sh', [sync, src, dest, owner], { encoding: 'utf8' });
  assert.equal(r.status, 0, r.stderr);
  assert.deepEqual(
    ls(join(dest, 'r1')),
    [2, 3, 4, 5, 6].map((n) => id(n)),
  );
  assert.notEqual(spawnSync('sh', [sync, src, dest, owner, '0']).status, 0);
});

/**
 * deploy.sh with a stub docker: `compose ps -q api` answers a container
 * (unless NO_API), `inspect` its health (healthy), image (RUNNING_IMAGE) or
 * updates volume, `image inspect` finds the images listed in IMAGES, and
 * `run` executes the mounted sync script on the host, with the volume as a
 * folder.
 */
function deploySandbox(env = '') {
  const root = mkdtempSync(join(tmpdir(), 'deploy-updates-'));
  const bin = join(root, 'bin');
  const volume = join(root, 'volume');
  mkdirSync(bin);
  mkdirSync(volume);
  mkdirSync(join(root, 'deploy/caddy'), { recursive: true });
  writeFileSync(join(root, 'deploy/caddy/Caddyfile'), '');
  for (const f of ['deploy.sh', 'updates-sync.sh']) {
    copyFileSync(resolve('deploy', f), join(root, 'deploy', f));
  }
  writeFileSync(join(root, '.env'), `WEB_ROOT=${join(root, 'web')}\n${env}`);
  writeFileSync(
    join(bin, 'docker'),
    `#!/usr/bin/env node
const { appendFileSync } = require('node:fs');
const { execFileSync } = require('node:child_process');
const args = process.argv.slice(2);
appendFileSync(process.env.LOG, 'docker ' + args.join(' ') + '\\n');
if (args[0] === 'compose') {
  if (args.includes('ps') && !process.env.NO_API) console.log('cid123');
} else if (args[0] === 'inspect') {
  const f = args[2] ?? '';
  if (f.includes('Health')) console.log('healthy');
  else if (f.includes('Config.Image')) console.log(process.env.RUNNING_IMAGE);
  else console.log('deploy_updates');
} else if (args[0] === 'image' && args[1] === 'inspect') {
  if (!(process.env.IMAGES ?? '').split(' ').includes(args[2])) process.exit(1);
} else if (args[0] === 'run') {
  const mounts = {};
  for (let i = 0; i < args.length; i++) {
    if (args[i] === '-v') {
      const [from, to] = args[++i].split(':');
      mounts[to] = from === 'deploy_updates' ? process.env.VOLUME : from;
    }
  }
  const cmd = args.slice(args.indexOf('sh') + 1).map((a) => mounts[a] ?? a);
  cmd[3] = process.getuid() + ':' + process.getgid(); // not root here
  execFileSync('sh', cmd, { stdio: 'inherit' });
}
`,
  );
  chmodSync(join(bin, 'docker'), 0o755);
  const run = (args, extra = {}) =>
    spawnSync(join(root, 'deploy/deploy.sh'), args, {
      encoding: 'utf8',
      env: {
        PATH: `${bin}:${process.env.PATH}`,
        ENV_FILE: join(root, '.env'),
        LOG: join(root, 'calls.log'),
        VOLUME: volume,
        ...extra,
      },
    });
  const calls = () =>
    existsSync(join(root, 'calls.log')) ? readFileSync(join(root, 'calls.log'), 'utf8') : '';
  return { root, volume, run, calls };
}

test('deploy.sh updates copies into the api updates volume through a throwaway container', () => {
  const sb = deploySandbox('UPDATES_DIR=/var/lib/mfp/updates\n');
  const src = join(sb.root, 'updates-upload');
  addUpdate(src, 'rt-1', 1);
  const r = sb.run(['updates', src]);
  assert.equal(r.status, 0, r.stderr);
  assert.doesNotMatch(r.stderr, /warning/);
  const calls = sb.calls();
  assert.match(calls, /^docker compose .* ps -q api$/m);
  assert.match(calls, /^docker inspect -f .*\/var\/lib\/mfp\/updates.* cid123$/m);
  assert.match(
    calls,
    new RegExp(
      `^docker run --rm --network none -v deploy_updates:/updates -v ${src}:/src:ro -v \\S+/deploy/updates-sync\\.sh:/updates-sync\\.sh:ro busybox:\\S+ sh /updates-sync\\.sh /src /updates 65532:65532 5$`,
      'm',
    ),
  );
  assert.deepEqual(ls(join(sb.volume, 'rt-1')), [id(1)]);
});

test('deploy.sh updates warns when the API does not serve updates, and checks its input', () => {
  const sb = deploySandbox();
  const src = join(sb.root, 'updates-upload');
  addUpdate(src, 'rt-1', 1);
  const r = sb.run(['updates', src]);
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stderr, /warning: UPDATES_DIR is empty/);

  assert.match(sb.run(['updates']).stderr, /usage: deploy.sh updates DIR/);
  const empty = join(sb.root, 'empty');
  mkdirSync(empty);
  assert.match(sb.run(['updates', empty]).stderr, /has no <runtime version>\/<update id>/);
  const noApi = sb.run(['updates', src], { NO_API: '1' });
  assert.notEqual(noApi.status, 0);
  assert.match(noApi.stderr, /the api is not running/);
});

test('deploy.sh deploy with NO_PULL=1 uses the local registry-named image and never pulls', () => {
  const sb = deploySandbox('API_IMAGE=ghcr.io/o/mfp-api\n');
  const image = 'ghcr.io/o/mfp-api:v9';
  const ok = sb.run(['deploy', 'v9'], {
    NO_PULL: '1',
    SKIP_BACKUP: '1',
    IMAGES: image,
    RUNNING_IMAGE: image,
  });
  assert.equal(ok.status, 0, ok.stderr);
  assert.doesNotMatch(sb.calls(), / pull/);
  assert.match(sb.calls(), /^docker image inspect ghcr\.io\/o\/mfp-api:v9$/m);
  assert.equal(readFileSync(join(sb.root, 'deploy/.release'), 'utf8'), 'v9\n');

  const missing = deploySandbox('API_IMAGE=ghcr.io/o/mfp-api\n');
  const r = missing.run(['deploy', 'v9'], { NO_PULL: '1', SKIP_BACKUP: '1' });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /local image ghcr\.io\/o\/mfp-api:v9 not found/);
  assert.doesNotMatch(missing.calls(), /pull|migrate|up -d/);

  // Without NO_PULL a registry image is pulled, as before.
  const pulled = deploySandbox('API_IMAGE=ghcr.io/o/mfp-api\n');
  pulled.run(['deploy', 'v9'], { SKIP_BACKUP: '1', RUNNING_IMAGE: image });
  assert.match(pulled.calls(), /^docker compose .* pull api$/m);
});

test('deploy.sh build builds BUILD_SRC/server when set', () => {
  const sb = deploySandbox('API_IMAGE=mfp-api\n');
  const src = join(sb.root, 'export');
  mkdirSync(join(src, 'server'), { recursive: true });
  const r = sb.run(['build', 'v9'], { BUILD_SRC: src });
  assert.equal(r.status, 0, r.stderr);
  assert.match(
    sb.calls(),
    new RegExp(`^docker build --build-arg VERSION=v9 -t mfp-api:v9 ${src}/server$`, 'm'),
  );
  const bad = sb.run(['build', 'v9'], { BUILD_SRC: join(sb.root, 'nope') });
  assert.notEqual(bad.status, 0);
  assert.match(bad.stderr, /nope\/server is missing/);
});
