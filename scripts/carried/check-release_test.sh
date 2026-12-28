#!/usr/bin/env bash
# Tests check-release.sh with small archives made here.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/check-release.sh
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
# manifest PLATFORM prints one with a GPL program, two parts and Pat.
manifest() {
	cat <<JSON
{"platform": "$1", "components": [
  {"id": "ham", "version": "5~git", "licence": "MIT AND GPL-3.0-or-later", "source": "https://example.org/ham/tree/$commit"},
  {"id": "usb-in-ham", "version": "1.0", "licence": "LGPL-2.1-or-later", "source": "https://example.org/usb-1.0.tar.bz2", "inside": "ham"},
  {"id": "example.org/m/v2", "version": "v2.1", "licence": "MPL-2.0", "source": "https://example.org/m.zip", "inside": "pat"},
  {"id": "pat", "version": "1", "licence": "MIT", "source": "https://example.org/pat"}
]}
JSON
}

# fresh makes what a good release has: $dist and $tmp/m/*.json.
dist=$tmp/dist
fresh() {
	rm -rf "$dist" "$tmp/m" "$tmp/files"
	mkdir -p "$dist" "$tmp/m" "$tmp/files/licenses/example.org/m"
	manifest linux/arm >"$tmp/m/1.json"
	manifest linux/arm64 >"$tmp/m/2.json"
	manifest windows/386 >"$tmp/m/3.json"
	(
		cd "$tmp/files" || exit 1
		echo x | tee patcc THIRD-PARTY.md licenses/ham.txt licenses/usb-in-ham.txt \
			licenses/example.org/m/v2.txt licenses/pat.txt >"$dist/ham-0123456789-source.tar.gz"
	)
	echo x >"$dist/usb-1.0-source.tar.bz2"
	pack
}

# pack makes the three archives from $tmp/files.
pack() {
	rm -f "$dist"/patcc-*
	(
		cd "$tmp/files" &&
			tar -czf "$dist/patcc-1.0-linux-arm.tar.gz" * &&
			tar -czf "$dist/patcc-1.0-linux-arm64.tar.gz" * &&
			zip -qr "$dist/patcc-1.0-windows-386.zip" *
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
rm "$dist/patcc-1.0-linux-arm.tar.gz"
refused "a manifest without its archive fails" linux/arm
fresh
rm "$tmp/m/2.json"
refused "an archive without its manifest fails" patcc-1.0-linux-arm64.tar.gz
fresh
echo '{"platform": "linux/arm", "components": []}' >"$tmp/m/1.json"
refused "a manifest without components fails" 1.json
fresh
echo '{' >"$tmp/m/1.json"
refused "a manifest that cannot be read fails" 1.json
fresh
rm "$tmp"/m/*
refused "no manifest at all fails" usage

exit "$failed"
