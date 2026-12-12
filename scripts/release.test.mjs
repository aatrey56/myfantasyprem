// Runs deploy/release.sh in a throwaway repo (a copy of the script, with a
// local bare "origin") and stubbed ssh / rsync / npm / curl on PATH: no VM,
// no network. Run with `npm run test:scripts`.
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { test } from 'node:test';

const ENTRY = '/_expo/static/js/web/entry-0123abcd.js';
const UPDATE_ID = '0b5c3d2e-1f4a-4b6c-8d7e-9fa0b1c2d3e4';

const SETTINGS = {
  MFP_SSH: 'ubuntu@vm.test',
  MFP_SSH_KEY: '~/.ssh/test_key',
  MFP_API_BASE_URL: 'https://mfp.test',
  MFP_BRANDED_ASSETS: 'true',
};
const OTA = {
  APP_UPDATES_URL: 'https://mfp.test/updates/manifest',
  APP_BUNDLE_ID: 'com.example.mfp',
  APPLE_SIGN_IN: 'false',
  APP_RUNTIME_VERSION: 'rt-2026.12',
};

/**
 * Stub bodies. Each appends one line to calls.log. npm also records the
 * APP_* / EXPO_PUBLIC_* variables it sees and apps/app/.env.local.
 */
const STUBS = {
  ssh: `
for cmd; do :; done # the last argument: the remote command
echo "ssh $cmd" >>"$LOG"
case "$cmd" in *"$FAIL_SSH"*) [ -n "$FAIL_SSH" ] && exit 1 ;; esac
case "$cmd" in
*"cat deploy/.release"*) [ -z "$RUNNING" ] || echo "$RUNNING" ;;
*"deploy.sh web"*) echo "==> web: current -> releases/20261212T090000Z (previous: releases/old)" ;;
esac
exit 0`,
  rsync: `echo "rsync $*" >>"$LOG"`,
  npm: `
echo "npm $*" >>"$LOG"
{
  echo "npm $* :: env: $(env | grep -E '^(APP_|APPLE_|EXPO_PUBLIC_)' | sort | tr '\\n' ' ')"
  if [ -f apps/app/.env.local ]; then echo "  .env.local: $(grep -v '^#' apps/app/.env.local | tr '\\n' ' ')"; else echo "  .env.local: none"; fi
} >>"$NPMLOG"
case " $* " in *" $FAIL_NPM "*) [ -n "$FAIL_NPM" ] && exit 1 ;; esac
case "$2" in
build:web)
  mkdir -p apps/app/dist/_expo/static/js/web
  echo '<script src="${ENTRY}" defer></script>' >apps/app/dist/index.html ;;
updates:publish)
  rt="$(sed -n 's/^APP_RUNTIME_VERSION=//p' apps/app/.env.local)"
  mkdir -p "$5/\${rt:-fingerprint}/${UPDATE_ID}" ;;
esac
exit 0`,
  curl: `
echo "curl $*" >>"$LOG"
out=""
while [ $# -gt 0 ]; do
  case "$1" in -o) out="$2"; shift ;; -w) w=1 ;; esac
  shift
done
if [ "$w" = 1 ]; then printf '%s' "\${HEALTH:-200}"; exit 0; fi
echo "<script src=\\"\${SERVED:-${ENTRY}}\\"></script>" >"$out"`,
};

const git = (cwd, ...args) =>
  execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();

/** A repo with deploy/release.sh, an origin with main, and stub tools. */
function sandbox({ settings = SETTINGS, releaseEnv } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'release-test-'));
  const repo = join(root, 'repo');
  const origin = join(root, 'origin.git');
  const bin = join(root, 'bin');
  const tmp = join(root, 'tmp');
  for (const d of [repo, bin, tmp, join(repo, 'deploy')]) mkdirSync(d, { recursive: true });
  for (const [name, body] of Object.entries(STUBS)) {
    writeFileSync(join(bin, name), `#!/bin/sh\n${body}\n`);
    chmodSync(join(bin, name), 0o755);
  }
  copyFileSync(resolve('deploy/release.sh'), join(repo, 'deploy/release.sh'));
  writeFileSync(join(repo, '.gitignore'), 'deploy/release.env\n');
  git(root, 'init', '-q', '--bare', '-b', 'main', origin);
  git(repo, 'init', '-q', '-b', 'main');
  git(repo, 'config', 'user.email', 't@example.com');
  git(repo, 'config', 'user.name', 'Test');
  git(repo, 'add', '.');
  git(repo, 'commit', '-q', '-m', 'first');
  git(repo, 'remote', 'add', 'origin', origin);
  git(repo, 'push', '-q', 'origin', 'main');
  writeFileSync(
    join(repo, 'deploy/release.env'),
    releaseEnv ??
      Object.entries(settings)
        .map(([k, v]) => `${k}=${v}\n`)
        .join(''),
  );

  const run = (args, env = {}) =>
    spawnSync(join(repo, 'deploy/release.sh'), args, {
      cwd: repo,
      encoding: 'utf8',
      env: {
        PATH: `${bin}:${process.env.PATH}`,
        HOME: root,
        TMPDIR: tmp,
        LOG: join(root, 'calls.log'),
        NPMLOG: join(root, 'npm.log'),
        // Exported in the owner's shell: must not reach any build.
        APP_HTTP_HOSTS: 'leak.example',
        EXPO_PUBLIC_USE_MOCKS: 'true',
        ...env,
      },
    });
  const read = (f) => (existsSync(join(root, f)) ? readFileSync(join(root, f), 'utf8') : '');
  const calls = () => read('calls.log').trim().split('\n').filter(Boolean);
  /** The temp dir and worktree are gone, and git no longer lists the worktree. */
  const assertCleanedUp = () => {
    assert.deepEqual(readdirSync(tmp), []);
    assert.equal(git(repo, 'worktree', 'list', '--porcelain').match(/^worktree /gm).length, 1);
  };
  return { root, repo, run, calls, npmLog: () => read('npm.log'), assertCleanedUp };
}

