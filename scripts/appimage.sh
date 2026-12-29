#!/usr/bin/env bash
# Makes an AppImage of an AppDir with appimagetool and the AppImage runtime,
# both as pinned in third_party/components.json.
#
# Usage: appimage.sh APPDIR TARGET OUT [LIST]
#
# APPDIR is a folder that appdir.sh made. TARGET is a platform of
# third_party/appimages.txt, such as linux/arm64. OUT is the full name of the
# AppImage. LIST is another components.json, for tests.
#
# It fails, and leaves nothing at OUT, on a TARGET that gets no AppImage, a
# tool or runtime that cannot be fetched or has another SHA-256 than the list,
# and a tool that fails.
#
# The tool runs on x86-64 Linux, for either processor. Needs curl, jq,
# sha256sum or shasum, and the program file, which the tool calls.

set -euo pipefail

die() {
	echo "appimage.sh: $*" >&2
	exit 1
}

[ $# -eq 3 ] || [ $# -eq 4 ] || die "usage: appimage.sh APPDIR TARGET OUT [LIST]"
appdir=$1
target=$2
out=$3
here=$(cd "$(dirname "$0")" && pwd)
list=${4:-$here/../third_party/components.json}

# An AppImage of an earlier run must not pass for the one that was not made.
rm -f "$out"

[ -d "$appdir" ] || die "there is no AppDir at $appdir"
name=$(awk -v target="$target" '$1 == target { print $2 }' "$here/../third_party/appimages.txt")
case $name in
x86_64) runtime=appimage-runtime ;;
aarch64) runtime=appimage-runtime-aarch64 ;;
'') die "$target gets no AppImage" ;;
*) die "no AppImage runtime is known for $name" ;;
esac

made=
tmp=$(mktemp -d)
# The tool may have begun to write OUT before it failed or was stopped.
trap 'rm -rf "$tmp"; [ -n "$made" ] || rm -f "$out"' EXIT

bash "$here/carried/fetch.sh" --packed appimagetool "$tmp/appimagetool" "$list"
bash "$here/carried/fetch.sh" --packed "$runtime" "$tmp/runtime" "$list"
chmod +x "$tmp/appimagetool"

# The tool would write a VERSION into the desktop file. It is an AppImage
# itself, and unpacks itself because a container has no FUSE to mount it with.
unset VERSION
ARCH=$name "$tmp/appimagetool" --appimage-extract-and-run -n --runtime-file "$tmp/runtime" "$appdir" "$out" ||
	die "appimagetool failed"
chmod +x "$out"
made=yes
