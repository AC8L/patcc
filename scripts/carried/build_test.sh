#!/usr/bin/env bash
# Tests what build.sh does with the patches of the list, with a made-up list
# and stand-ins for the scripts that fetch and compile. It needs no network and
# no compiler.

here=$(cd "$(dirname "$0")" && pwd)
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/said"
	failed=1
}

scripts=$tmp/top/scripts/carried
third=$tmp/top/third_party
mkdir -p "$scripts" "$third/licenses" "$third/patches" "$tmp/bin"
cp "$here/build.sh" "$here/target.sh" "$scripts/"

# The source of each program is one file, and the program is a copy of it.
cat >"$scripts/fetch.sh" <<'SH'
mkdir -p "$2"
case $1 in
libusb)
	printf '#!/bin/sh\nprintf "install:\\n" >Makefile\n' >"$2/configure"
	chmod 755 "$2/configure"
	;;
*) printf 'one\ntwo\nthree\n' >"$2/source.c" ;;
esac
SH
echo 'exit 0' >"$scripts/kept.sh"
echo 'mkdir -p "$3" && cp "$1/source.c" "$3/program"' >"$scripts/build-hamlib.sh"
# build.sh asks where the compiler for Windows on Arm is.
printf '#!/bin/sh\n' >"$tmp/bin/aarch64-w64-mingw32-gcc"
chmod 755 "$tmp/bin/aarch64-w64-mingw32-gcc"

for id in hamlib hamlib-tx500mp libusb llvm-mingw; do echo text >"$third/licenses/$id.txt"; done
cat >"$third/components.json" <<'JSON'
{"sources": [
  {"id": "hamlib", "name": "H", "version": "1", "licence": "MIT", "archive": "https://example.org/h-1.tar.gz",
   "patches": [{"file": "third_party/patches/h.patch", "platforms": ["windows/arm64"], "note": "with a patch"}]},
  {"id": "hamlib-tx500mp", "name": "T", "version": "2", "licence": "MIT", "archive": "https://example.org/t-2.tar.gz",
   "note": "its own",
   "patches": [{"file": "third_party/patches/h.patch", "platforms": ["windows/arm64"], "note": "with a patch"}]}
]}
JSON
good() {
	cat >"$third/patches/h.patch" <<'PATCH'
Words before the change.

--- a/source.c
+++ b/source.c
@@ -1,3 +1,4 @@
 one
 two
+added
 three
PATCH
}

# run TARGET builds into a new $tmp/out.
run() {
	rm -rf "$tmp/out"
	PATH="$tmp/bin:$PATH" bash "$scripts/build.sh" --without-pat --without-xara "$1" "$tmp/out" >"$tmp/said" 2>&1 </dev/null
}
# note ID prints the note of that component, or null.
note() { jq -r --arg id "$1" '.components[] | select(.id == $id) | .note' "$tmp/out/manifest.in.json"; }

good
what="a platform that a patch is for builds"
if run windows/arm64; then ok "$what"; else bad "$what"; fi
what="the patch is in the program"
if grep -qx added "$tmp/out/hamlib/program"; then ok "$what"; else bad "$what"; fi
what="its note is in the manifest"
if [ "$(note hamlib)" = "with a patch" ]; then ok "$what"; else bad "$what"; fi
what="a note of the source itself comes before it"
if [ "$(note hamlib-tx500mp)" = "its own; with a patch" ]; then ok "$what"; else bad "$what"; fi

what="another platform builds"
if run linux/amd64; then ok "$what"; else bad "$what"; fi
what="the patch is not in its program"
if [ -s "$tmp/out/hamlib/program" ] && ! grep -qx added "$tmp/out/hamlib/program"; then ok "$what"; else bad "$what"; fi
what="nor its note in the manifest"
if [ "$(note hamlib)" = null ]; then ok "$what"; else bad "$what"; fi
what="the note of the source itself stays as it is"
if [ "$(note hamlib-tx500mp)" = "its own" ]; then ok "$what"; else bad "$what"; fi

# refused WHAT [REASON] expects that the patch stops the build with REASON, or
# without one as not fitting, and leaves no OUT.
refused() {
	if run windows/arm64; then
		bad "$1: it did not fail"
	elif ! grep '^build\.sh: ' "$tmp/said" | grep -qF "h.patch ${2:-does not fit}"; then
		bad "$1: the message does not say so"
	elif [ -e "$tmp/out" ]; then
		bad "$1: something is in OUT"
	else
		ok "$1"
	fi
}
sed 's/^ two$/ 2/' "$third/patches/h.patch" >"$tmp/wrong" && mv "$tmp/wrong" "$third/patches/h.patch"
sed 's/^ three$/ 3/; s/^ one$/ 1/' "$third/patches/h.patch" >"$tmp/wrong" && mv "$tmp/wrong" "$third/patches/h.patch"
refused "a patch that does not fit stops the build"
good
sed 's/one.ntwo/one\\ntwo\\nadded/' "$scripts/fetch.sh" >"$tmp/newer" && mv "$tmp/newer" "$scripts/fetch.sh"
refused "a source that has the change already stops the build"
rm "$third/patches/h.patch"
refused "a patch that is not there stops the build" "is not there"

exit "$failed"
