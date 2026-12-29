#!/usr/bin/env bash
# Builds the programs that patcc carries, for one platform, from the sources
# in third_party/components.json.
#
# Usage: build.sh [--without-hamlib] [--without-pat] [--without-xara] TARGET OUT
#
# --without-hamlib leaves both Hamlibs out, --without-pat leaves Pat out, and
# --without-xara leaves XARA out; the manifest then names only what was built.
# XARA is built only for the platforms that the list has it for. The variable
# PATCC_BUILT_BY says who builds, for the manifest; without it that is patcc's
# build service. With PATCC_XARA_TESTS=1 XARA's own tests run too
# (build-xara.sh).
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
# For windows/amd64 and windows/386 it is the same Debian, on either machine, but
# for windows/386 on an x86-64 one only (build-pat.sh): its MinGW-w64 compiler
# builds the Hamlibs, and Go builds Pat. The Hamlib project builds its own
# releases for Windows with the same kind of compiler, of a newer Debian.
#
# For windows/arm64 it is Debian 13 on an x86-64 machine: llvm-mingw, a compiler
# of the list that prepare.sh fetches, builds the Hamlibs, and Go builds Pat:
#
#   docker run --rm --platform linux/amd64 \
#       -v "$PWD:/patcc:ro" -v "$PWD/dist/carried:/out" debian:13 bash -c \
#       'cd /patcc/scripts/carried && bash prepare.sh windows/arm64 && bash build.sh windows/arm64 /out'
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
# github.com/adrg/xdg is licenses/github.com/adrg/xdg.txt, and that of a Rust
# crate is crates.io/ and its name. licenses/pat-web/ has the notices of the
# libraries in Pat's web page (build-pat.sh), and licenses/rust/ the list of
# what Rust's standard library holds (build-xara.sh).
# All else happens in a temporary folder, which is removed.
#
# A Hamlib is built as it was released, but for the patches that the list has
# for it and for TARGET. The note of each is in the manifest then.
#
# It fails on a TARGET it cannot build for, when a text of
# third_party/licenses/ is not the one in the source that was fetched, when a
# patch does not fit, and when any step fails; nothing is put into OUT then.

set -euo pipefail

# git, when it runs a script itself, as in a hook, names its own repository in
# these. They would go before the folder that git is told to work in here.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_COMMON_DIR GIT_NAMESPACE

die() {
	echo "build.sh: $*" >&2
	exit 1
}

hamlibs="hamlib hamlib-tx500mp"
pat=pat
xara=xara
while [ $# -gt 0 ]; do
	case $1 in
	--without-hamlib) hamlibs= ;;
	--without-pat) pat= ;;
	--without-xara) xara= ;;
	-*) die "knows no option $1" ;;
	*) break ;;
	esac
	shift
