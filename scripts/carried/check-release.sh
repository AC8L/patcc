#!/usr/bin/env bash
# Says whether the files of a release hold what the licences of the carried
# programs ask for.
#
# Usage: check-release.sh FILES MANIFEST...
#
# FILES is the folder with all that will be published. Each MANIFEST is what
# "patcc components --json" printed for the patcc of one of its archives, so
# it is about the programs that are really in there.
#
# It names all that it finds missing and exits 1
#
#   - when the archive for a manifest's platform is not there once, or lacks
#     THIRD-PARTY.md or the licence text of a component,
#   - when an archive has no manifest,
#   - when a component under the GPL or the LGPL, alone or with other
#     licences, has no source archive among the files (sources.sh).
#
# Needs jq, tar, and unzip for the archives for Windows.

set -euo pipefail

say() { echo "check-release.sh: $*" >&2; }

[ $# -ge 2 ] && [ -d "$1" ] && [ -f "$2" ] || {
	say "usage: check-release.sh FILES MANIFEST..."
	exit 1
}
files=$1
shift
here=$(cd "$(dirname "$0")" && pwd)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
: >"$work/archives"
: >"$work/sources"
failed=0
missing() {
	say "$*"
	failed=1
}

for manifest in "$@"; do
	if ! platform=$(jq -er 'select(.components | length > 0) | .platform' "$manifest") ||
		! jq -r '.components[].id' "$manifest" >"$work/ids" ||
		! jq -r -L "$here" 'include "source-archive";
			.components[] | select(.licence | needs_source_archive)
			| source_archive(.id; .version; .source)' "$manifest" >>"$work/sources"; then
		missing "$manifest cannot be read as a manifest"
		continue
	fi

	archive=
	count=0
	for found in "$files"/patcc-*-"${platform%/*}-${platform#*/}".*; do
		[ -f "$found" ] || continue
		archive=$found
		count=$((count + 1))
	done
	if [ "$count" -ne 1 ]; then
		missing "there are $count archives for $platform, not one"
		continue
	fi
	name=${archive##*/}
	echo "$name" >>"$work/archives"
	case $name in
	*.zip) unzip -Z1 "$archive" ;;
	*) tar -tzf "$archive" ;;
	esac >"$work/inside" || {
		missing "$name cannot be read"
		continue
	}
	grep -qxF THIRD-PARTY.md "$work/inside" || missing "$name lacks THIRD-PARTY.md"
	while IFS= read -r id; do
		grep -qxF "licenses/$id.txt" "$work/inside" || missing "$name lacks licenses/$id.txt"
	done <"$work/ids"
	echo "$name: $(grep -c . "$work/ids") components"
done

for archive in "$files"/patcc-*; do
	grep -qxF "${archive##*/}" "$work/archives" || missing "${archive##*/} has no manifest"
done

LC_ALL=C sort -u "$work/sources" >"$work/wanted"
while IFS= read -r name; do
	if [ -s "$files/$name" ]; then
		echo "$name"
	else
		missing "the source archive $name is not there"
	fi
done <"$work/wanted"

exit "$failed"