/** Asserts each pattern matches a call, in this order. */
function assertSequence(calls, patterns) {
  let i = 0;
  for (const p of patterns) {
    while (i < calls.length && !p.test(calls[i])) i++;
    assert.ok(i < calls.length, `no call matching ${p} in order:\n${calls.join('\n')}`);
    i++;
  }
}

test('releases origin/main: builds, deploys api, web and the iOS update, back on main, checks', () => {
  const sb = sandbox({ settings: { ...SETTINGS, ...OTA } });
  const head = git(sb.repo, 'rev-parse', 'HEAD');
  const r = sb.run(['v8'], { RUNNING: 'v7' });
  assert.equal(r.status, 0, r.stderr);
  const calls = sb.calls();
  assertSequence(calls, [
    /^ssh .*cat deploy\/\.release/,
    /^npm ci/,
    /^npm run build:web$/,
    /^npm run verify:prod-bundle$/,
    /^npm run updates:publish -- --dir .*\/updates$/,
    new RegExp(
      `^ssh set -e; cd myfantasyprem; git fetch -q origin && git checkout -q --detach ${head} && deploy/deploy.sh build v8$`,
    ),
    /^ssh .*; deploy\/deploy\.sh deploy v8$/,
    /^rsync -a --delete .*\/apps\/app\/dist\/ ubuntu@vm\.test:web-upload\/$/,
    /^ssh .*deploy\/deploy\.sh web "\$HOME\/web-upload"/,
    /^rsync -a --delete .*\/updates\/ ubuntu@vm\.test:updates-upload\/$/,
    /^ssh .*deploy\/deploy\.sh updates "\$HOME\/updates-upload"$/,
    /^ssh .*git checkout -q main && git pull -q --ff-only$/,
    /^curl .*https:\/\/mfp\.test\/healthz$/,
    /^curl .*https:\/\/mfp\.test\/$/,
  ]);
  // Nothing touched the VM before both builds passed.
  const firstDeploy = calls.findIndex((c) => c.includes('deploy.sh build'));
  assert.ok(calls.slice(0, firstDeploy).every((c) => !c.startsWith('ssh') || c.includes('cat ')));
  assert.match(r.stdout, /released v8/);
  assert.match(r.stdout, new RegExp(`commit +${head.slice(0, 12)} first`));
  assert.match(r.stdout, /api +v8 \(previous: v7\)/);
  assert.match(r.stdout, /web +releases\/20261212T090000Z/);
  assert.match(r.stdout, new RegExp(`ios ota +update ${UPDATE_ID}, runtime rt-2026\\.12`));
  assert.match(r.stderr, /^==> /m);
  sb.assertCleanedUp();
});

test('the web build sees only the two EXPO_PUBLIC values; .env.local exists only for the update', () => {
  const sb = sandbox({ settings: { ...SETTINGS, ...OTA, APP_HTTP_HOSTS: 'mfp.test' } });
  const r = sb.run(['v8']);
  assert.equal(r.status, 0, r.stderr);
  const log = sb.npmLog();
  const block = (cmd) => log.slice(log.indexOf(`npm ${cmd} `)).split('\nnpm ')[0];
  const web = block('run build:web');
  assert.match(
    web,
    /env: EXPO_PUBLIC_API_BASE_URL=https:\/\/mfp\.test EXPO_PUBLIC_BRANDED_ASSETS=true \n/,
  );
  assert.doesNotMatch(web, /APP_|APPLE_|USE_MOCKS/);
  assert.match(web, /\.env\.local: none/);
  const ota = block('run updates:publish');
  // The shell's exports are gone; .env.local carries release.env's values.
  assert.match(ota, /env: \n/);
  assert.match(
    ota,
    /\.env\.local: APP_UPDATES_URL=https:\/\/mfp\.test\/updates\/manifest APP_BUNDLE_ID=com\.example\.mfp APPLE_SIGN_IN=false APP_RUNTIME_VERSION=rt-2026\.12 APP_HTTP_HOSTS=mfp\.test EXPO_PUBLIC_API_BASE_URL=https:\/\/mfp\.test EXPO_PUBLIC_BRANDED_ASSETS=true/,
  );
  // .env.local lived only in the temporary worktree.
  assert.ok(!existsSync(join(sb.repo, 'apps/app/.env.local')));
});

