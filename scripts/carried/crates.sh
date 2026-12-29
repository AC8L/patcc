#!/usr/bin/env bash
# Names the Rust crates that cargo compiles into XARA, and gathers their
# licence texts.
#
# Usage: crates.sh SRC TRIPLE FEATURES OUT
#
# SRC is XARA's source with its vendor archive unpacked in it, as vendor/.
# TRIPLE is Rust's name of the system that the program is built for, and
# FEATURES are the features it is built with. OUT must be absent or an empty
# folder. It gets
#
#   crates.txt   each crate, one on each line, sorted by name, with tabs
#                between id, name, version, licence, from, source and note,
#                the columns of modules.txt
#   licenses/    the licence text of each, as crates.io/NAME.txt
#
# The crates are those that cargo tree names for that system, without those
# that only build the program. XARA's own crates, in SRC/crates/, are not
# named.
#
# The rule: every crate inside is offered under MIT, alone or as one of
# several licences, and patcc takes it under MIT. The text is the crate's
# LICENSE-MIT, else LICENSE-MIT.md, else LICENSE, and licence.sh must know it
# as MIT. The Apache texts are not read.
#
# What a person has looked at is listed in one place, below.
#
# It fails, names the crate and puts nothing into OUT when cargo fails; for a
# crate or a version that nobody has looked at; when cargo gives another
# licence than the one looked at; when the crate in vendor/ has another
# version; when the MIT text is missing or is not MIT; and when cargo names a
# crate in a folder that is not in SRC/crates/.
#
# Needs cargo on the PATH.

set -euo pipefail

die() {
	echo "crates.sh: $*" >&2
	exit 1
}

[ $# -eq 4 ] || die "usage: crates.sh SRC TRIPLE FEATURES OUT"
src=$1
triple=$2
features=$3
out=$4
here=$(cd "$(dirname "$0")" && pwd)
[ -d "$src/vendor" ] || die "no vendor folder in $src"
# cargo names a folder by where it really is.
src=$(cd "$src" && pwd -P)
if [ -e "$out" ]; then
	[ -d "$out" ] && [ -z "$(ls -A "$out")" ] || die "$out is there already and is not an empty folder"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/out"

(cd "$src" && cargo tree --locked --offline -p xara --no-default-features --features "$features" \
	--target "$triple" -e normal --prefix none --format '{p}|{l}') >"$work/tree" || die "cargo tree failed"

# One line for each crate: name, version and what cargo says of its licence.
: >"$work/crates"
while IFS= read -r line; do
	# cargo marks a crate that it has named before.
	line=${line% (\*)}
	[ -n "$line" ] || continue
	package=${line%|*}
	offered=${line##*|}
	read -r name version rest <<<"$package"
	version=${version#v}
	case $rest in
	"($src/crates/"*) continue ;;
	*/*) die "$name $version: cargo names it in a folder that is not XARA's own: $rest" ;;
	esac
	printf '%s\t%s\t%s\n' "$name" "$version" "$offered" >>"$work/crates"
done <"$work/tree"
[ -s "$work/crates" ] || die "cargo names no crate inside XARA"
LC_ALL=C sort -u "$work/crates" >"$work/sorted"

while IFS=$'\t' read -r name version offered; do
	# What a person has looked at, each for one version of one crate only: the
	# licences that it is offered under.
	case "$name $version" in
	"adler2 2.0.1") looked="0BSD OR MIT OR Apache-2.0" ;;
	"alsa-sys 0.3.1") looked="MIT" ;;
	"libc 0.2.191" | "num-complex 0.4.6" | "num-integer 0.1.47" | "num-traits 0.2.19" | \
		"primal-check 0.3.4" | "rustfft 6.4.1" | "strength_reduce 0.2.4" | "transpose 0.2.3")
		looked="MIT OR Apache-2.0"
		;;
	"miniz_oxide 0.8.9") looked="MIT OR Zlib OR Apache-2.0" ;;
	*) die "$name $version: nobody has looked at it; read its licence, then add it to this script" ;;
	esac
	[ "$offered" = "$looked" ] ||
		die "$name $version: cargo says \"$offered\", and \"$looked\" is what was looked at"

	vendored=$src/vendor/$name
	found=$(awk -F '"' '/^\[/ { package = $0 == "[package]" }
		package && /^version[ \t]*=/ { print $2 }' "$vendored/Cargo.toml") ||
		die "$name $version: cannot read $vendored/Cargo.toml"
	[ "$found" = "$version" ] || die "$name $version: vendor/$name is version \"$found\""

	text=
	for file in LICENSE-MIT LICENSE-MIT.md LICENSE; do
		if [ -f "$vendored/$file" ]; then
			text=$file
			break
		fi
	done
	[ -n "$text" ] || die "$name $version: no MIT text in vendor/$name"
	# A crate has several licence files, and licence.sh takes a folder with one.
	mkdir -p "$work/one/$name"
	cp "$vendored/$text" "$work/one/$name/$text"
	id=crates.io/$name
	known=$(bash "$here/licence.sh" "$id" "$version" "$work/one/$name" "$work/out/licenses/$id.txt")
	licence=$(cut -f 1 <<<"$known")
	[ "$licence" = MIT ] || die "$name $version: vendor/$name/$text is $licence and not MIT"

	note=
	[ "$looked" = MIT ] || note="its project offers it under $looked; patcc takes it under MIT"
	printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$id" "$name" "$version" MIT \
		"the crate $name $version of crates.io, as XARA's Cargo.lock pins it and its vendor archive holds it" \
		"https://crates.io/crates/$name/$version" "$note" >>"$work/out/crates.txt"
done <"$work/sorted"

mkdir -p "$out"
cp -R "$work/out/." "$out/"
