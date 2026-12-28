#!/usr/bin/env bash
# Names what Go put into a built program, and gathers the licence texts.
#
# Usage: modules.sh PROGRAM NAME SRC OUT
#
# PROGRAM is a program that the go command on the PATH has built from SRC, the
# folder with its go.mod and go.sum. NAME is what the program is called in
# what is written here. OUT must be absent or an empty folder. It gets
#
#   modules.txt   Go's own library, then each Go module, one on each line, with
#                 tabs between id, name, version, licence, from, source and
#                 note
#   licenses/     the licence text of each, as ID.txt; a module's id is its
#                 path, so its text lies in folders
#
# All is read from the built program, so it is about what is really in there.
# Go's own library is go-standard-library, but in a program for windows/386 it
# is go-legacy-win7, the changed Go of third_party/components.json that builds
# those.
#
# It fails, and puts nothing into OUT, when the program was built by another Go
# than the one on the PATH, when a module of it is not as go.sum has it or is
# replaced by another, when a licence is not known (licence.sh), and when the
# text of go-legacy-win7 is not the one in third_party/licenses/.
#
# Needs go, with the modules of SRC or the network to fetch them, and jq.

set -euo pipefail

die() {
	echo "modules.sh: $*" >&2
	exit 1
}

[ $# -eq 4 ] || die "usage: modules.sh PROGRAM NAME SRC OUT"
program=$1
name=$2
src=$3
out=$4
here=$(cd "$(dirname "$0")" && pwd)
kept=$here/../../third_party
[ -f "$program" ] || die "no program at $program"
[ -f "$src/go.sum" ] || die "no go.sum in $src"
if [ -e "$out" ]; then
	[ -d "$out" ] && [ -z "$(ls -A "$out")" ] || die "$out is there already and is not an empty folder"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/out"

go version -m "$program" | tr -d '\r' >"$work/built" || die "$program is not a program that Go built"
# The first line is "FILE: VERSION".
version=$(sed -n '1s/.*: //p' "$work/built")
[ -n "$version" ] && [ "$version" = "$(go env GOVERSION)" ] ||
	die "$program was built with ${version:-no Go}, and the go command here is $(go env GOVERSION)"

# inside ID NAME VERSION DIR FROM SOURCE writes the line and the text. DIR has
# the licence file.
inside() {
	line=$(bash "$here/licence.sh" "$1" "$3" "$4" "$work/out/licenses/$1.txt")
	# The licence, a note, and where the text is from; the last two may be empty.
	licence=$(cut -f 1 <<<"$line")
	note=$(cut -f 2 <<<"$line")
	text_from=$(cut -f 3 <<<"$line")
	printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$licence" \
		"$5${text_from:+"; its licence text is from $text_from"}" "$6" "$note" >>"$work/out/modules.txt"
}

# Only this one file: the toolchain holds more than the library.
mkdir "$work/library"
# Homebrew puts it elsewhere; the build service has the Go of go.dev.
goroot=$(go env GOROOT)
[ -s "$goroot/LICENSE" ] || die "the Go in $goroot has no file LICENSE; use the one from go.dev"
cp "$goroot/LICENSE" "$work/library/LICENSE"
built_for() { grep -qxF "$(printf '\tbuild\t%s' "$1")" "$work/built"; }
if built_for GOOS=windows && built_for GOARCH=386; then
	cmp "$work/library/LICENSE" "$kept/licenses/go-legacy-win7.txt" >&2 ||
		die "the licence of the Go that built $program is not third_party/licenses/go-legacy-win7.txt"
	# field NAME prints that field of the list.
	field() {
		jq -er --arg field "$1" '.sources[] | select(.id == "go-legacy-win7") | .[$field]' "$kept/components.json" | tr -d '\r'
	}
	legacy=$(field version)
	inside go-legacy-win7 go-legacy-win7 "$legacy" "$work/library" "the Go toolchain go-legacy-win7 $legacy, which built $name" \
		"$(field archive)"
else
	inside go-standard-library "Go standard library" "$version" "$work/library" "the Go toolchain $version, which built $name" \
		"https://go.dev/dl/$version.src.tar.gz"
fi

# A module that is replaced by another would be named wrongly here.
if grep -q "$(printf '^\t=>')" "$work/built"; then
	die "a module of $program is replaced by another one"
fi
awk -F '\t' '$2 == "dep" { print $3, $4, $5 }' "$work/built" >"$work/deps"
[ -s "$work/deps" ] || die "$program names no modules"
while read -r path version sum; do
	grep -qxF "$path $version $sum" "$src/go.sum" || die "$path $version is not as $name's go.sum has it"
	dir=$(cd "$src" && go list -m -f '{{.Dir}}' "$path")
	# The proxy writes a capital letter as "!" and the small one.
	address=$(sed 's/[A-Z]/!&/g' <<<"$path/@v/$version.zip" | tr '[:upper:]' '[:lower:]')
	inside "$path" "$path" "$version" "$dir" "the Go module at version $version, as $name's go.sum pins it" \
		"https://proxy.golang.org/$address"
done <"$work/deps"

mkdir -p "$out"
cp -R "$work/out/." "$out/"
