#!/usr/bin/env bash
# One-command release from the owner's Mac, at the repo root (docs/DEPLOY.md,
# "One-command release"):
#
#   deploy/release.sh TAG [COMMIT] [--force]     COMMIT defaults to origin/main
#
# Builds COMMIT in a temporary worktree: the web app (checked by
# verify:prod-bundle) and, when APP_UPDATES_URL is set, an iOS over-the-air
# update on the pinned APP_RUNTIME_VERSION. Nothing on the VM changes until
# both builds pass. Then over ssh: the API image TAG (deploy.sh deploy backs
# up, migrates and rolls back if unhealthy), the web release and the update.
# Leaves the VM checkout on main and checks /healthz and the served
# index.html. Refuses a TAG that is already running unless --force.
#
# Settings come from deploy/release.env (git-ignored; copy release.env.example).
set -euo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$DIR/.." && pwd)"
RELEASE_ENV="${RELEASE_ENV:-$DIR/release.env}"
RUNTIME_RE='^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$'

die() {
	echo "release: $*" >&2
	exit 1
}
say() { echo "==> $*" >&2; }
usage() { sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; }

tag="" ref="" force=no
for a in "$@"; do
	case "$a" in
	--force) force=yes ;;
	-h | --help) usage && exit 0 ;;
	-*) die "unknown option $a (deploy/release.sh --help)" ;;
	*)
		if [ -z "$tag" ]; then
			tag="$a"
		elif [ -z "$ref" ]; then
			ref="$a"
		else
			die "usage: deploy/release.sh TAG [COMMIT] [--force]"
		fi
		;;
	esac
done
[ -n "$tag" ] || die "usage: deploy/release.sh TAG [COMMIT] [--force]"
[[ "$tag" =~ $RUNTIME_RE ]] || die "invalid tag $tag (letters, digits, . _ -)"

# Settings: MFP_* for the VM and the web build; APP_* and APPLE_* go to the
# update's apps/app/.env.local only. Nothing comes from the shell's
# environment, so a stray export cannot change what is released.
[ -f "$RELEASE_ENV" ] || die "$RELEASE_ENV is missing (cp deploy/release.env.example deploy/release.env and fill it in)"
MFP_SSH="" MFP_SSH_KEY="" MFP_REMOTE_DIR="" MFP_API_BASE_URL="" MFP_BRANDED_ASSETS=""
app_env=""
while IFS= read -r line || [ -n "$line" ]; do
	line="${line%$'\r'}"
	case "$line" in '' | '#'*) continue ;; esac
	[[ "$line" =~ ^([A-Z][A-Z0-9_]*)=(.*)$ ]] || die "$RELEASE_ENV: cannot read the line: $line"
	key="${BASH_REMATCH[1]}" val="${BASH_REMATCH[2]}"
	if [[ "$val" =~ ^\"(.*)\"$ ]] || [[ "$val" =~ ^\'(.*)\'$ ]]; then val="${BASH_REMATCH[1]}"; fi
	case "$key" in
	MFP_SSH | MFP_SSH_KEY | MFP_REMOTE_DIR | MFP_API_BASE_URL | MFP_BRANDED_ASSETS) printf -v "$key" '%s' "$val" ;;
	APP_* | APPLE_*) [ -z "$val" ] || app_env+="$key=$val"$'\n' ;;
	*) die "$RELEASE_ENV: unknown setting $key" ;;
	esac
done <"$RELEASE_ENV"
# appget KEY: an APP_*/APPLE_* value from release.env (last one wins).
appget() { printf '%s' "$app_env" | grep -E "^$1=" | tail -n 1 | cut -d= -f2- || true; }

