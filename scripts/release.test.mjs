// Runs deploy/release.sh in a throwaway repo (a copy of the script, with a
// local bare "origin") and stubbed ssh / rsync / npm / curl / docker on PATH.
// The "VM" is a folder: ssh runs its command there with bash, on a clone of
// origin whose deploy/deploy.sh is a stub. No VM, no network. Run with
// `npm run test:scripts`.
import assert from 'node:assert/strict';
import { execFileSync, spawn, spawnSync } from 'node:child_process';
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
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
 * Stub bodies. Each appends one line to calls.log (log polls only count).
 * npm also records the APP_* / EXPO_PUBLIC_* variables it sees and
 * apps/app/.env.local; ssh records its arguments in ssh.log.
 */
const STUBS = {
  ssh: `
for cmd; do :; done # the last argument: the remote command
echo "$*" | tr '\\n' ' ' >>"$SSHLOG"; echo >>"$SSHLOG"
case "$cmd" in
*@@@*) echo poll >>"$POLLS" ;;
*) echo "ssh $cmd" | tr '\\n' ' ' | sed 's/ $//' >>"$LOG"; echo >>"$LOG" ;;
esac
case "$cmd" in *"$FAIL_SSH"*) [ -n "$FAIL_SSH" ] && exit 255 ;; esac
cd "$VMHOME" && HOME="$VMHOME" exec bash -c "$cmd"`,
  rsync: `
echo "rsync $*" >>"$LOG"
e=""; prev=""
for a; do [ "$prev" = -e ] && e="$a"; prev="$a"; done
printf '%s\\n' "$e" >"$RSYNC_E"
for a; do src="$dest"; dest="$a"; done
mkdir -p "$VMHOME/\${dest#*:}" && cp -R "$src". "$VMHOME/\${dest#*:}"`,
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
  mkdir -p "$5/\${rt:-fingerprint}/${UPDATE_ID}"
  echo '{}' >"$5/\${rt:-fingerprint}/${UPDATE_ID}/update.json" ;;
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
  // The VM's docker: images are lines in $VMHOME/images.
  docker: `
echo "docker $*" >>"$LOG"
case "$1 $2" in
"image inspect") grep -qxF "$3" "$VMHOME/images" 2>/dev/null ;;
"tag "*) echo "$3" >>"$VMHOME/images" ;;
esac`,
};

/** deploy/deploy.sh as committed in the sandbox repo, so the VM runs it. */
const DEPLOY_STUB = `#!/bin/sh
echo "deploy.sh $* NO_PULL=\${NO_PULL:-} release=$(cat deploy/.release 2>/dev/null)" >>"$LOG"
while [ -e "$VMHOME/hold" ]; do sleep 0.05; done
case " $FAIL_DEPLOY " in *" $1 "*) echo "deploy: $1 failed" >&2; exit 1 ;; esac
case "$1" in
build)
  [ -f "$BUILD_SRC/server/main.go" ] || exit 9
  echo "build-src $(ls -A "$BUILD_SRC/server" | tr '\\n' ' ')" >>"$LOG"
  echo "myfantasyprem-api:$2" >>"$VMHOME/images" ;;
web)
  [ -f "$2/index.html" ] || exit 8
  echo "==> web: current -> releases/20261212T090000Z (previous: releases/old)" >&2 ;;
updates) ls "$2"/*/*/update.json >/dev/null || exit 7 ;;
esac
`;

const git = (cwd, ...args) =>
  execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();

const sleep = (ms) => Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms);

/**
 * A repo with deploy/release.sh, an origin with main, stub tools, and a VM
 * folder with a clone of origin. vm: deploy/.env, .release, .release.previous
 * and the images docker has (running's image is there by default).
 */