test('without APP_UPDATES_URL there is no update step', () => {
  const sb = sandbox();
  const r = sb.run(['v8']);
  assert.equal(r.status, 0, r.stderr);
  const calls = sb.calls().join('\n');
  assert.doesNotMatch(calls, /updates:publish|updates-upload|deploy\.sh updates/);
  assert.match(r.stdout, /ios ota +off/);
});

test('a specific commit is deployed by its full hash', () => {
  const sb = sandbox();
  const first = git(sb.repo, 'rev-parse', 'HEAD');
  git(sb.repo, 'commit', '-q', '--allow-empty', '-m', 'second');
  git(sb.repo, 'push', '-q', 'origin', 'main');
  const r = sb.run(['v8', first.slice(0, 8)]);
  assert.equal(r.status, 0, r.stderr);
  assert.match(sb.calls().join('\n'), new RegExp(`checkout -q --detach ${first} `));
  assert.match(r.stdout, /commit +\w{12} first/);
});

test('refuses a commit that is not on origin', () => {
  const sb = sandbox();
  git(sb.repo, 'commit', '-q', '--allow-empty', '-m', 'local only');
  const r = sb.run(['v8', 'HEAD']);
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /not on origin: push it first/);
  assert.deepEqual(sb.calls(), []);
});

test('refuses the running tag unless --force', () => {
  const sb = sandbox();
  const r = sb.run(['v8'], { RUNNING: 'v8' });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /v8 is already the running release/);
  assert.deepEqual(sb.calls().length, 1); // only the read of deploy/.release
  sb.assertCleanedUp();

  const forced = sb.run(['v8', '--force'], { RUNNING: 'v8' });
  assert.equal(forced.status, 0, forced.stderr);
  assert.match(sb.calls().join('\n'), /deploy\.sh deploy v8/);
});

test('a failed build leaves the VM alone and cleans up the worktree', () => {
  const sb = sandbox({ settings: { ...SETTINGS, ...OTA } });
  const r = sb.run(['v8'], { FAIL_NPM: 'verify:prod-bundle' });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /FAILED/);
  const calls = sb.calls();
  assert.ok(calls.filter((c) => c.startsWith('ssh')).length === 1, calls.join('\n'));
  assert.ok(!calls.some((c) => /updates:publish|rsync/.test(c)));
  sb.assertCleanedUp();
});

test('a failed API deploy stops there, returns the VM checkout to main and cleans up', () => {
  const sb = sandbox({ settings: { ...SETTINGS, ...OTA } });
  const r = sb.run(['v8'], { FAIL_SSH: 'deploy.sh deploy' });
  assert.notEqual(r.status, 0);
  const calls = sb.calls();
  assert.ok(!calls.some((c) => c.startsWith('rsync') || c.includes('deploy.sh web')));
  assert.match(calls.at(-1), /^ssh set -e; cd myfantasyprem; git checkout -q main$/);
  sb.assertCleanedUp();
});

test('fails when the site does not serve the new bundle or is unhealthy', () => {
  for (const [env, msg] of [
    [{ SERVED: '/_expo/static/js/web/entry-old.js' }, /does not reference the new bundle/],
    [{ HEALTH: '503' }, /healthz answered 503/],
  ]) {
    const sb = sandbox();
    const r = sb.run(['v8'], env);
    assert.notEqual(r.status, 0);
    assert.match(r.stderr, msg);
    sb.assertCleanedUp();
  }
});

test('settings are checked before anything runs', () => {
  for (const [settings, msg] of [
    [{ ...SETTINGS, MFP_API_BASE_URL: 'http://mfp.test' }, /must be https/],
    [{ ...SETTINGS, MFP_BRANDED_ASSETS: '' }, /MFP_BRANDED_ASSETS must be true or false/],
    [{ ...SETTINGS, ...OTA, APP_RUNTIME_VERSION: '' }, /pin APP_RUNTIME_VERSION/],
    [{ ...SETTINGS, MFP_TYPO: 'x' }, /unknown setting MFP_TYPO/],
  ]) {
    const sb = sandbox({ settings });
    const r = sb.run(['v8']);
    assert.notEqual(r.status, 0);
    assert.match(r.stderr, msg);
    assert.deepEqual(sb.calls(), []);
  }
  const missing = sandbox();
  const r = missing.run(['v8'], { RELEASE_ENV: join(missing.root, 'nope.env') });
  assert.match(r.stderr, /nope\.env is missing/);
  assert.notEqual(sandbox().run([]).status, 0);
  assert.match(sandbox().run(['v8;rm']).stderr, /invalid tag/);
});
