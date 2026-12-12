#!/usr/bin/env bash
# One-command release from the owner's Mac, at the repo root (docs/DEPLOY.md,
# "One-command release"):
#
#   deploy/release.sh TAG [COMMIT] [--force]     COMMIT defaults to origin/main
#
# Builds COMMIT in a temporary worktree: the web app (checked by
# verify:prod-bundle) and, when APP_UPDATES_URL is set, an iOS over-the-air
# update on the pinned APP_RUNTIME_VERSION. Nothing on the VM changes until
# both builds pass. Then one job runs detached on the VM (it survives a lost
# ssh session): the API image TAG from a clean export of COMMIT, deploy.sh
# deploy (backup, migrate, roll back if unhealthy), the web release and the
# update; it leaves the checkout on main. This script follows its log and
# checks /healthz and the served index.html. Refuses the running TAG unless
# --force, the rollback target's TAG, and a TAG whose image the VM has.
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
usage() { sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'; }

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

# Settings: MFP_* for the VM and the web build; APP_*, APPLE_* and
# EXPO_PUBLIC_GOOGLE_IOS_CLIENT_ID go to the update's apps/app/.env.local
# only. Nothing comes from the shell's environment, so a stray export cannot
# change what is released.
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
	APP_* | APPLE_* | EXPO_PUBLIC_GOOGLE_IOS_CLIENT_ID) [ -z "$val" ] || app_env+="$key=$val"$'\n' ;;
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
key="${MFP_SSH_KEY/#\~/$HOME}"
if [ -n "$key" ]; then
	[[ "$key" != *\'* ]] || die "MFP_SSH_KEY must not contain a single quote"
	ssh_opts+=(-i "$key" -o IdentitiesOnly=yes)
fi
remote_dir="${MFP_REMOTE_DIR:-~/myfantasyprem}"
remote_dir="${remote_dir#\~/}" # ssh starts in the home directory
rcd="cd $(printf '%q' "$remote_dir")"
# remote CMD: run CMD on the VM in the repo checkout (stdin goes along).
remote() { ssh "${ssh_opts[@]}" "$MFP_SSH" "set -e; $rcd; $1"; }
# upload SRC/ DEST/: mirror a local folder into the VM's home directory.
# rsync splits -e itself and honours single quotes: quote every word.
rsync_ssh="ssh$(printf " '%s'" "${ssh_opts[@]}")"
upload() { rsync -a --delete -e "$rsync_ssh" "$1" "$MFP_SSH:$2"; }
# clean_env CMD...: CMD without APP_*, APPLE_*, EXPO_PUBLIC_* or NODE_ENV
# from the shell, so the builds see only what this script passes.
clean_env() (
	for v in $(compgen -e); do
		case "$v" in APP_* | APPLE_* | EXPO_PUBLIC_* | NODE_ENV) unset "$v" ;; esac
	done
	exec "$@"
)

# The VM side runs as one detached job (step 5), so a Mac that sleeps,
# drops Wi-Fi or gets Ctrl-C never stops deploy.sh midway. Its files sit in
# the VM's home directory: release-TAG.sh, .log, .status (its exit code,
# written last), the uploads release-TAG.web/ and release-TAG.updates/, and
# .mfp-release.pid while it runs.
job="release-$tag"
pidfile=.mfp-release.pid
follow="ssh$(if [ -n "$key" ]; then printf ' -i %q' "$key"; fi) $MFP_SSH tail -f $job.log"

tmp="" wt="" job_state=none
cleanup() {
	local code=$?
	set +e
	cd "$REPO"
	if [ "$job_state" = running ]; then
		# Never touch the checkout while the job runs: it returns it to main
		# itself. Only a job that died without a status (VM reboot) needs it.
		case "$(remote "if kill -0 \"\$(cat \"\$HOME/$pidfile\" 2>/dev/null)\" 2>/dev/null; then echo running; elif [ -f \"\$HOME/$job.status\" ]; then echo done; else git checkout -q main && echo reset; fi" 2>/dev/null)" in
		running) echo "release: the release goes on on the VM; follow it with: $follow" >&2 ;;
		done) echo "release: the VM job has finished; its log: $follow" >&2 ;;
		reset) echo "release: the VM job stopped without finishing; its checkout is back on main" >&2 ;;
		*) echo "release: cannot reach the VM; the release may still run there: $follow" >&2 ;;
		esac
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
trap 'exit 130' INT
trap 'exit 143' TERM HUP

# 1. The commit, and the VM's state.
say "fetching origin"
git -C "$REPO" fetch -q origin
commit="$(git -C "$REPO" rev-parse -q --verify "${ref:-origin/main}^{commit}")" || die "unknown commit ${ref:-origin/main}"
grep -q 'origin/' <<<"$(git -C "$REPO" branch -r --contains "$commit")" ||
	die "$commit is not on origin: push it first (the VM fetches from origin)"