function sandbox({ settings = SETTINGS, releaseEnv, vm = {} } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'release-test-'));
  const repo = join(root, 'repo');
  const origin = join(root, 'origin.git');
  const bin = join(root, 'bin');
  const tmp = join(root, 'tmp');
  const vmHome = join(root, 'vm');
  for (const d of [repo, bin, tmp, vmHome, join(repo, 'deploy'), join(repo, 'server')]) {
    mkdirSync(d, { recursive: true });
  }
  for (const [name, body] of Object.entries(STUBS)) {
    writeFileSync(join(bin, name), `#!/bin/sh\n${body}\n`);
    chmodSync(join(bin, name), 0o755);
  }
  copyFileSync(resolve('deploy/release.sh'), join(repo, 'deploy/release.sh'));
  writeFileSync(join(repo, 'deploy/deploy.sh'), DEPLOY_STUB);
  chmodSync(join(repo, 'deploy/deploy.sh'), 0o755);
  writeFileSync(join(repo, 'server/main.go'), 'package main\n');
  writeFileSync(
    join(repo, '.gitignore'),
    'deploy/release.env\ndeploy/.env\ndeploy/.release\ndeploy/.release.previous\n',
  );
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

  const checkout = join(vmHome, 'myfantasyprem');
  git(root, 'clone', '-q', origin, checkout);
  const image = vm.image ?? 'myfantasyprem-api';
  writeFileSync(join(checkout, 'deploy/.env'), `API_IMAGE=${image}\n`);
  if (vm.running) writeFileSync(join(checkout, 'deploy/.release'), `${vm.running}\n`);
  if (vm.previous) writeFileSync(join(checkout, 'deploy/.release.previous'), `${vm.previous}\n`);
  const images = vm.images ?? (vm.running ? [`${image}:${vm.running}`] : []);
  writeFileSync(join(vmHome, 'images'), images.map((i) => `${i}\n`).join(''));

  const env = (extra) => ({
    PATH: `${bin}:${process.env.PATH}`,
    HOME: root,
    TMPDIR: tmp,
    VMHOME: vmHome,
    LOG: join(root, 'calls.log'),
    SSHLOG: join(root, 'ssh.log'),
    POLLS: join(root, 'polls.log'),
    RSYNC_E: join(root, 'rsync-e'),
    NPMLOG: join(root, 'npm.log'),
    RELEASE_POLL_SECONDS: '0.05',
    // Exported in the owner's shell: must not reach any build.
    APP_HTTP_HOSTS: 'leak.example',
    EXPO_PUBLIC_USE_MOCKS: 'true',
    EXPO_PUBLIC_GOOGLE_IOS_CLIENT_ID: 'leak.apps.googleusercontent.com',
    ...extra,
  });
  const run = (args, extra = {}) =>
    spawnSync(join(repo, 'deploy/release.sh'), args, {
      cwd: repo,
      encoding: 'utf8',
      env: env(extra),
    });
  /** Runs release.sh and sends it SIGNAL once when(): {status, stderr}. */
  const runAndSignal = (args, when, signal) =>
    new Promise((done) => {
      const child = spawn(join(repo, 'deploy/release.sh'), args, { cwd: repo, env: env({}) });
      let stderr = '';
      child.stderr.on('data', (d) => (stderr += d));
      child.stdout.resume();
      const timer = setInterval(() => {
        if (when()) {
          clearInterval(timer);
          child.kill(signal);
        }
      }, 50);
      child.on('close', (status) => {
        clearInterval(timer);
        done({ status, stderr });
      });
    });
  const read = (f) => (existsSync(join(root, f)) ? readFileSync(join(root, f), 'utf8') : '');
  const calls = () => read('calls.log').trim().split('\n').filter(Boolean);
  const vmRead = (f) =>
    existsSync(join(vmHome, f)) ? readFileSync(join(vmHome, f), 'utf8').trim() : '';
  /** The VM checkout's branch, or '' when detached. */
  const vmBranch = () => {
    try {
      return git(checkout, 'symbolic-ref', '-q', '--short', 'HEAD');
    } catch {
      return '';
    }
  };
  /** The temp dir and worktree are gone, and git no longer lists the worktree. */
  const assertCleanedUp = () => {
    assert.deepEqual(readdirSync(tmp), []);
    assert.equal(git(repo, 'worktree', 'list', '--porcelain').match(/^worktree /gm).length, 1);
  };
  return {
    root,
    repo,
    vmHome,
    checkout,
    run,
    runAndSignal,
    calls,
    vmRead,
    vmBranch,
    sshLog: () => read('ssh.log'),
    rsyncE: () => read('rsync-e').trim(),
    npmLog: () => read('npm.log'),
    assertCleanedUp,
  };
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

