#!/usr/bin/env bash
# Builds the programs that patcc carries, for one platform, from the sources
# in third_party/components.json.
#
# Usage: build.sh TARGET OUT
#
# It runs inside the build system for TARGET and starts no container itself.
# For linux/amd64 that is Debian 11, so that the programs need no newer glibc
# than 2.31. From the top of the repository:
#
#   docker run --rm --platform linux/amd64 \
#       -v "$PWD:/patcc:ro" -v "$PWD/dist/carried:/out" debian:11 bash -c \
#       'cd /patcc/scripts/carried && bash prepare.sh && bash build.sh linux/amd64 /out'
#
# OUT must be absent or an empty folder. It gets each program's files as
# COMPONENT/NAME, manifest.in.json (the manifest for internal/carried/cmd/pack,
# without files) and components.json (a copy of the list it was built from).
# All else happens in a temporary folder, which is removed.
#
# It fails on a TARGET it cannot build for and when any step fails; nothing
# is put into OUT then.

set -euo pipefail

die() {
	echo "build.sh: $*" >&2
	exit 1
}

[ $# -eq 2 ] || die "usage: build.sh TARGET OUT"
target=$1
out=$2
here=$(cd "$(dirname "$0")" && pwd)
list=$here/../../third_party/components.json

case $target in
linux/amd64) ;;
*) die "cannot build for $target yet" ;;
esac
if [ -e "$out" ]; then
	[ -d "$out" ] && [ -z "$(ls -A "$out")" ] || die "$out is there already and is not an empty folder"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/src" "$work/out"

# The programs of the list that this script builds.
programs="hamlib hamlib-tx500mp"

# libusb without udev, which would be one more library to load: it then
# hears of USB devices from the kernel itself.
bash "$here/fetch.sh" libusb "$work/src/libusb"
(
	cd "$work/src/libusb"
	./configure --prefix="$work/libusb" --disable-shared --enable-static --disable-udev
	make -j "$(getconf _NPROCESSORS_ONLN)" install
)

for id in $programs; do
	bash "$here/fetch.sh" "$id" "$work/src/$id"
	LIBUSB=$work/libusb bash "$here/build-hamlib.sh" "$work/src/$id" "$target" "$work/out/$id"
done

# The manifest names the programs and what is inside them. A source inside
# several programs becomes one component for each.
jq --arg target "$target" --arg programs "$programs" '
	($programs | split(" ")) as $programs
	| def component($id; $inside): {
		id: $id,
		name,
		version,
		from: (if .archive then "the source archive of release \(.version)"
			else "commit \(.commit[:10]) (\(.ref)) of \(.git)" end),
		licence,
		source: (.archive // "\(.git)/tree/\(.commit)"),
		inside: $inside,
		built_by: "patcc\u0027s build service",
		note,
		models
	} | with_entries(select(.value != null));
	{
		platform: $target,
		components: [
			.sources[]
			| select(.platforms == null or (.platforms | index($target)))
			| if .inside == null then
				select(.id as $id | $programs | index($id)) | component(.id; null)
			else
				(.inside | length > 1) as $several
				| .inside[] as $program
				| select($programs | index($program))
				| component(if $several then "\(.id)-in-\($program)" else .id end; $program)
			end
		]
	}' "$list" >"$work/out/manifest.in.json"
cp "$list" "$work/out/components.json"

mkdir -p "$out"
cp -R "$work/out/." "$out/"
