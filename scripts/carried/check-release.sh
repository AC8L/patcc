#!/usr/bin/env bash
# Says whether the archives of a release are one for each platform, and whether
# each holds the notices and the licence texts of what is in it.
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
#   - when a manifest lacks a program that third_party/components.json has for
#     its platform, or has one that the list does not have for it. This is about
#     the programs that the list names platforms for, as XARA. A manifest that
#     lacks one comes from programs that were built before it was in the list,
#   - when the archive for a manifest's platform is not there once, or lacks
#     THIRD-PARTY.md or the licence text of a component, or for Rust's standard
#     library the Rust project's list of what is in it,
#   - when it lacks a licence text for patcc itself: that of the Go that built
#     it, those of its page, or one that its THIRD-PARTY.md names,
#   - when the AppImage that an archive for a platform of
#     third_party/appimages.txt goes with is not there, cannot be read, holds
#     another patcc than the archive, or lacks the part of THIRD-PARTY.md on
#     the AppImage runtime, that runtime's licence text, or a licence text that
#     the archive has,
#   - when there is an AppImage that no archive and line of that list ask for,
#   - when an archive has no manifest.
#
# For each archive it prints how many components are in it, and with which of
# those programs it is and without which.
#
# Needs jq, tar, and unzip for the archives for Windows.
# Needs unsquashfs, of squashfs-tools, to look into the AppImages. It does not
# run them.

set -euo pipefail

say() { echo "check-release.sh: $*" >&2; }

[ $# -ge 2 ] && [ -d "$1" ] && [ -f "$2" ] || {
	say "usage: check-release.sh FILES MANIFEST..."
	exit 1
}
command -v unsquashfs >/dev/null || {
	say "unsquashfs is not here, which is needed to look into the AppImages: install squashfs-tools"
	exit 1
}
files=$1
shift
third_party=$(cd "$(dirname "$0")" && pwd)/../../third_party
platforms=$third_party/platforms.txt
appimages=$third_party/appimages.txt

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
: >"$work/archives"
: >"$work/platforms"
failed=0
missing() {
	say "$*"
	failed=1
}

# offset FILE prints where the ELF file at the front of FILE ends, which is
# where the files of an AppImage begin: after its section table. The table's
# place is the number at byte 40, the size of an entry that at byte 58 and the
# number of entries that at byte 60. od reads them in the order of the machine
# it runs on, and they are little-endian, as are the machines that run this.
offset() {
	local table size count
	table=$(od -An -tu8 -j40 -N8 "$1") &&
		size=$(od -An -tu2 -j58 -N2 "$1") &&
		count=$(od -An -tu2 -j60 -N2 "$1") &&
		echo $((table + size * count))
}