test('releases origin/main: builds, then a VM job deploys api, web and the iOS update, back on main', () => {
  const sb = sandbox({ settings: { ...SETTINGS, ...OTA }, vm: { running: 'v7' } });
  const head = git(sb.repo, 'rev-parse', 'HEAD');
  // An untracked file in the VM checkout must not reach the image.
  writeFileSync(join(sb.checkout, 'server/stray.go'), 'package main\n');
  const r = sb.run(['v8']);
  assert.equal(r.status, 0, r.stderr);
  const calls = sb.calls();
  assertSequence(calls, [
    /^ssh set -e; cd myfantasyprem; bash -s -- v8$/,
    /^docker image inspect myfantasyprem-api:v8$/,
    /^npm ci/,
    /^npm run build:web$/,
    /^npm run verify:prod-bundle$/,
    /^npm run updates:publish -- --dir .*\/updates$/,
    /^rsync -a --delete .*\/apps\/app\/dist\/ ubuntu@vm\.test:release-v8\.web\/$/,
    /^rsync -a --delete .*\/updates\/ ubuntu@vm\.test:release-v8\.updates\/$/,
    /^ssh .*nohup bash "\$HOME\/release-v8\.sh"/,
    /^deploy\.sh build v8 /,
    /^build-src main\.go $/,
    /^deploy\.sh deploy v8 NO_PULL=1 release=v7$/,
    /^deploy\.sh web .*\/release-v8\.web /,
    /^deploy\.sh updates .*\/release-v8\.updates /,
    /^curl .*https:\/\/mfp\.test\/healthz$/,
    /^curl .*https:\/\/mfp\.test\/$/,
  ]);
  // Nothing changed on the VM before both builds passed.
  const firstUpload = calls.findIndex((c) => c.startsWith('rsync'));
  assert.ok(
    calls.slice(0, firstUpload).every((c) => !/^(ssh|docker)/.test(c) || /bash -s|inspect/.test(c)),
    calls.join('\n'),
  );
  // The job ran the commit's deploy.sh and left the checkout on main.
  assert.equal(sb.vmBranch(), 'main');
  assert.equal(sb.vmRead('release-v8.status'), '0');
  assert.ok(!existsSync(join(sb.vmHome, '.mfp-release.pid')));
  assert.ok(!existsSync(join(sb.vmHome, 'release-v8.web')));
  assert.match(sb.vmRead('release-v8.log'), new RegExp(`checking out ${head}`));
  // Its log reached this terminal.
  assert.match(r.stderr, /==> VM: deploying the API v8/);
  assert.match(
    r.stderr,
    /follow it with: ssh -i \S+test_key ubuntu@vm\.test tail -f release-v8\.log/,
  );
  // Polls keep the connection alive through a quiet build.
  assert.match(sb.sshLog(), /ServerAliveInterval=30 .*@@@/);
  assert.match(r.stdout, /released v8/);
  assert.match(r.stdout, new RegExp(`commit +${head.slice(0, 12)} first`));
  assert.match(r.stdout, /api +v8 \(previous: v7\)/);
  assert.match(r.stdout, /web +releases\/20261212T090000Z/);
  assert.match(r.stdout, new RegExp(`ios ota +update ${UPDATE_ID}, runtime rt-2026\\.12`));
  assert.match(r.stderr, /^==> /m);
  sb.assertCleanedUp();
});

test('the web build sees only the two EXPO_PUBLIC values; .env.local exists only for the update', () => {
  const sb = sandbox({
    settings: {
      ...SETTINGS,
      ...OTA,
      APP_HTTP_HOSTS: 'mfp.test',
      EXPO_PUBLIC_GOOGLE_IOS_CLIENT_ID: '123-abc.apps.googleusercontent.com',
    },
  });
  const r = sb.run(['v8']);
  assert.equal(r.status, 0, r.stderr);
  const log = sb.npmLog();
  const block = (cmd) => log.slice(log.indexOf(`npm ${cmd} `)).split('\nnpm ')[0];
  const web = block('run build:web');
  assert.match(
    web,
    /env: EXPO_PUBLIC_API_BASE_URL=https:\/\/mfp\.test EXPO_PUBLIC_BRANDED_ASSETS=true \n/,
  );
  assert.doesNotMatch(web, /APP_|APPLE_|USE_MOCKS|GOOGLE/);
  assert.match(web, /\.env\.local: none/);
  const ota = block('run updates:publish');
  // The shell's exports are gone; .env.local carries release.env's values.
  assert.match(ota, /env: \n/);
  assert.match(
    ota,
    /\.env\.local: APP_UPDATES_URL=https:\/\/mfp\.test\/updates\/manifest APP_BUNDLE_ID=com\.example\.mfp APPLE_SIGN_IN=false APP_RUNTIME_VERSION=rt-2026\.12 APP_HTTP_HOSTS=mfp\.test EXPO_PUBLIC_GOOGLE_IOS_CLIENT_ID=123-abc\.apps\.googleusercontent\.com EXPO_PUBLIC_API_BASE_URL=https:\/\/mfp\.test EXPO_PUBLIC_BRANDED_ASSETS=true/,
  );
  assert.doesNotMatch(ota, /leak/);
  // .env.local lived only in the temporary worktree.
  assert.ok(!existsSync(join(sb.repo, 'apps/app/.env.local')));
});