short="${commit:0:12}"
subject="$(git -C "$REPO" log -1 --format=%s "$commit")"
say "release $tag: $short $subject"
busy="" running="" previous="" image="" tag_image="" running_image="" dirty=""
# The VM's state as key=value lines.
read -r -d '' preflight <<'PRE' || true
tag="$1"
p="$HOME/.mfp-release.pid"
if [ -f "$p" ] && kill -0 "$(cat "$p")" 2>/dev/null; then echo "busy=$(cat "$p")"; fi
r="$(cat deploy/.release 2>/dev/null || true)"
echo "running=$r"
echo "previous=$(cat deploy/.release.previous 2>/dev/null || true)"
img="$(grep -E '^API_IMAGE=' deploy/.env 2>/dev/null | tail -n 1 | cut -d= -f2- | sed -e 's/^"//' -e 's/"$//')"
img="${img:-ghcr.io/OWNER/myfantasyprem-api}"
echo "image=$img"
has() { if docker image inspect "$img:$1" >/dev/null 2>&1; then echo yes; else echo no; fi; }
echo "tag_image=$(has "$tag")"
[ -z "$r" ] || echo "running_image=$(has "$r")"
echo "dirty=$(git status --porcelain --untracked-files=no | wc -l | tr -d ' ')"
PRE
state="$(remote "bash -s -- $tag" <<<"$preflight")" || die "could not read the VM's state (ssh $MFP_SSH, checkout ~/$remote_dir)"
while IFS='=' read -r k v; do
	case "$k" in busy | running | previous | image | tag_image | running_image | dirty) printf -v "$k" '%s' "$v" ;; esac
done <<<"$state"
say "the VM runs ${running:-nothing yet} (previous: ${previous:-none}; image $image)"
[ -z "$busy" ] || die "a release is already running on the VM (pid $busy); follow it with: ssh $MFP_SSH 'tail -f release-*.log'"
[ "$dirty" = 0 ] || die "the VM checkout ~/$remote_dir has $dirty changed tracked file(s): commit or revert them there (git status)"
keep=""
if [ "$tag" = "$running" ]; then
	[ "$force" = yes ] || die "$tag is already the running release; pick a new tag (or --force to rebuild and redeploy it)"
	[ "$tag_image" = yes ] || die "--force: the running image $image:$tag is not on the VM, so it cannot be kept for a rollback"
	# The build overwrites $image:$tag: keep the running image under its own
	# tag and make it the release in service, so a failed deploy rolls back to it.
	keep="$tag-prev-$(date -u +%Y%m%dT%H%M%SZ)"
	[ "${#keep}" -le 128 ] || die "tag $tag is too long for --force"
else
	[ "$tag" != "$previous" ] || die "$tag is deploy/.release.previous, the rollback target; pick a new tag"
	[ "$tag_image" != yes ] || die "the VM already has the image $image:$tag; pick a new tag (a build would overwrite it)"
