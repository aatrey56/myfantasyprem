#!/bin/sh
# Copies over-the-air updates (an `npm run updates:publish -- --dir` output:
# <runtime version>/<update id>/) into the API's updates directory, then
# keeps the newest KEEP updates of each runtime version it touched, by
# createdAt as updates-publish does. `deploy.sh updates` runs it in a
# throwaway busybox container (the API image has no shell):
#
#   updates-sync.sh SRC DEST OWNER [KEEP]     OWNER as uid:gid, KEEP 5 by default
#
# Each update appears in one rename and the API skips folders that are not
# update ids, so it never serves half an update. Updates already in DEST
# stay as they are.
set -eu

src="${1:?usage: updates-sync.sh SRC DEST OWNER [KEEP]}"
dest="${2:?usage: updates-sync.sh SRC DEST OWNER [KEEP]}"
owner="${3:?usage: updates-sync.sh SRC DEST OWNER [KEEP]}"
keep="${4:-5}"
case "$keep" in '' | *[!0-9]* | 0) echo "updates-sync: KEEP must be at least 1" >&2 && exit 1 ;; esac

is_runtime() { printf '%s' "$1" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$' && case "$1" in *..*) false ;; esac; }
is_id() { printf '%s' "$1" | grep -Eq '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'; }
# created DIR: the update's createdAt (ISO 8601, sorts as text), 0 when unreadable.
created() {
	c="$(sed -n 's/.*"createdAt": *"\([^"]*\)".*/\1/p' "$1/update.json" 2>/dev/null | head -n 1)"
	echo "${c:-0}"
}

added=0
for r in "$src"/*; do
	[ -d "$r" ] || continue
	rt="$(basename "$r")"
	is_runtime "$rt" || {
		echo "updates-sync: skipping $rt (not a runtime version)" >&2
		continue
	}
	mkdir -p "$dest/$rt"
	chown "$owner" "$dest/$rt"
	chmod 755 "$dest/$rt"
	for u in "$r"/*; do
		id="$(basename "$u")"
		[ -d "$u" ] && is_id "$id" && [ -f "$u/update.json" ] || continue
		if [ -e "$dest/$rt/$id" ]; then
			echo "kept $rt/$id (already there)"
			continue
		fi
		tmp="$dest/$rt/.tmp-$id"
		rm -rf "$tmp"
		cp -R "$u" "$tmp"
		chown -R "$owner" "$tmp"
		chmod -R a+rX "$tmp"
		mv "$tmp" "$dest/$rt/$id"
		echo "added $rt/$id"
		added=$((added + 1))
	done
	for u in "$dest/$rt"/*; do
		id="$(basename "$u")"
		[ -d "$u" ] && is_id "$id" || continue
		echo "$(created "$u") $id"
	done | sort -r | tail -n +"$((keep + 1))" | while read -r _ id; do
		rm -rf "${dest:?}/$rt/$id"
		echo "removed $rt/$id"
	done
done
echo "$added update(s) added"