test('without APP_UPDATES_URL there is no update step', () => {
  const sb = sandbox();
  const r = sb.run(['v8']);
  assert.equal(r.status, 0, r.stderr);
  const calls = sb.calls().join('\n');
  assert.doesNotMatch(calls, /updates:publish|release-v8\.updates|deploy\.sh updates/);
  assert.match(r.stdout, /ios ota +off/);
  assert.match(r.stdout, /api +v8 \(previous: none\)/);
});

test('a specific commit is deployed by its full hash', () => {
  const sb = sandbox();
  const first = git(sb.repo, 'rev-parse', 'HEAD');
  git(sb.repo, 'commit', '-q', '--allow-empty', '-m', 'second');
  git(sb.repo, 'push', '-q', 'origin', 'main');
  const r = sb.run(['v8', first.slice(0, 8)]);
  assert.equal(r.status, 0, r.stderr);
  assert.match(sb.vmRead('release-v8.sh'), new RegExp(`^commit=${first}$`, 'm'));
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

test('refuses tags that would break a rollback, before any build', () => {
  for (const [vm, msg] of [
    [{ running: 'v8' }, /v8 is already the running release/],
    [{ running: 'v9', previous: 'v8' }, /v8 is deploy\/\.release\.previous, the rollback target/],
    [
      { running: 'v9', images: ['myfantasyprem-api:v9', 'myfantasyprem-api:v8'] },
      /already has the image myfantasyprem-api:v8/,
    ],
    [
      { running: 'v7', image: 'ghcr.io/o/mfp-api', images: [] },
      /registry image and ghcr\.io\/o\/mfp-api:v7 \(the rollback target\) is not on the VM/,
    ],
  ]) {
    const sb = sandbox({ vm });
    const r = sb.run(['v8']);
    assert.notEqual(r.status, 0);
    assert.match(r.stderr, msg);
    assert.ok(!sb.calls().some((c) => /^(npm|rsync)/.test(c)), sb.calls().join('\n'));
    sb.assertCleanedUp();
  }
});

test('--force keeps the running image under its own tag as the rollback target', () => {
  const sb = sandbox({ vm: { running: 'v8', previous: 'v7' } });
  const r = sb.run(['v8', '--force']);
  assert.equal(r.status, 0, r.stderr);
  const calls = sb.calls();
  const keep = calls
    .map((c) =>
      c.match(/^docker tag myfantasyprem-api:v8 myfantasyprem-api:(v8-prev-\d{8}T\d{6}Z)$/),
    )
    .find(Boolean)?.[1];
  assert.ok(keep, calls.join('\n'));
  // deploy.sh deploy sees the kept tag in service, so a failure rolls back to it.
  assertSequence(calls, [
    new RegExp(`^docker tag .*:${keep}$`),
    /^deploy\.sh build v8 /,
    new RegExp(`^deploy\\.sh deploy v8 NO_PULL=1 release=${keep}$`),
  ]);
  assert.match(r.stdout, new RegExp(`api +v8 \\(previous: ${keep}\\)`));
  // --force does not lift the rollback target or existing-image checks.
  assert.match(
    sandbox({ vm: { running: 'v9', previous: 'v8' } }).run(['v8', '--force']).stderr,
    /rollback target/,
  );
});

test('refuses a VM checkout with tracked changes, or a release already running there', () => {
  const sb = sandbox({ vm: { running: 'v7' } });
  writeFileSync(join(sb.checkout, 'deploy/deploy.sh'), '#!/bin/sh\necho edited\n');
  const r = sb.run(['v8']);
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /has 1 changed tracked file/);

  const busy = sandbox({ vm: { running: 'v7' } });
  writeFileSync(join(busy.vmHome, '.mfp-release.pid'), `${process.pid}\n`);
  const b = busy.run(['v8']);
  assert.notEqual(b.status, 0);
  assert.match(
    b.stderr,
    new RegExp(`a release is already running on the VM \\(pid ${process.pid}\\)`),
  );
  assert.ok(!busy.calls().some((c) => /^npm/.test(c)));
});

test('rsync gets an ssh command that keeps a key path with spaces whole', () => {
  const sb = sandbox({ settings: { ...SETTINGS, MFP_SSH_KEY: '~/my keys/id ed25519' } });
  const r = sb.run(['v8']);
  assert.equal(r.status, 0, r.stderr);
  // rsync splits -e on spaces outside quotes, as this does.
  const words = sb
    .rsyncE()
    .match(/'[^']*'|\S+/g)
    .map((w) => w.replace(/^'(.*)'$/, '$1'));
  assert.deepEqual(words, [
    'ssh',
    '-o',
    'BatchMode=yes',
    '-o',
    'ConnectTimeout=20',
    '-i',
    join(sb.root, 'my keys/id ed25519'),
    '-o',
    'IdentitiesOnly=yes',
  ]);
  assert.match(sb.sshLog(), /-i .*my keys\/id ed25519 -o IdentitiesOnly=yes/);
});

test('a failed build leaves the VM alone and cleans up the worktree', () => {
  const sb = sandbox({ settings: { ...SETTINGS, ...OTA } });
  const r = sb.run(['v8'], { FAIL_NPM: 'verify:prod-bundle' });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /FAILED/);
  const calls = sb.calls();
  assert.equal(calls.filter((c) => c.startsWith('ssh')).length, 1, calls.join('\n'));
  assert.ok(!calls.some((c) => /updates:publish|rsync/.test(c)));
  sb.assertCleanedUp();
});

