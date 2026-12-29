#!/usr/bin/env bash
# Tests check-release.sh with small archives made here.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/check-release.sh
platforms=$here/../../third_party/platforms.txt
list=$here/../../third_party/components.json
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/said"
	failed=1
}

# has_xara PLATFORM succeeds when the real list has XARA for it.
has_xara() {
	jq -e --arg platform "$1" 'any(.sources[]; .id == "xara" and (.platforms | index($platform)))' "$list" >/dev/null
}

commit=0123456789abcdef0123456789abcdef01234567
# manifest PLATFORM [with | without] prints one with a GPL program, two parts,
# and Pat with a part under the LGPL in it. XARA is in it when the list has it
# for PLATFORM, or as the second word says.
manifest() {
	local xara=
	if [ "${2-}" = with ] || { [ -z "${2-}" ] && has_xara "$1"; }; then
		xara='{"id": "xara", "version": "1.3.0", "licence": "MIT", "source": "https://example.org/xara.tar.gz"},'
	fi
	cat <<JSON
{"platform": "$1", "components": [
  $xara
  {"id": "ham", "version": "5~git", "licence": "MIT AND GPL-3.0-or-later", "source": "https://example.org/ham/tree/$commit"},
  {"id": "usb-in-ham", "version": "1.0", "licence": "LGPL-2.1-or-later", "source": "https://example.org/usb-1.0.tar.bz2", "inside": "ham"},
  {"id": "example.org/m/v2", "version": "v2.1", "licence": "MPL-2.0", "source": "https://example.org/m.zip", "inside": "pat"},
  {"id": "ax", "version": "3", "licence": "LGPL-2.1-or-later", "source": "https://example.org/ax-3.tar.gz", "inside": "pat"},
  {"id": "pat", "version": "1", "licence": "MIT", "source": "https://example.org/pat/tree/$commit"}
]}
JSON
}

# fresh makes what a good release has: $dist and $tmp/m/*.json.
dist=$tmp/dist
fresh() {
	rm -rf "$dist" "$tmp/m" "$tmp/files"
	mkdir -p "$dist" "$tmp/m" "$tmp/files/licenses/example.org/m" "$tmp/files/licenses/patcc/page" \
		"$tmp/files/licenses/patcc/example.org"
	while IFS= read -r platform; do
		manifest "$platform" >"$tmp/m/$(tr / - <<<"$platform").json"
	done <"$platforms"
	(
		cd "$tmp/files" || exit 1
		echo x | tee patcc licenses/ham.txt licenses/usb-in-ham.txt licenses/ax.txt \
			licenses/example.org/m/v2.txt licenses/pat.txt licenses/patcc/go-standard-library.txt \
			licenses/patcc/example.org/flag.txt licenses/patcc/page/PAT-LICENSE \
			licenses/patcc/page/PAT-WEB-LICENSES.md >/dev/null
		{
			echo '## Inside patcc itself'
			echo '- Licence: X, with the text in [licenses/patcc/example.org/flag.txt](licenses/patcc/example.org/flag.txt)'
		} >THIRD-PARTY.md
	)
	pack
}

