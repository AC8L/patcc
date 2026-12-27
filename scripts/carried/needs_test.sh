#!/usr/bin/env bash
# Tests needs.sh with small programs built here. Reading a program needs
# Linux on x86-64 with a C compiler and objdump; elsewhere those cases are
# skipped, and say so.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/needs.sh
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/out"
	failed=1
}

# expect STATUS WORDS FILE TARGET WHAT runs needs.sh and wants that exit
# status and those words in what it prints.
expect() {
	bash "$script" "$3" "$4" >"$tmp/out" 2>&1
	status=$?
	if [ "$status" -ne "$1" ]; then
		bad "$5: exit status $status, not $1"
	elif ! grep -qF -- "$2" "$tmp/out"; then
		bad "$5: it does not say \"$2\""
	else
		ok "$5"
	fi
}

# build NAME ARGUMENT... compiles NAME.c.
build() {
	name=$1
	shift
	if ! cc -o "$tmp/$name" "$tmp/$name.c" "$@" >"$tmp/out" 2>&1; then
		bad "$name.c does not compile"
		exit 1
	fi
}

expect 2 plan9/mips "$script" plan9/mips "a target it does not know is refused by name"

skip=
if [ "$(uname -s) $(uname -m)" != "Linux x86_64" ]; then
	skip="this is not Linux on x86-64"
elif ! command -v cc >/dev/null 2>&1; then
	skip="there is no C compiler"
elif ! command -v objdump >/dev/null 2>&1; then
	skip="there is no objdump"
fi
if [ -n "$skip" ]; then
	echo "skipped - reading a program: $skip"
	exit "$failed"
fi

# A start of its own: the one that a newer glibc adds to a program needs
# that newer glibc.
cat >"$tmp/plain.c" <<'C'
#include <unistd.h>
void _start(void) { _exit(0); }
C
build plain -nostartfiles
expect 0 libc.so.6 "$tmp/plain" linux/amd64 "a program that needs only libc passes"

# A stand-in for libz, so that the real one need not be installed.
echo 'int zlibVersion(void) { return 0; }' >"$tmp/libz.so.c"
build libz.so -shared -fPIC -Wl,-soname,libz.so.1
cat >"$tmp/zipped.c" <<'C'
#include <unistd.h>
int zlibVersion(void);
void _start(void) { _exit(zlibVersion()); }
C
build zipped -nostartfiles "$tmp/libz.so"
expect 1 "needs libz.so.1" "$tmp/zipped" linux/amd64 "a program that needs libz fails and names it"

echo text >"$tmp/text"
expect 1 "not a program for linux/amd64" "$tmp/text" linux/amd64 "a file that is no program fails"

# From glibc 2.34 on, the usual start of a program needs GLIBC_2.34.
glibc=$(getconf GNU_LIBC_VERSION 2>/dev/null)
glibc=${glibc#glibc }
minor=${glibc#2.}
case $minor in
'' | *[!0-9]*) minor=0 ;;
esac
what="a program that needs a newer glibc fails and names the version"
if [ "$minor" -ge 34 ]; then
	echo 'int main(void) { return 0; }' >"$tmp/newer.c"
	build newer
	expect 1 "needs GLIBC_2.34" "$tmp/newer" linux/amd64 "$what"
else
	echo "skipped - $what: this system has glibc ${glibc:-unknown}, and 2.34 is the first that makes one"
fi

exit "$failed"