test('a failed API deploy stops the job there; the job puts the checkout back on main', () => {
  const sb = sandbox({ settings: { ...SETTINGS, ...OTA }, vm: { running: 'v7' } });
  const r = sb.run(['v8'], { FAIL_DEPLOY: 'deploy' });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /deploy: deploy failed/); // the job's log, streamed
  assert.match(r.stderr, /the VM job failed \(exit 1\)/);
  const calls = sb.calls();
  assert.ok(!calls.some((c) => /deploy\.sh (web|updates)|^curl/.test(c)), calls.join('\n'));
  assert.equal(sb.vmBranch(), 'main');
  assert.equal(sb.vmRead('release-v8.status'), '1');
  sb.assertCleanedUp();
});

test('the VM job outlives this script: no checkout of main while it runs', async () => {
  const sb = sandbox({ vm: { running: 'v7' } });
  writeFileSync(join(sb.vmHome, 'hold'), '');
  // Ctrl-C while the job builds.
  const r = await sb.runAndSignal(
    ['v8'],
    () => sb.calls().some((c) => c.startsWith('deploy.sh build')),
    'SIGINT',
  );
  assert.equal(r.status, 130);
  assert.match(
    r.stderr,
    /the release goes on on the VM; follow it with: ssh .* tail -f release-v8\.log/,
  );
  assert.equal(sb.vmBranch(), '', 'still detached at the commit');
  assert.ok(existsSync(join(sb.vmHome, '.mfp-release.pid')));
  sb.assertCleanedUp();

  rmSync(join(sb.vmHome, 'hold'));
  for (let i = 0; i < 200 && !sb.vmRead('release-v8.status'); i++) sleep(50);
  assert.equal(sb.vmRead('release-v8.status'), '0');
  assert.match(sb.calls().join('\n'), /deploy\.sh web /);
  assert.equal(sb.vmBranch(), 'main');
});

test('failed polls are retried, then it gives up and says how to follow the job', () => {
  const sb = sandbox();
  const r = sb.run(['v8'], { FAIL_SSH: '@@@', RELEASE_POLL_SECONDS: '0.01' });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /lost the connection to the VM; retrying/);
  assert.match(r.stderr, /no connection to the VM; the release may still run there: ssh/);
  for (let i = 0; i < 200 && !sb.vmRead('release-v8.status'); i++) sleep(50);
  assert.equal(sb.vmRead('release-v8.status'), '0');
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
    [{ ...SETTINGS, EXPO_PUBLIC_USE_MOCKS: 'true' }, /unknown setting EXPO_PUBLIC_USE_MOCKS/],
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