# pack makes the archives from $tmp/files. The patcc of 32-bit Windows is built
# by another Go, so the text for it has another name there. XARA's text is in
# the archives that the list has XARA for.
pack() {
	rm -f "$dist"/patcc-*
	(
		cd "$tmp/files" || exit 1
		while IFS= read -r platform; do
			name=$dist/patcc-1.0-$(tr / - <<<"$platform")
			rm -f licenses/xara.txt
			if has_xara "$platform"; then echo x >licenses/xara.txt; fi
			case $platform in
			windows/386)
				mv licenses/patcc/go-standard-library.txt licenses/patcc/go-legacy-win7.txt
				zip -qr "$name.zip" * || exit 1
				mv licenses/patcc/go-legacy-win7.txt licenses/patcc/go-standard-library.txt
				;;
			windows/*) zip -qr "$name.zip" * || exit 1 ;;
			*) tar -czf "$name.tar.gz" * || exit 1 ;;
			esac
		done <"$platforms"
	) || exit 1
}

run() { bash "$script" "$dist" "$tmp"/m/*.json >"$tmp/said" 2>&1; }

# refused WHAT TEXT expects a failure whose message holds TEXT.
refused() {
	if run; then
		bad "$1: it did not fail"
	elif ! grep '^check-release\.sh: ' "$tmp/said" | grep -qF -- "$2"; then
		bad "$1: the message does not say $2"
	else
		ok "$1"
	fi
}

fresh
if run; then ok "a whole release passes"; else bad "a whole release passes"; fi

if grep -qx 'patcc-1\.0-linux-amd64\.tar\.gz: .*, with xara' "$tmp/said" &&
	grep -qx 'patcc-1\.0-windows-amd64\.zip: .*, without xara' "$tmp/said" &&
	grep -qx 'patcc-1\.0-windows-arm64\.zip: .*, without xara' "$tmp/said"; then
	ok "a good release passes, and says which archives have XARA"
else
	bad "a good release passes, and says which archives have XARA"
fi

if grep -q -- '-source' "$tmp/said"; then bad "it asks for no source archive"; else ok "it asks for no source archive"; fi

fresh
rm "$tmp/files/licenses/example.org/m/v2.txt"
(cd "$tmp/files" && tar -czf "$dist/patcc-1.0-linux-arm.tar.gz" *)
refused "a missing licence text in a tar archive fails" "patcc-1.0-linux-arm.tar.gz lacks licenses/example.org/m/v2.txt"
fresh
rm "$tmp/files/licenses/ham.txt" "$dist/patcc-1.0-windows-386.zip"
(cd "$tmp/files" && zip -qr "$dist/patcc-1.0-windows-386.zip" *)
refused "a missing licence text in a zip archive fails" "patcc-1.0-windows-386.zip lacks licenses/ham.txt"
fresh
rm "$tmp/files/THIRD-PARTY.md"
pack
refused "a missing THIRD-PARTY.md fails" "lacks THIRD-PARTY.md"

fresh
rm "$tmp/files/licenses/patcc/example.org/flag.txt"
pack
refused "a missing text of a module of patcc fails" "patcc-1.0-linux-arm.tar.gz lacks licenses/patcc/example.org/flag.txt"
fresh
rm "$tmp/files/licenses/patcc/page/PAT-WEB-LICENSES.md"
pack
refused "a missing text of patcc's page fails" "patcc-1.0-windows-amd64.zip lacks licenses/patcc/page/PAT-WEB-LICENSES.md"
fresh
cp "$dist/patcc-1.0-windows-amd64.zip" "$dist/patcc-1.0-windows-386.zip"
refused "a 32-bit Windows archive without the text of its Go fails" "patcc-1.0-windows-386.zip lacks licenses/patcc/go-legacy-win7.txt"
fresh
echo x >"$tmp/files/THIRD-PARTY.md"
pack
refused "notices that leave patcc itself out fail" "does not say what is inside patcc itself"

fresh
manifest linux/arm64 without >"$tmp/m/linux-arm64.json"
refused "an archive for Linux whose manifest lacks XARA fails" "linux/arm64 lacks xara"
fresh
manifest windows/amd64 with >"$tmp/m/windows-amd64.json"
(cd "$tmp/files" && echo x >licenses/xara.txt && zip -q "$dist/patcc-1.0-windows-amd64.zip" licenses/xara.txt)
refused "an archive for Windows whose manifest has XARA fails" "windows/amd64 has xara"

# with_rust puts Rust's library into the manifest for linux/amd64, and its text
# into the archives.
with_rust() {
	fresh
	jq '.components += [{"id": "rust-standard-library", "version": "1.99.1", "licence": "MIT",
		"source": "https://example.org/rust.tar.xz", "inside": "xara"}]' \
		"$tmp/m/linux-amd64.json" >"$tmp/more.json" && mv "$tmp/more.json" "$tmp/m/linux-amd64.json"
	echo x >"$tmp/files/licenses/rust-standard-library.txt"
}
with_rust
pack
refused "with Rust's library in the manifest, the archive must hold COPYRIGHT-library.html" \
	"patcc-1.0-linux-amd64.tar.gz lacks licenses/rust/COPYRIGHT-library.html"
with_rust
mkdir "$tmp/files/licenses/rust"
echo x >"$tmp/files/licenses/rust/COPYRIGHT-library.html"
pack
what="with Rust's library in the manifest and COPYRIGHT-library.html in the archives, the release passes"
if run; then ok "$what"; else bad "$what"; fi

fresh
rm "$dist/patcc-1.0-linux-arm.tar.gz"
refused "a manifest without its archive fails" linux/arm
fresh
rm "$tmp/m/darwin-arm64.json" "$dist/patcc-1.0-darwin-arm64.tar.gz"
refused "a platform with neither fails" "0 manifests for darwin/arm64"
fresh
rm "$tmp/m/windows-arm64.json" "$dist/patcc-1.0-windows-arm64.zip"
refused "a release without Windows on Arm fails" "0 manifests for windows/arm64"
fresh
manifest linux/mips >"$tmp/m/more.json"
tar -czf "$dist/patcc-1.0-linux-mips.tar.gz" -C "$tmp/files" .
refused "a platform that patcc is not built for fails" "not built for linux/mips"
fresh
cp "$tmp/m/linux-arm.json" "$tmp/m/more.json"
refused "two manifests for one platform fail" "2 manifests for linux/arm,"
fresh
rm "$tmp/m/linux-arm64.json"
refused "an archive without its manifest fails" patcc-1.0-linux-arm64.tar.gz
fresh
echo '{"platform": "linux/arm", "components": []}' >"$tmp/m/linux-arm.json"
refused "a manifest without components fails" linux-arm.json
fresh
echo '{' >"$tmp/m/linux-arm.json"
refused "a manifest that cannot be read fails" linux-arm.json
fresh
rm "$tmp"/m/*
refused "no manifest at all fails" usage

exit "$failed"
