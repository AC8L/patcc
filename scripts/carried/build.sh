#!/usr/bin/env bash
# Builds the programs that patcc carries, for one platform, from the sources
# in third_party/components.json.
#
# Usage: build.sh TARGET OUT
#
# It runs inside the build system for TARGET and starts no container itself.
# For Linux that is Debian 11, so that the programs need no newer glibc than
# 2.31: on an x86-64 machine for linux/amd64, and on a 64-bit Arm machine for
# linux/arm64 and for linux/arm, which it compiles for the smaller processor
# (prepare.sh). From the top of the repository:
#
#   docker run --rm --platform linux/arm64 \
#       -v "$PWD:/patcc:ro" -v "$PWD/dist/carried:/out" debian:11 bash -c \
#       'cd /patcc/scripts/carried && bash prepare.sh linux/arm && bash build.sh linux/arm /out'
#
# The workflow names the image by its digest, so that it is always the same.
#
# For macOS that is a Mac with Apple silicon, for both targets: Apple's
# compiler builds for the other processor as well. prepare.sh installs the
# tools there; on a Mac that has them only this is needed:
#
#   bash scripts/carried/build.sh darwin/amd64 dist/carried
#
# Homebrew may have libraries there that Hamlib would take. So on macOS
# everything is built with the system's own programs and the few tools that
# are named below, with none of the caller's settings, and by a compiler that
# looks for libraries only in Apple's (target.sh).
#
# OUT must be absent or an empty folder. It gets each program's files as
# COMPONENT/NAME, manifest.in.json (the manifest for internal/carried/cmd/pack,
# without files), components.json (a copy of the list it was built from) and
# licenses/. That folder holds licenses/ID.txt for the ID of each component of
# the manifest that has no third_party/licenses/ID.txt: a text is in the one
# place or the other. The ID of a Go module is its path, so the text of
# github.com/adrg/xdg is licenses/github.com/adrg/xdg.txt.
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

. "$here/target.sh"
if [ -e "$out" ]; then
	[ -d "$out" ] && [ -z "$(ls -A "$out")" ] || die "$out is there already and is not an empty folder"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/src" "$work/out"

case $target in
darwin/*)
	mkdir "$work/tools" "$work/home"
	for tool in aclocal autoconf autoheader autom4te automake autoreconf glibtoolize jq pkg-config; do
		found=$(command -v "$tool") || die "$tool is not here"
		ln -s "$found" "$work/tools/$tool"
	done
	for name in $(compgen -e); do
		case $name in
		TMPDIR | DEVELOPER_DIR) ;;
		*) unset "$name" ;;
		esac
	done
	export PATH="$work/tools:/usr/bin:/bin:/usr/sbin:/sbin" HOME="$work/home"
	# configure asks only whether Apple's library has a function, not since
	# when. This one came with macOS 27.
	export ac_cv_func_pipe2=no
	;;
esac

# The programs of the list that this script builds.
hamlibs="hamlib hamlib-tx500mp"
programs="$hamlibs pat"

# libusb without udev, which would be one more library to load: it then
# hears of USB devices from the kernel itself.
bash "$here/fetch.sh" libusb "$work/src/libusb"
(
	cd "$work/src/libusb"
	./configure CC="$cc" ${host:+--host="$host"} --prefix="$work/libusb" --disable-shared --enable-static --disable-udev
	make -j "$(getconf _NPROCESSORS_ONLN)" install
)

for id in $hamlibs; do
	bash "$here/fetch.sh" "$id" "$work/src/$id"
	LIBUSB=$work/libusb bash "$here/build-hamlib.sh" "$work/src/$id" "$target" "$work/out/$id"
done

bash "$here/fetch.sh" pat "$work/src/pat"
# Go reads the version of Pat's own module from the tag, as in any clone.
git -C "$work/src/pat" tag "$(jq -r '.sources[] | select(.id == "pat") | .ref' "$list" | tr -d '\r')"
bash "$here/build-pat.sh" "$work/src/pat" "$target" "$work/pat"
mkdir "$work/out/pat"
cp "$work/pat/pat" "$work/out/pat/pat"
cp -R "$work/pat/licenses" "$work/out/licenses"

# The manifest names the programs and what is inside them. A source inside
# several programs becomes one component for each. What is inside pat besides
# the sources of the list is in modules.txt.
jq --rawfile modules "$work/pat/modules.txt" --arg target "$target" --arg programs "$programs" '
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
		components: ([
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
		] + [
			$modules | rtrimstr("\n") | split("\n")[] | split("\t") | {
				id: .[0],
				name: .[1],
				version: .[2],
				from: .[4],
				licence: .[3],
				source: .[5],
				inside: "pat",
				built_by: "patcc\u0027s build service",
				note: .[6]
			} | with_entries(select(.value != ""))
		])
	}' "$list" >"$work/out/manifest.in.json"

# Each component has its licence text, in one of the two places.
texts=$here/../../third_party/licenses
jq -r '.components[].id' "$work/out/manifest.in.json" | tr -d '\r' >"$work/ids"
while IFS= read -r id; do
	source=${id%%-in-*}
	if [ "$source" != "$id" ] && [ -f "$texts/$source.txt" ]; then
		cp "$texts/$source.txt" "$work/out/licenses/$id.txt"
	fi
	if [ -f "$texts/$id.txt" ]; then
		[ ! -e "$work/out/licenses/$id.txt" ] || die "$id has two licence texts"
	else
		[ -s "$work/out/licenses/$id.txt" ] || die "$id has no licence text"
	fi
done <"$work/ids"
cp "$list" "$work/out/components.json"

mkdir -p "$out"
cp -R "$work/out/." "$out/"