[ -n "$MFP_SSH" ] || die "set MFP_SSH (user@host) in $RELEASE_ENV"
base="${MFP_API_BASE_URL%/}"
[[ "$base" =~ ^https://[^/]+$ ]] || die "MFP_API_BASE_URL must be https://<host> (got '$MFP_API_BASE_URL')"
case "$MFP_BRANDED_ASSETS" in true | false) ;; *) die "MFP_BRANDED_ASSETS must be true or false (AGENTS.md hard rules)" ;; esac
ota_rt=""
if [ -n "$(appget APP_UPDATES_URL)" ]; then
	[[ "$(appget APP_UPDATES_URL)" =~ ^https:// ]] || die "APP_UPDATES_URL must be https:// in a release"
	ota_rt="$(appget APP_RUNTIME_VERSION)"
	[[ "$ota_rt" =~ $RUNTIME_RE ]] && [[ "$ota_rt" != *..* ]] ||
		die "APP_UPDATES_URL is set: pin APP_RUNTIME_VERSION too (letters, digits, . _ -; docs/IOS.md)"
	[ -n "$(appget APP_BUNDLE_ID)" ] || die "APP_UPDATES_URL is set: set APP_BUNDLE_ID as for the phone build"
	case "$(appget APPLE_SIGN_IN)" in true | false) ;; *) die "APP_UPDATES_URL is set: set APPLE_SIGN_IN=true or false as for the phone build" ;; esac
fi

ssh_opts=(-o BatchMode=yes -o ConnectTimeout=20)
if [ -n "$MFP_SSH_KEY" ]; then ssh_opts+=(-i "${MFP_SSH_KEY/#\~/$HOME}" -o IdentitiesOnly=yes); fi
remote_dir="${MFP_REMOTE_DIR:-~/myfantasyprem}"
remote_dir="${remote_dir#\~/}" # ssh starts in the home directory
rcd="cd $(printf '%q' "$remote_dir")"
# remote CMD: run CMD on the VM in the repo checkout.
remote() { ssh "${ssh_opts[@]}" "$MFP_SSH" "set -e; $rcd; $1"; }
# upload SRC/ DEST/: mirror a local folder into the VM's home directory.
upload() { rsync -a --delete -e "ssh $(printf '%q ' "${ssh_opts[@]}")" "$1" "$MFP_SSH:$2"; }
# clean_env CMD...: CMD without APP_*, APPLE_*, EXPO_PUBLIC_* or NODE_ENV
# from the shell, so the builds see only what this script passes.
clean_env() (
	for v in $(compgen -e); do
		case "$v" in APP_* | APPLE_* | EXPO_PUBLIC_* | NODE_ENV) unset "$v" ;; esac
	done
	exec "$@"
)

tmp="" wt="" on_vm=no
cleanup() {
	local code=$?
	set +e
	cd "$REPO"
	if [ "$on_vm" = yes ]; then
		say "VM: returning the checkout to main"
		remote "git checkout -q main" || echo "release: the VM checkout is still detached: git checkout main there" >&2
	fi
	if [ -n "$tmp" ]; then
		[ -z "$wt" ] || git -C "$REPO" worktree remove --force "$wt" >/dev/null 2>&1
		rm -rf "$tmp"
		git -C "$REPO" worktree prune
	fi
	[ "$code" = 0 ] || echo "release: FAILED; see the output above" >&2
	exit "$code"
}
trap cleanup EXIT

# 1. The commit, and what the VM runs now.
say "fetching origin"
git -C "$REPO" fetch -q origin
commit="$(git -C "$REPO" rev-parse -q --verify "${ref:-origin/main}^{commit}")" || die "unknown commit ${ref:-origin/main}"
git -C "$REPO" branch -r --contains "$commit" | grep -q 'origin/' ||
	die "$commit is not on origin: push it first (the VM fetches from origin)"
short="${commit:0:12}"
subject="$(git -C "$REPO" log -1 --format=%s "$commit")"
say "release $tag: $short $subject"
running="$(remote "cat deploy/.release 2>/dev/null || true")"
say "the VM runs ${running:-nothing yet}"
if [ "$running" = "$tag" ] && [ "$force" != yes ]; then
	die "$tag is already the running release; pick a new tag (or --force to rebuild and redeploy it)"
fi

