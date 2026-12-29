#!/usr/bin/env bash
# Tests appdir.sh with a made-up staging folder, whose patcc is a few bytes of
# text and no program. It needs no network.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/appdir.sh
logo=$here/../internal/web/static/patcc_logo.png
text=$here/../third_party/licenses/appimage-runtime.txt
fuse=$here/../third_party/licenses/libfuse.txt
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

# ok WHAT COMMAND... passes when COMMAND succeeds.
ok() {
	what=$1
	shift
	if "$@"; then
		echo "ok $what"
	else
		echo "FAIL $what (output: $out)"
		failed=1
	fi
}

# A link must be relative and stay below the AppDir: the AppImage is mounted
# at another place every time.
inside() {
	local to
	[ -L "$app/$1" ] || return 1
	to=$(readlink "$app/$1")
	case /$to/ in //* | */../*) return 1 ;; esac
	[ -f "$app/$to" ]
}

holds() { grep -qF -- "$1" "$app/usr/share/doc/patcc/THIRD-PARTY.md"; }

staging=$tmp/staging
mkdir -p "$staging/licenses/patcc" "$staging/man"
echo 'a stand-in for patcc' >"$staging/patcc"
chmod +x "$staging/patcc"
echo 'the licence of patcc' >"$staging/LICENSE"
printf '# Third-party components\n\nwhat the archive says\n' >"$staging/THIRD-PARTY.md"
echo 'a text' >"$staging/licenses/pat.txt"
echo 'another text' >"$staging/licenses/patcc/module.txt"
echo 'the page of patcc' >"$staging/man/patcc.1"
echo 'the page of patcc http' >"$staging/man/patcc-http.1"
cp -R "$staging" "$tmp/before"

app=$tmp/AppDir
out=$(cd "$tmp" && bash "$script" staging AppDir 2>&1)
ok 'the script succeeds' [ $? -eq 0 ]

for path in usr/bin/patcc usr/share/doc/patcc/LICENSE usr/share/doc/patcc/THIRD-PARTY.md \
	usr/share/man/man1/patcc.1 usr/share/man/man1/patcc-http.1 patcc.desktop patcc.png; do
	ok "$path is there" [ -f "$app/$path" ]
done
ok 'AppRun leads to a file inside the AppDir' inside AppRun
ok 'AppRun leads to patcc' [ "$(readlink "$app/AppRun")" = usr/bin/patcc ]
ok '.DirIcon leads to a file inside the AppDir' inside .DirIcon
ok '.DirIcon leads to the icon' [ "$(readlink "$app/.DirIcon")" = patcc.png ]
ok 'patcc is the one in staging' cmp -s "$staging/patcc" "$app/usr/bin/patcc"
ok 'patcc is executable' [ -x "$app/usr/bin/patcc" ]
ok 'the icon is the logo of the page' cmp -s "$logo" "$app/patcc.png"
ok 'the licence of patcc is the one in staging' cmp -s "$staging/LICENSE" "$app/usr/share/doc/patcc/LICENSE"

cat >"$tmp/desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=patcc
Exec=patcc
Icon=patcc
Terminal=false
Categories=Network;HamRadio;
EOF
ok 'the desktop file' cmp -s "$tmp/desktop" "$app/patcc.desktop"

notice=$app/usr/share/doc/patcc/THIRD-PARTY.md
size=$(wc -c <"$staging/THIRD-PARTY.md")
ok 'THIRD-PARTY.md begins with the text of the archive' \
	cmp -s "$staging/THIRD-PARTY.md" <(head -c "$size" "$notice" 2>/dev/null)
ok 'it has the part on the runtime once' [ "$(grep -cx '## The AppImage runtime' "$notice" 2>/dev/null)" = 1 ]
ok 'with the version of the runtime' holds '20251108'
ok 'with its licence' holds '- Licence: MIT AND BSD-2-Clause AND BSD-3-Clause AND Zlib, with the text in'
ok 'with its source' holds '<https://github.com/AppImage/type2-runtime/tree/20251108>'
ok 'with the licence texts' holds '(licenses/appimage-runtime.txt)'
# libfuse is a component of its own, said as the archive says a part of a
# program: after the runtime, which it is inside.
ok 'it has the part on libfuse once' [ "$(grep -cx '### libfuse 3.15.0' "$notice" 2>/dev/null)" = 1 ]
ok 'after the part on the runtime' \
	[ "$(grep -nx -e '## The AppImage runtime' -e '### libfuse 3.15.0' "$notice" 2>/dev/null | sed 's/^[0-9]*://' | tr '\n' ' ')" = '## The AppImage runtime ### libfuse 3.15.0 ' ]
ok 'which says where libfuse is' holds 'Inside the AppImage runtime.'
ok 'with its project' holds '- Project: <https://github.com/libfuse/libfuse>'
ok 'with who built it' holds '- Built by: the AppImage project'
ok 'with its licence and the text' holds '- Licence: LGPL-2.1-only, with the text in [licenses/libfuse.txt](licenses/libfuse.txt)'
ok 'with its source' holds '- Source: <https://github.com/libfuse/libfuse/releases/download/fuse-3.15.0/fuse-3.15.0.tar.xz>'
ok 'with the patch of the AppImage project' holds 'patches/libfuse/mount.c.diff'

for path in pat.txt patcc/module.txt; do
	ok "licenses/$path of the archive" cmp -s "$staging/licenses/$path" "$app/usr/share/doc/patcc/licenses/$path"
done
ok 'the licence texts of the runtime' cmp -s "$text" "$app/usr/share/doc/patcc/licenses/appimage-runtime.txt"
ok 'the licence text of libfuse' cmp -s "$fuse" "$app/usr/share/doc/patcc/licenses/libfuse.txt"
ok 'which the texts of the runtime no longer hold' [ "$(grep -c 'GNU LESSER GENERAL PUBLIC LICENSE' "$text")" = 0 ]
ok 'staging is unchanged' diff -r "$tmp/before" "$staging"

cp -R "$staging" "$tmp/short"
rm "$tmp/short/THIRD-PARTY.md"
out=$(bash "$script" "$tmp/short" "$tmp/none" 2>&1)
ok 'a staging without THIRD-PARTY.md fails' [ $? -ne 0 ]
ok 'and the file is named' grep -qF THIRD-PARTY.md <<<"$out"
ok 'and no AppDir is left' [ ! -e "$tmp/none" ]

mkdir "$tmp/taken"
echo 'mine' >"$tmp/taken/file"
out=$(bash "$script" "$staging" "$tmp/taken" 2>&1)
ok 'an AppDir that exists fails' [ $? -ne 0 ]
ok 'and is left as it was' [ "$(ls -A "$tmp/taken"):$(cat "$tmp/taken/file")" = file:mine ]

exit "$failed"