done
[ $# -eq 2 ] || die "usage: build.sh [--without-hamlib] [--without-pat] [--without-xara] TARGET OUT"
[ -n "$hamlibs$pat$xara" ] || die "nothing is left to build"
# Read here: for macOS the variables of the caller are dropped below.
built_by=${PATCC_BUILT_BY:-patcc\'s build service}
xara_tests=${PATCC_XARA_TESTS:-}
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

# The list says which platforms XARA is built for.
if [ -n "$xara" ]; then
	xara=$(jq -r --arg target "$target" '
		.sources[] | select(.id == "xara") | select(.platforms | index($target)) | .id' "$list" | tr -d '\r')
	[ -n "$hamlibs$pat$xara" ] || die "nothing is left to build: the list has no XARA for $target"
fi

# The programs of the list that this script builds. The lists are several words.
# shellcheck disable=SC2086
programs=$(printf '%s\n' $hamlibs $pat $xara | paste -s -d ' ' -)

# The texts of third_party/licenses/ are kept by hand. Each is compared with the
# source that it is for (kept.sh); modules.sh does so for go-legacy-win7.
texts=$here/../../third_party/licenses

# llvm-mingw came ready built, so its text is compared with the folder of the
# compiler that is in use.
if [ -n "$hamlibs" ] && [ "$target" = windows/arm64 ]; then
	bash "$here/kept.sh" "$texts/llvm-mingw.txt" "$(dirname "$(dirname "$(readlink -f "$(command -v "${tools}gcc")")")")"
fi

# libusb without udev, which would be one more library to load: it then
# hears of USB devices from the kernel itself.
if [ -n "$hamlibs" ]; then
	bash "$here/fetch.sh" libusb "$work/src/libusb"
	bash "$here/kept.sh" "$texts/libusb.txt" "$work/src/libusb" COPYING
	(
		cd "$work/src/libusb"
		./configure CC="$cc${guards:+ $guards}" ${host:+--host="$host"} --prefix="$work/libusb" --disable-shared --enable-static --disable-udev
		make -j "$(getconf _NPROCESSORS_ONLN)" install
	)
fi

for id in $hamlibs; do
	bash "$here/fetch.sh" "$id" "$work/src/$id"
	bash "$here/kept.sh" "$texts/$id.txt" "$work/src/$id"
	jq -r --arg id "$id" --arg target "$target" '
		.sources[] | select(.id == $id) | .patches[]? | select(.platforms | index($target)) | .file' "$list" |
		tr -d '\r' >"$work/patches"
	while IFS= read -r file; do
		[ -f "$here/../../$file" ] || die "$file is not there"
		# -N: a change that is there already is an error and not a question.
		# -F 0: the lines around a change must be the source's own. GNU patch
		# would otherwise put a change in beside lines that differ.
		(cd "$work/src/$id" && patch -p1 -s -N -F 0) <"$here/../../$file" ||
			die "$file does not fit the source of $id; a newer release may have the change already"
	done <"$work/patches"
	LIBUSB=$work/libusb bash "$here/build-hamlib.sh" "$work/src/$id" "$target" "$work/out/$id"
done

# What is inside pat besides the sources of the list; nothing without Pat.
modules=$work/modules.txt
: >"$modules"
mkdir "$work/out/licenses"
if [ -n "$pat" ]; then
	bash "$here/fetch.sh" pat "$work/src/pat"
	bash "$here/kept.sh" "$texts/pat.txt" "$work/src/pat" LICENSE
	# Go reads the version of Pat's own module from the tag, as in any clone.
	git -C "$work/src/pat" tag "$(jq -r '.sources[] | select(.id == "pat") | .ref' "$list" | tr -d '\r')"
	bash "$here/build-pat.sh" "$work/src/pat" "$target" "$work/pat"
	mkdir "$work/out/pat"
	cp "$work/pat/pat$exe" "$work/out/pat/pat$exe"
	cp -R "$work/pat/licenses/." "$work/out/licenses/"
	cp "$work/pat/modules.txt" "$modules"
fi

# What is inside xara; nothing without XARA.
crates=$work/crates.txt
: >"$crates"
if [ -n "$xara" ]; then
	bash "$here/fetch.sh" xara "$work/src/xara"
	bash "$here/kept.sh" "$texts/xara.txt" "$work/src/xara" LICENSE
	PATCC_XARA_TESTS=$xara_tests bash "$here/build-xara.sh" "$work/src/xara" "$target" "$work/xara"
	mkdir "$work/out/xara"
	cp "$work/xara/xara" "$work/out/xara/xara"
	cp -R "$work/xara/licenses/." "$work/out/licenses/"
	cp "$work/xara/crates.txt" "$crates"
fi

# Of the compiler's runtime, a program for Windows holds more than one for
# another system: MinGW-w64's start of a program, its C functions and its
# thread library. Their licences ask for a notice in every copy. So the
# package that they come from is a component of each program that a C compiler
# made, and Debian's copyright file for it, which holds all the texts, is the
# licence text. GCC's own part, libgcc, needs no notice: its licence has an
# exception for programs that were compiled with it. For windows/arm64 the
# runtime is that of llvm-mingw, which is a source of the list like the others.
runtime=
runtime_version=
case $target in
windows/amd64 | windows/386)
	for library in libmingw32.a libmingwex.a libmsvcrt.a libpthread.a; do
		# $cc is several words.
		# shellcheck disable=SC2086
		found=$(dpkg-query -S "$(readlink -f "$($cc -print-file-name=$library)")") || die "no package has $library"
		[ -z "$runtime" ] || [ "$runtime" = "${found%%:*}" ] || die "the runtime comes from $runtime and ${found%%:*}"
		runtime=${found%%:*}
	done
	runtime_version=$(dpkg-query -W -f '${Version}' "$runtime")
	# A person has read the licences of this version only. They are named below.
	[ "$runtime_version" = 8.0.0-1 ] || die "the licences of $runtime $runtime_version have not been looked at"
	for id in $hamlibs; do
		cp "/usr/share/doc/$runtime/copyright" "$work/out/licenses/mingw-w64-in-$id.txt"
	done
	;;
esac

# The manifest names the programs and what is inside them. A source inside
# several programs becomes one component for each. What is inside pat besides
# the sources of the list is in modules.txt, and what is inside xara in
# crates.txt, with the same columns.
jq --rawfile modules "$modules" --rawfile crates "$crates" --arg target "$target" --arg programs "$programs" --arg built_by "$built_by" \
	--arg hamlibs "$hamlibs" --arg runtime "$runtime" --arg runtime_version "$runtime_version" '
	($programs | split(" ")) as $programs
	| def component($id; $inside): {
		id: $id,
		name,
		version,
		from: (if .toolchain then "release \(.version), the archive for x86-64 Linux"
			elif .archive then "the source archive of release \(.version)"
			else "commit \(.commit[:10]) (\(.ref)) of \(.git)" end),
		licence,
		source: (.archive // "\(.git)/tree/\(.commit)"),
		inside: $inside,
		built_by: (.built_by // $built_by),
		# The note of the source, and of each patch that it was built with.
		note: ([.note, (.patches[]? | select(.platforms | index($target)) | .note)]
			| map(values) | if . == [] then null else join("; ") end),
		models
	} | with_entries(select(.value != null));
	def parts($lines; $inside):
		$lines | rtrimstr("\n") | select(. != "") | split("\n")[] | split("\t") | {
			id: .[0],
			name: .[1],
			version: .[2],
			from: .[4],
			licence: .[3],
			source: .[5],
			inside: $inside,
			built_by: $built_by,
			note: .[6]
		} | with_entries(select(.value != ""));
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
			parts($modules; "pat"), parts($crates; "xara")
		] + [
			select($runtime != "") | $hamlibs | split(" ")[] | {
				id: "mingw-w64-in-\(.)",
				name: "MinGW-w64 runtime and winpthreads",
				version: $runtime_version,
				from: "the package \($runtime) \($runtime_version) of Debian 11",
				licence: "ZPL-2.1 AND MIT AND BSD-3-Clause AND BSD-2-Clause AND ISC AND LicenseRef-Lucent AND LicenseRef-David-Gay",
				source: "https://snapshot.debian.org/package/mingw-w64/\($runtime_version)/",
				inside: .,
				built_by: "Debian",
				note: "the licence line names the main licences only; the text is Debian\u0027s whole copyright file for the package"
			}
		])
	}' "$list" >"$work/out/manifest.in.json"

# Each component has its licence text, in one of the two places.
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