# 2. The web build, in a clean worktree: no .env.local, no APP_* variables.
tmp="$(mktemp -d "${TMPDIR:-/tmp}/mfp-release.XXXXXX")"
wt="$tmp/src"
say "worktree of $short in $wt"
git -C "$REPO" worktree add -q --detach "$wt" "$commit"
cd "$wt"
[ ! -e apps/app/.env.local ] || die "$wt/apps/app/.env.local exists; the web build must not read it"
say "npm ci"
npm ci --no-audit --no-fund
say "building the web app for $base (branded assets: $MFP_BRANDED_ASSETS)"
clean_env env EXPO_PUBLIC_API_BASE_URL="$base" EXPO_PUBLIC_BRANDED_ASSETS="$MFP_BRANDED_ASSETS" npm run build:web
npm run verify:prod-bundle
entry="$(grep -oE '/_expo/static/js/web/entry-[A-Za-z0-9]+\.js' apps/app/dist/index.html | head -n 1 || true)"
[ -n "$entry" ] || die "apps/app/dist/index.html references no entry bundle"

# 3. The over-the-air update, after the web build so .env.local never reaches it.
ota_id=""
if [ -n "$ota_rt" ]; then
	say "publishing the iOS update for runtime $ota_rt"
	{
		echo "# Written by deploy/release.sh from deploy/release.env."
		printf '%s' "$app_env"
		echo "EXPO_PUBLIC_API_BASE_URL=$base"
		echo "EXPO_PUBLIC_BRANDED_ASSETS=$MFP_BRANDED_ASSETS"
	} >apps/app/.env.local
	clean_env npm run updates:publish -- --dir "$tmp/updates"
	[ "$(ls "$tmp/updates")" = "$ota_rt" ] ||
		die "the update was published for runtime '$(ls "$tmp/updates" | tr '\n' ' ')', not APP_RUNTIME_VERSION=$ota_rt"
	ota_id="$(ls "$tmp/updates/$ota_rt")"
	[[ "$ota_id" =~ ^[0-9a-f-]{36}$ ]] || die "expected one update in $tmp/updates/$ota_rt, found: $ota_id"
fi

# 4. The API on the VM.
say "VM: checking out $short and building the API image $tag"
on_vm=yes
remote "git fetch -q origin && git checkout -q --detach $commit && deploy/deploy.sh build $tag"
say "VM: deploying the API $tag (backup, migrate, roll; rolls back if unhealthy)"
remote "deploy/deploy.sh deploy $tag"

# 5. The web release.
say "uploading the web build"
upload "$wt/apps/app/dist/" web-upload/
say "VM: publishing the web release"
remote "deploy/deploy.sh web \"\$HOME/web-upload\" 2>&1" | tee "$tmp/web.log" >&2
web_rel="$(sed -n 's/.*web: current -> \([^ ]*\).*/\1/p' "$tmp/web.log" | tail -n 1)"

# 6. The update.
if [ -n "$ota_id" ]; then
	say "uploading the iOS update"
	upload "$tmp/updates/" updates-upload/
	say "VM: adding the update to the updates volume"
	remote "deploy/deploy.sh updates \"\$HOME/updates-upload\""
fi

# 7. The VM back on main, and checks from outside.
say "VM: checkout back on main"
remote "git checkout -q main && git pull -q --ff-only"
on_vm=no
say "checking $base"
code="$(curl -sS -o /dev/null -w '%{http_code}' --retry 3 --retry-all-errors --max-time 20 "$base/healthz" || true)"
[ "$code" = 200 ] || die "$base/healthz answered ${code:-nothing}, not 200"
curl -fsS --max-time 20 -H 'Cache-Control: no-cache' -o "$tmp/index.html" "$base/"
grep -qF "$entry" "$tmp/index.html" || die "$base/ does not reference the new bundle $entry"

echo
echo "released $tag"
echo "  commit   $short $subject"
echo "  api      $tag (previous: ${running:-none})"
echo "  web      ${web_rel:-?} ($entry)"
if [ -n "$ota_id" ]; then
	echo "  ios ota  update $ota_id, runtime $ota_rt"
else
	echo "  ios ota  off (APP_UPDATES_URL not set)"
fi