# check_appimage APPIMAGE ARCHIVE names what APPIMAGE lacks of what ARCHIVE
# holds, whose list of files is in $work/inside. It unpacks APPIMAGE, so that
# it need not run it.
check_appimage() {
	local name=${1##*/} start text
	local doc=usr/share/doc/patcc
	rm -rf "$work/appdir"
	if ! start=$(offset "$1") ||
		! unsquashfs -n -o "$start" -d "$work/appdir" "$1" >/dev/null; then
		missing "$name cannot be read"
		return
	fi
	if ! tar -xzOf "$2" patcc >"$work/patcc" || ! cmp -s "$work/patcc" "$work/appdir/usr/bin/patcc"; then
		missing "$name does not hold the patcc of ${2##*/}"
	fi
	grep -qxF '## The AppImage runtime' "$work/appdir/$doc/THIRD-PARTY.md" 2>/dev/null ||
		missing "$name does not say what the AppImage runtime is"
	{
		grep '^licenses/.*[^/]$' "$work/inside" || true
		echo licenses/appimage-runtime.txt
	} >"$work/texts"
	# A source of the list that is inside the runtime has its own part there.
	local id title
	while IFS=$'\t' read -r id title; do
		grep -qxF "### $title" "$work/appdir/$doc/THIRD-PARTY.md" 2>/dev/null ||
			missing "$name does not name $id, which is inside the AppImage runtime"
		echo "licenses/$id.txt" >>"$work/texts"
	done <"$work/parts"
	while IFS= read -r text; do
		[ -f "$work/appdir/$doc/$text" ] || missing "$name lacks $doc/$text"
	done <"$work/texts"
}

# What the list has inside the AppImage runtime: its id, and its name and
# version as the notices of an AppImage give them.
jq -r '.sources[] | select(.inside // [] | index("appimage-runtime")) | "\(.id)\t\(.name) \(.version)"' \
	"$third_party/components.json" | tr -d '\r' >"$work/parts"

# The programs that are not built for every platform. A source with "inside" is
# a part of a program and not one itself.
jq -r '.sources[] | select(.inside == null and .platforms != null) | .id' \
	"$third_party/components.json" >"$work/programs"

for manifest in "$@"; do
	if ! platform=$(jq -er 'select(.components | length > 0) | .platform' "$manifest") ||
		! jq -r '.components[].id' "$manifest" >"$work/ids"; then
		missing "$manifest cannot be read as a manifest"
		continue
	fi

	echo "$platform" >>"$work/platforms"

	programs=
	while IFS= read -r id; do
		wanted=$(jq -r --arg id "$id" --arg platform "$platform" \
			'.sources[] | select(.id == $id) | .platforms | index($platform) != null' "$third_party/components.json")
		if grep -qxF "$id" "$work/ids"; then
			programs="$programs, with $id"
			[ "$wanted" = true ] || missing "$platform has $id, which the list does not have for it"
		else
			programs="$programs, without $id"
			[ "$wanted" = false ] || missing "$platform lacks $id, which the list has for it"
		fi
	done <"$work/programs"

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
	# The AppImage's name has the version of the archive's and the processor's
	# name of appimages.txt. A platform without a line there gets none.
	appimage=
	processor=$(awk -v target="$platform" '$1 == target { print $2 }' "$appimages")
	if [ -n "$processor" ]; then
		version=${name#patcc-}
		appimage=patcc-${version%-"${platform%/*}-${platform#*/}".*}-$processor.AppImage
		echo "$appimage" >>"$work/archives"
	fi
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
		if grep -qxF rust-standard-library "$work/ids"; then echo licenses/rust/COPYRIGHT-library.html; fi
		grep -o '](licenses/patcc/[^)]*)' "$work/notices" | sed 's/^](//; s/)$//' || true
	} | LC_ALL=C sort -u >"$work/texts"
	while IFS= read -r text; do
		grep -qxF "$text" "$work/inside" || missing "$name lacks $text"
	done <"$work/texts"
	echo "$name: $(grep -c . "$work/ids") components$programs"
	if [ -z "$appimage" ]; then
		continue
	elif [ -f "$files/$appimage" ]; then
		check_appimage "$files/$appimage" "$archive"
	else
		missing "there is no $appimage, which goes with $name"
	fi
done

while IFS= read -r platform; do
	count=$(grep -cxF "$platform" "$work/platforms") || true
	[ "$count" -eq 1 ] || missing "there are $count manifests for $platform, not one"
done <"$platforms"
while IFS= read -r platform; do
	grep -qxF "$platform" "$platforms" || missing "patcc is not built for $platform"
done <"$work/platforms"

# An AppImage that was not asked for has no manifest to be told of.
for found in "$files"/*.AppImage; do
	[ -f "$found" ] || continue
	grep -qxF "${found##*/}" "$work/archives" && continue
	missing "${found##*/} is an AppImage that no archive and line of appimages.txt ask for"
	echo "${found##*/}" >>"$work/archives"
done
for archive in "$files"/patcc-*; do
	grep -qxF "${archive##*/}" "$work/archives" || missing "${archive##*/} has no manifest"
done

exit "$failed"
