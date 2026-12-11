#!/bin/sh
# Shared setup for backup.sh and restore.sh. Sourced, not run.
#
# Postgres: the standard libpq variables PGHOST, PGPORT, PGUSER, PGPASSWORD,
# PGDATABASE (compose.prod.yml sets them).
# Storage (S3-compatible, configured for rclone through the environment).
# Optional: with BACKUP_S3_ACCESS_KEY_ID or BACKUP_S3_BUCKET empty the scripts
# run local-only (dumps stay in the `backups` volume, nothing is uploaded);
# set both and the other two to turn off-site storage on:
#   BACKUP_S3_ENDPOINT           https://<account id>.r2.cloudflarestorage.com
#   BACKUP_S3_ACCESS_KEY_ID      R2 API token's access key id
#   BACKUP_S3_SECRET_ACCESS_KEY  R2 API token's secret
#   BACKUP_S3_BUCKET             bucket name, for example myfantasyprem-backups
#   BACKUP_S3_PROVIDER           Cloudflare (default) or Minio (local tests)
#   BACKUP_S3_PREFIX             folder inside the bucket (default postgres)
#   BACKUP_LOCAL_DIR             where dumps are kept (default /backups)

set -eu

: "${PGHOST:?PGHOST is not set}"
: "${PGUSER:?PGUSER is not set}"
: "${PGDATABASE:?PGDATABASE is not set}"
# Off-site storage is on only when both the key id and the bucket are set.
# Half a configuration (a secret without its key id, or a key id without a
# bucket) is a mistake, not a choice: fail rather than quietly stay local.
half=false
if [ -n "${BACKUP_S3_SECRET_ACCESS_KEY:-}" ] && [ -z "${BACKUP_S3_ACCESS_KEY_ID:-}" ]; then half=true; fi
if [ -n "${BACKUP_S3_ACCESS_KEY_ID:-}" ] && [ -z "${BACKUP_S3_BUCKET:-}" ]; then half=true; fi
if [ "$half" = true ]; then
	printf '%s\n' "R2 is half configured: set BACKUP_S3_ACCESS_KEY_ID, BACKUP_S3_SECRET_ACCESS_KEY and BACKUP_S3_BUCKET, or none of them" >&2
	exit 1
fi
if [ -n "${BACKUP_S3_ACCESS_KEY_ID:-}" ] && [ -n "${BACKUP_S3_BUCKET:-}" ]; then
	REMOTE_ENABLED=true
	: "${BACKUP_S3_ENDPOINT:?BACKUP_S3_ENDPOINT is not set}"
	: "${BACKUP_S3_SECRET_ACCESS_KEY:?BACKUP_S3_SECRET_ACCESS_KEY is not set}"

	# Everything is configured through the environment; an empty config file
	# keeps rclone from looking for one.
	export RCLONE_CONFIG=/tmp/rclone.conf
	: >"$RCLONE_CONFIG"
	export RCLONE_CONFIG_REMOTE_TYPE=s3
	export RCLONE_CONFIG_REMOTE_PROVIDER="${BACKUP_S3_PROVIDER:-Cloudflare}"
	export RCLONE_CONFIG_REMOTE_ENDPOINT="$BACKUP_S3_ENDPOINT"
	export RCLONE_CONFIG_REMOTE_ACCESS_KEY_ID="$BACKUP_S3_ACCESS_KEY_ID"
	export RCLONE_CONFIG_REMOTE_SECRET_ACCESS_KEY="$BACKUP_S3_SECRET_ACCESS_KEY"
	export RCLONE_CONFIG_REMOTE_REGION=auto
	# R2 tokens scoped to one bucket cannot create or list buckets.
	export RCLONE_CONFIG_REMOTE_NO_CHECK_BUCKET=true
	export RCLONE_CONFIG_REMOTE_ENV_AUTH=false
	REMOTE="remote:${BACKUP_S3_BUCKET}/${BACKUP_S3_PREFIX:-postgres}"
else
	REMOTE_ENABLED=false
	REMOTE=
fi
LOCAL_DIR="${BACKUP_LOCAL_DIR:-/backups}"
mkdir -p "$LOCAL_DIR"

log() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" >&2; }
