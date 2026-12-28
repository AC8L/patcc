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
#   - when the manifests are not one for each platform of
#     third_party/platforms.txt,
#   - when the archive for a manifest's platform is not there once, or lacks
#     THIRD-PARTY.md or the licence text of a component,
#   - when it lacks a licence text for patcc itself: that of the Go that built
#     it, those of its page, or one that its THIRD-PARTY.md names,
#   - when an archive has no manifest,
#   - when a component that needs a source archive (source-archive.jq) has none
#     among the files (sources.sh).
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
platforms=$here/../../third_party/platforms.txt

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
: >"$work/archives"
: >"$work/sources"
: >"$work/platforms"
failed=0
missing() {
	say "$*"
	failed=1
}

for manifest in "$@"; do
	if ! platform=$(jq -er 'select(.components | length > 0) | .platform' "$manifest") ||
		! jq -r '.components[].id' "$manifest" >"$work/ids" ||
		! jq -r -L "$here" 'include "source-archive";
			.components as $all | $all[] | select(needs_source_archive($all))
			| source_archive(.id; .version; .source)' "$manifest" >>"$work/sources"; then
		missing "$manifest cannot be read as a manifest"
		continue
	fi

	echo "$platform" >>"$work/platforms"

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

	# patcc itself is not in the manifest. THIRD-PARTY.md was made from what the
	# built patcc holds. The texts that every patcc needs are asked for by name.
	case $name in
	*.zip) unzip -p "$archive" THIRD-PARTY.md ;;
	*) tar -xzOf "$archive" THIRD-PARTY.md ;;
	esac >"$work/notices" 2>/dev/null || : >"$work/notices"
	grep -qxF '## Inside patcc itself' "$work/notices" || missing "$name does not say what is inside patcc itself"
	library=go-standard-library
	[ "$platform" != windows/386 ] || library=go-legacy-win7
	{
		printf 'licenses/patcc/%s\n' "$library.txt" page/PAT-LICENSE page/PAT-WEB-LICENSES.md
		grep -o '](licenses/patcc/[^)]*)' "$work/notices" | sed 's/^](//; s/)$//' || true
	} | LC_ALL=C sort -u >"$work/texts"
	while IFS= read -r text; do
		grep -qxF "$text" "$work/inside" || missing "$name lacks $text"
	done <"$work/texts"
	echo "$name: $(grep -c . "$work/ids") components"
done

while IFS= read -r platform; do
	count=$(grep -cxF "$platform" "$work/platforms") || true
	[ "$count" -eq 1 ] || missing "there are $count manifests for $platform, not one"
done <"$platforms"
while IFS= read -r platform; do
	grep -qxF "$platform" "$platforms" || missing "patcc is not built for $platform"
done <"$work/platforms"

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
