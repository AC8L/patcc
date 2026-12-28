#!/usr/bin/env bash
# Tests modules.sh on patcc itself, built here for three systems. The programs
# are not run. It needs go, and the network when the modules of patcc are not on
# this machine yet.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/modules.sh
top=$here/../..
failed=0

if ! command -v go >/dev/null 2>&1; then
	echo "skipped - there is no go"
	exit 0
fi

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

# check WHAT COMMAND... passes when COMMAND succeeds.
check() {
	what=$1
	shift
	if "$@"; then
		echo "ok - $what"
	else
		echo "FAIL - $what"
		sed 's/^/    /' "$tmp/said"
		failed=1
	fi
}

# The go on the PATH, but with a folder of its own here, since not every Go has
# its licence text there.
real=$(command -v go)
mkdir "$tmp/bin" "$tmp/goroot"
cat >"$tmp/bin/go" <<SH
#!/bin/sh
[ "\$*" != "env GOROOT" ] || { echo "$tmp/goroot"; exit 0; }
exec "$real" "\$@"
SH
chmod +x "$tmp/bin/go"
export PATH="$tmp/bin:$PATH"
cp "$top/third_party/licenses/go-legacy-win7.txt" "$tmp/goroot/LICENSE"

# The files that say what is in patcc, to change below.
mkdir "$tmp/src"
cp "$top/go.mod" "$top/go.sum" "$tmp/src"

# modules NAME SYSTEM PROCESSOR runs the script on patcc for that system, into
# $out.
modules() {
	out=$tmp/$1
	if [ ! -f "$tmp/patcc-$2-$3" ]; then
		(cd "$top" && CGO_ENABLED=0 GOOS=$2 GOARCH=$3 "$real" build -o "$tmp/patcc-$2-$3" .) >"$tmp/said" 2>&1 || return 1
	fi
	bash "$script" "$tmp/patcc-$2-$3" patcc "$tmp/src" "$out" >"$tmp/said" 2>&1
}
fails() { ! "$@"; }
# refused WORDS COMMAND... expects a failure that modules.sh explains with WORDS.
refused() {
	words=$1
	shift
	fails "$@" && grep '^modules\.sh: ' "$tmp/said" | grep -qF -- "$words" && [ ! -e "$out/modules.txt" ]
}
ids() { cut -f 1 "$out/modules.txt" | tr '\n' ' '; }
# part ID FIELD prints that field of the part's line.
part() { awk -F '\t' -v id="$1" -v field="$2" '$1 == id { print $field }' "$out/modules.txt"; }

check "patcc for Linux: the script succeeds" modules linux linux amd64
check "Go's library and pflag are inside it" [ "$(ids)" = "go-standard-library github.com/spf13/pflag " ]
check "the version is that of go.mod" grep -qF "github.com/spf13/pflag $(part github.com/spf13/pflag 3)" "$top/go.mod"
check "the licences are named" [ "$(part go-standard-library 4) $(part github.com/spf13/pflag 4)" = "BSD-3-Clause BSD-3-Clause" ]
check "Go's library has its text" [ -s "$out/licenses/go-standard-library.txt" ]
check "and pflag has its own" [ -s "$out/licenses/github.com/spf13/pflag.txt" ]
check "a second time into the same folder fails" fails modules linux linux amd64

check "patcc for Windows: the script succeeds" modules windows windows amd64
check "golang.org/x/sys is inside it too" \
	[ "$(ids)" = "go-standard-library github.com/spf13/pflag golang.org/x/sys " ]

check "patcc for 32-bit Windows: the script succeeds" modules windows32 windows 386
check "its Go is go-legacy-win7" [ "$(ids)" = "go-legacy-win7 github.com/spf13/pflag golang.org/x/sys " ]
check "in the version of the list" grep -qF "\"version\": \"$(part go-legacy-win7 3)\"" "$top/third_party/components.json"
echo 'one more line' >>"$tmp/goroot/LICENSE"
check "another text of it than the one kept here fails" refused go-legacy-win7.txt modules changed windows 386
rm "$tmp/goroot/LICENSE"
check "a Go without its licence text fails" refused LICENSE modules textless linux amd64
cp "$top/third_party/licenses/go-legacy-win7.txt" "$tmp/goroot/LICENSE"

sed 's/^\(github.com\/spf13\/pflag [^ ]* h1:\)..../\1AAAA/' "$top/go.sum" >"$tmp/src/go.sum"
check "a module that is not as go.sum has it fails" refused github.com/spf13/pflag modules sum linux amd64
cp "$top/go.sum" "$tmp/src"
echo text >"$tmp/patcc-no-program"
check "a file that Go did not build fails" refused "" modules text no program

exit "$failed"