fi
if [[ "$image" == */* ]] && [ -n "$running" ] && [ "$running_image" != yes ]; then
	die "API_IMAGE=$image is a registry image and $image:$running (the rollback target) is not on the VM; deploy.sh would pull it"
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

# 4. Uploads into the VM's home directory (nothing serves them).
say "uploading the web build"
upload "$wt/apps/app/dist/" "$job.web/"
if [ -n "$ota_id" ]; then
	say "uploading the iOS update"
	upload "$tmp/updates/" "$job.updates/"
fi

# 5. The VM job: the API image from a clean export of the commit (untracked
# files in the checkout never reach it), deploy.sh deploy without a pull
# (backup, migrate, roll; rolls back if unhealthy), the web release and the
# update. deploy.sh itself comes from the checkout at the commit. The job
# always leaves the checkout on main.
{
	printf '%s=%q\n' dir "$remote_dir" commit "$commit" tag "$tag" keep "$keep" image "$image" \
		job "$job" pidfile "$pidfile" ota "${ota_id:+yes}"
	cat <<'JOB'
set -uo pipefail
cd "$HOME/$dir" || exit 1
echo $$ >"$HOME/$pidfile"
src=""
finish() {
	local code=$?
	[ -z "$src" ] || rm -rf "${src:?}"
	rm -rf "${HOME:?}/${job:?}.web" "${HOME:?}/${job:?}.updates"
	git checkout -q main || echo "release job: could not put the checkout back on main" >&2
	echo "release job: exit $code"
	echo "$code" >"$HOME/$job.status"
	rm -f "$HOME/$pidfile"
}
trap finish EXIT
set -e
echo "==> VM: checking out $commit"
git fetch -q origin
git checkout -q --detach "$commit"
src="$(mktemp -d "$HOME/.$job-src.XXXXXX")"
git archive "$commit" server | tar -x -C "$src"
if [ -n "$keep" ]; then
	echo "==> VM: keeping the running image as $image:$keep (the rollback target)"
	docker tag "$image:$tag" "$image:$keep"
	echo "$keep" >deploy/.release
fi
echo "==> VM: building the API image $tag from a clean export of $commit"
BUILD_SRC="$src" deploy/deploy.sh build "$tag"
echo "==> VM: deploying the API $tag (backup, migrate, roll; rolls back if unhealthy)"
NO_PULL=1 deploy/deploy.sh deploy "$tag"
echo "==> VM: publishing the web release"
deploy/deploy.sh web "$HOME/$job.web"
if [ "$ota" = yes ]; then
	echo "==> VM: adding the update to the updates volume"
	deploy/deploy.sh updates "$HOME/$job.updates"
fi
echo "==> VM: checkout back on main"
git checkout -q main
git pull -q --ff-only
JOB
} >"$tmp/job.sh"
say "VM: starting the release job"
remote "p=\"\$HOME/$pidfile\"
if [ -f \"\$p\" ] && kill -0 \"\$(cat \"\$p\")\" 2>/dev/null; then echo \"release: a release is already running on the VM (pid \$(cat \"\$p\"))\" >&2; exit 3; fi
cat >\"\$HOME/$job.sh\"
rm -f \"\$HOME/$job.status\"
s=; if command -v setsid >/dev/null; then s=setsid; fi
\$s nohup bash \"\$HOME/$job.sh\" >\"\$HOME/$job.log\" 2>&1 </dev/null &
echo \$! >\"\$p\"" <"$tmp/job.sh"
job_state=running
say "if this Mac disconnects the release goes on; follow it with: $follow"

# 6. Follow the job's log until it writes its status. A failed poll (sleep,
# Wi-Fi) is retried; the job does not depend on this session.
off=0 fails=0 status="" n=""
while :; do
	if ssh "${ssh_opts[@]}" -o ServerAliveInterval=30 -o ServerAliveCountMax=4 "$MFP_SSH" "l=\"\$HOME/$job.log\"
st=\$(cat \"\$HOME/$job.status\" 2>/dev/null) || { kill -0 \"\$(cat \"\$HOME/$pidfile\" 2>/dev/null)\" 2>/dev/null && st=running; } || st=lost
n=\$(wc -c <\"\$l\" | tr -d ' ')
echo \"@@@ \$st \$n\"
[ \"\${n:-0}\" -le $off ] || tail -c +$((off + 1)) \"\$l\" | head -c \$((n - $off))" >"$tmp/poll" 2>/dev/null; then
		fails=0
		read -r _ status n <"$tmp/poll" || true
		tail -n +2 "$tmp/poll" | tee -a "$tmp/vm.log" >&2
		if [[ "$n" =~ ^[0-9]+$ ]]; then off="$n"; fi
		[ "$status" = running ] || break
	else
		fails=$((fails + 1))
		[ "$fails" -gt 1 ] || say "lost the connection to the VM; retrying (the release goes on there)"
		[ "$fails" -lt 30 ] || die "no connection to the VM; the release may still run there: $follow"
	fi
	sleep "${RELEASE_POLL_SECONDS:-5}"
done
job_state=done
[ "$status" != lost ] || die "the VM job stopped without an exit status (VM restarted?); see $follow"
[ "$status" = 0 ] || die "the VM job failed (exit $status); its log is above and in ~/$job.log on the VM"
web_rel="$(sed -n 's/.*web: current -> \([^ ]*\).*/\1/p' "$tmp/vm.log" | tail -n 1)"

# 7. Checks from outside.
say "checking $base"
code="$(curl -sS -o /dev/null -w '%{http_code}' --retry 3 --retry-all-errors --max-time 20 "$base/healthz" || true)"
[ "$code" = 200 ] || die "$base/healthz answered ${code:-nothing}, not 200"
curl -fsS --max-time 20 -H 'Cache-Control: no-cache' -o "$tmp/index.html" "$base/"
grep -qF "$entry" "$tmp/index.html" || die "$base/ does not reference the new bundle $entry"

echo
echo "released $tag"
echo "  commit   $short $subject"
echo "  api      $tag (previous: ${keep:-${running:-none}})"
echo "  web      ${web_rel:-?} ($entry)"
if [ -n "$ota_id" ]; then
	echo "  ios ota  update $ota_id, runtime $ota_rt"
else
	echo "  ios ota  off (APP_UPDATES_URL not set)"
fi
