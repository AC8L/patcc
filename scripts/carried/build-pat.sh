#!/usr/bin/env bash
# Builds pat from its source for one platform, as Pat's own make.bash does.
#
# Usage: build-pat.sh SRC TARGET OUT
#
# SRC is a checkout of Pat, as fetch.sh leaves it. Pat is built inside it: no
# file of the source is changed, but the build adds the program. TARGET is
# the platform, and this must run on the build system for it. OUT gets
#
#   pat           the program, pat.exe for Windows
#   modules.txt   what is inside it besides libax25, which only the programs
#                 for Linux have: Go's standard library, except for
#                 windows/386, and each Go module, as modules.sh writes it
#   licenses/     the licence text of each of these, from modules.sh too. Also
#                 pat-web/, the notices of the libraries in Pat's web page,
#                 which are in no module: the files that Pat's source has for
#                 them
#
# Pat is built by its own make.bash, without its tests. libax25 and Go come
# from fetch.sh: libax25 as third_party/components.json has it, Go as go.json
# has it. Go gets Pat's modules from the network and checks them against Pat's
# go.sum. What is inside is read from the built program.
#
# The program for windows/386 must start on Windows 7, which Go no longer
# makes programs for. So it is built by go-legacy-win7, a changed Go of the
# same version. That one is in third_party/components.json, since its library
# becomes a part of Pat, and the list has it for x86-64 Linux only.
#
# For Windows Pat is built without cgo, as the Pat project's own release for
# Windows is. None of its packages has C code there, so nothing of a C
# compiler's runtime gets into the program.
#
# It fails when Pat does not build, when the program is not the one that was
# asked for, when it needs something that a fresh system of that kind lacks,
# when modules.sh cannot name what is inside, and when a notice of the web
# page is not in Pat's source.

set -euo pipefail

die() {
	echo "build-pat.sh: $*" >&2
	exit 1
}

[ $# -eq 3 ] || die "usage: build-pat.sh SRC TARGET OUT"
here=$(cd "$(dirname "$0")" && pwd)
target=$2
. "$here/target.sh"
[ -f "$1/make.bash" ] || die "no source of Pat at $1"
src=$(cd "$1" && pwd)
mkdir -p "$3"
out=$(cd "$3" && pwd)

work=$(mktemp -d)
# Go makes its module folders read-only.
trap 'chmod -R u+w "$work"; rm -rf "$work"' EXIT

cgo=1
case $target in
windows/*) cgo=0 ;;
esac

case "$(uname -s) $(uname -m)" in
"Linux x86_64") machine=linux/amd64 ;;
"Linux aarch64") machine=linux/arm64 ;;
"Darwin arm64") machine=darwin/arm64 ;;
*) die "knows no Go for this machine, $(uname -s) $(uname -m)" ;;
esac
go_version=$(jq -r .version "$here/go.json" | tr -d '\r')
if [ "$target" = windows/386 ]; then
	[ "$machine" = linux/amd64 ] || die "go-legacy-win7 is here for x86-64 Linux only, and this is $machine"
	bash "$here/fetch.sh" go-legacy-win7 "$work/go"
else
	bash "$here/fetch.sh" "$machine" "$work/go" "$here/go.json"
fi

# What Go builds for goes into its settings file and not into the
# environment: make.bash misreads CGO_ENABLED there. Without cgo set, Go
# would leave it out when it builds for another processor.
{
	echo "GOOS=${target%/*}"
	echo "GOARCH=${target#*/}"
	echo "CGO_ENABLED=$cgo"
	echo "CC=$cc"
	if [ "$target" = linux/arm ]; then
		echo "GOARM=6,hardfloat"
	fi
} >"$work/goenv"

# Nothing of the builder's own Go settings, no other Go than this one, and
# nothing kept outside the working folder. With GOTOOLCHAIN=local the go
# command never fetches another Go or changes to one, whatever a go.mod says.
unset GOOS GOARCH GOARM GOROOT CGO_ENABLED CC TAGS
export PATH="$work/go/bin:$PATH" GOENV="$work/goenv" GOFLAGS="" GOWORK=off GOTOOLCHAIN=local
export GOPATH="$work/gopath" GOCACHE="$work/gocache" GOMODCACHE="$work/gopath/pkg/mod"
[ "$(go env GOVERSION)" = "$go_version" ] || die "go.json names $go_version, but the Go that was fetched is $(go env GOVERSION)"

case $target in
linux/*)
	# As "make.bash libax25" builds it. Its configure finds out about setpgrp by
	# running a program, and stops where it cannot; with glibc the answer is yes.
	bash "$here/fetch.sh" libax25 "$work/libax25"
	bash "$here/kept.sh" "$here/../../third_party/licenses/libax25.txt" "$work/libax25" COPYING
	(cd "$work/libax25" && ./configure ${host:+--host="$host" ac_cv_func_setpgrp_void=yes} --prefix=/ && make)
	# With CGO_LDFLAGS set, make.bash links that library in and asks for no other.
	export CGO_CFLAGS="-I$work/libax25" CGO_LDFLAGS="$work/libax25/.libs/libax25.a"
	;;
esac
(cd "$src" && SKIP_TESTS=1 bash make.bash)
program=$src/pat$exe

go version -m "$program" | tr -d '\r' >"$work/built"
has() {
	grep -qxF "$(printf '\tbuild\t%s' "$1")" "$work/built" || die "the program was not built with $1"
}
has "CGO_ENABLED=$cgo"
has "GOOS=${target%/*}"
has "GOARCH=${target#*/}"
if [ "$target" = linux/arm ]; then
	has "GOARM=6,hardfloat"
fi
has "vcs.revision=$(git -C "$src" rev-parse HEAD)"
has "vcs.modified=false"
case $target in
linux/*)
	# make.bash goes on without libax25 when something is missing.
	has "-tags=static,libax25"
	go tool nm "$program" >"$work/symbols"
	grep -q ' T ax25_aton$' "$work/symbols" || die "libax25 did not get into the program"
	;;
esac
bash "$here/needs.sh" "$program" "$target"

bash "$here/modules.sh" "$program" Pat "$src" "$work/inside"
if [ "$target" = windows/386 ]; then
	# go-legacy-win7 is in the list, so build.sh names it.
	awk -F '\t' '$1 != "go-legacy-win7"' "$work/inside/modules.txt" >"$work/modules.txt"
	rm "$work/inside/licenses/go-legacy-win7.txt"
	mv "$work/modules.txt" "$work/inside/modules.txt"
fi

# The web page is in Pat's source ready built. Its build moves the notices out of
# a script into a file beside it, and the script then says "please see" and the
# name of that file.
web=$src/web/dist
notices=$work/inside/licenses/pat-web
mkdir "$notices"
for notice in "$web/static/LICENSES.md" "$web"/js/*.LICENSE.txt; do
	[ -s "$notice" ] || die "the notices of Pat's web page are not at $notice"
	cp "$notice" "$notices/"
done
(cd "$web/js" && grep -aoh 'please see [^ ]*\.LICENSE\.txt' ./*.js) >"$work/named" ||
	die "no script of Pat's web page names its notices"
while read -r _ _ notice; do
	[ -f "$notices/$notice" ] || die "a script of Pat's web page names $notice, which is not there"
done <"$work/named"

cp "$program" "$out/pat$exe"
cp "$work/inside/modules.txt" "$out/modules.txt"
cp -R "$work/inside/licenses" "$out/licenses"
