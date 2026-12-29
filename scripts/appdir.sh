#!/usr/bin/env bash
# Lays patcc's files out as an AppDir, the folder that an AppImage is made of.
# It needs no network.
#
# Usage: appdir.sh STAGING APPDIR
#
# STAGING is the folder that the archive is packed from: patcc, LICENSE,
# THIRD-PARTY.md, licenses/, man/patcc.1 and man/patcc-http.1. It is not
# changed. APPDIR must not exist, so that nothing left in it gets into the
# AppImage. Its THIRD-PARTY.md is the archive's with a part on the AppImage
# runtime, which the archive does not hold, and one on each source of the list
# that is inside the runtime.
#
# It fails before it makes APPDIR when something that goes into it is missing.

set -euo pipefail

die() {
	echo "appdir.sh: $*" >&2
	exit 1
}

[ $# -eq 2 ] || die "usage: appdir.sh STAGING APPDIR"
staging=$1
appdir=$2
here=$(cd "$(dirname "$0")" && pwd)
list=$here/../third_party/components.json
text=$here/../third_party/licenses/appimage-runtime.txt
logo=$here/../internal/web/static/patcc_logo.png

[ ! -e "$appdir" ] && [ ! -L "$appdir" ] || die "$appdir is there already"
for file in "$staging/patcc" "$staging/LICENSE" "$staging/THIRD-PARTY.md" \
	"$staging/man/patcc.1" "$staging/man/patcc-http.1" "$text" "$logo"; do
	[ -f "$file" ] || die "there is no $file"
done
[ -d "$staging/licenses" ] || die "there is no $staging/licenses"

runtime=$(jq -er '.sources[] | select(.id == "appimage-runtime") | [.version, .licence, .home] | @tsv' "$list") ||
	die "cannot read the AppImage runtime from $list"
IFS=$'\t' read -r version licence home <<<"$runtime"
# What is linked into the runtime and is a source of the list itself.
parts=$(jq -er '[.sources[] | select(.inside // [] | index("appimage-runtime")) | .id] | join(" ")' "$list") ||
	die "cannot read what is inside the AppImage runtime from $list"
for part in $parts; do
	[ -f "$here/../third_party/licenses/$part.txt" ] || die "there is no licence text of $part"
done

doc=$appdir/usr/share/doc/patcc
mkdir "$appdir"
mkdir -p "$appdir/usr/bin" "$appdir/usr/share/man/man1" "$doc"

cp "$staging/patcc" "$appdir/usr/bin/patcc"
chmod 755 "$appdir/usr/bin/patcc"
cp "$staging/man/patcc.1" "$staging/man/patcc-http.1" "$appdir/usr/share/man/man1/"
cp "$staging/LICENSE" "$staging/THIRD-PARTY.md" "$doc/"
cp -R "$staging/licenses" "$doc/licenses"
cp "$text" "$doc/licenses/appimage-runtime.txt"
for part in $parts; do
	cp "$here/../third_party/licenses/$part.txt" "$doc/licenses/$part.txt"
done

# The links are relative: the AppImage is mounted at another place every time.
ln -s usr/bin/patcc "$appdir/AppRun"
cp "$logo" "$appdir/patcc.png"
ln -s patcc.png "$appdir/.DirIcon"

cat >"$appdir/patcc.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=patcc
Exec=patcc
Icon=patcc
Terminal=false
Categories=Network;HamRadio;
EOF

cat >>"$doc/THIRD-PARTY.md" <<EOF

## The AppImage runtime

The small program at the front of this AppImage file mounts the file and starts patcc. It is the work of another
project, which the archives of patcc do not hold.

- Version: $version
- Project: <$home>
- Built by: the AppImage project, not by patcc's build
- Licence: $licence, with the text in [licenses/appimage-runtime.txt](licenses/appimage-runtime.txt)
- Source: <$home/tree/$version>

Linked into it are libfuse, which has its own part below, and musl, squashfuse 0.5.2, zstd, zlib and, by its build
file, mimalloc. Its release does not state the versions of musl, zstd, zlib and mimalloc. The texts of their licences
are in [licenses/appimage-runtime.txt](licenses/appimage-runtime.txt).
EOF

# Each part is said as notices.sh says a part of a program in the archive.
jq -r '.sources[] | select(.inside // [] | index("appimage-runtime"))
	| "",
	"### \(.name) \(.version)",
	"",
	"Inside the AppImage runtime.",
	"",
	"- Project: <\(.home)>",
	"- Built from: the source archive of release \(.version)",
	"- Built by: \(.built_by)",
	"- Licence: \(.licence), with the text in [licenses/\(.id).txt](licenses/\(.id).txt)",
	"- Source: <\(.archive)>",
	(select(.note) | "- Note: \(.note)")' "$list" >>"$doc/THIRD-PARTY.md" ||
	die "cannot write what is inside the AppImage runtime"
