#!/usr/bin/env bash
# Tests check-release.sh with small archives made here.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/check-release.sh
platforms=$here/../../third_party/platforms.txt
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/said"
	failed=1
}

commit=0123456789abcdef0123456789abcdef01234567
# manifest PLATFORM prints one with a GPL program, two parts, and Pat with a
# part under the LGPL in it.
manifest() {
	cat <<JSON
{"platform": "$1", "components": [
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
			licenses/patcc/page/PAT-WEB-LICENSES.md >"$dist/ham-0123456789-source.tar.gz"
		{
			echo '## Inside patcc itself'
			echo '- Licence: X, with the text in [licenses/patcc/example.org/flag.txt](licenses/patcc/example.org/flag.txt)'
		} >THIRD-PARTY.md
	)
	echo x >"$dist/usb-1.0-source.tar.bz2"
	echo x >"$dist/ax-3-source.tar.gz"
	echo x >"$dist/pat-0123456789-source.tar.gz"
	pack
}

# pack makes the archives from $tmp/files. The patcc of 32-bit Windows is built
# by another Go, so the text for it has another name there.
pack() {
	rm -f "$dist"/patcc-*
	(
		cd "$tmp/files" || exit 1
		while IFS= read -r platform; do
			name=$dist/patcc-1.0-$(tr / - <<<"$platform")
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

rm "$dist/usb-1.0-source.tar.bz2"
refused "a missing source archive of a part fails" usb-1.0-source.tar.bz2
fresh
: >"$dist/ham-0123456789-source.tar.gz"
refused "an empty source archive fails" ham-0123456789-source.tar.gz
fresh
mv "$dist/usb-1.0-source.tar.bz2" "$dist/usb-1.1-source.tar.bz2"
refused "the source archive of another version fails" usb-1.0-source.tar.bz2

fresh
rm "$dist/pat-0123456789-source.tar.gz"
refused "a missing source archive of a program with an LGPL part fails" pat-0123456789-source.tar.gz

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
rm "$dist/patcc-1.0-linux-arm.tar.gz"
refused "a manifest without its archive fails" linux/arm
fresh
rm "$tmp/m/darwin-arm64.json" "$dist/patcc-1.0-darwin-arm64.tar.gz"
refused "a platform with neither fails" "0 manifests for darwin/arm64"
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
