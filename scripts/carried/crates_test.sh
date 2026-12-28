#!/usr/bin/env bash
# Tests crates.sh with a stand-in for cargo and vendor folders made here. It
# needs no Rust and uses no network.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/crates.sh
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT
# cargo names a folder by where it really is, which on macOS is not where
# mktemp says it is.
tmp=$(cd "$tmp" && pwd -P)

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

# The stand-in writes down what it was asked and where, and prints what the
# case wants of it.
mkdir "$tmp/bin"
cat >"$tmp/bin/cargo" <<SH
#!/bin/sh
echo "\$*" >>"$tmp/asked"
pwd -P >>"$tmp/folder"
[ ! -e "$tmp/broken" ] || { cat "$tmp/tree"; echo 'error: cargo is broken' >&2; exit 101; }
cat "$tmp/tree"
SH
chmod +x "$tmp/bin/cargo"
export PATH="$tmp/bin:$PATH"

mit() {
	cat <<'TEXT'
Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
TEXT
}

# vendor NAME VERSION FILE makes the folder of a crate, with its MIT text in
# FILE, and beside it another licence, as crates have.
vendor() {
	mkdir -p "$src/vendor/$1"
	# A dependency's version comes after the crate's own, and is not it.
	printf '[package]\nname = "%s"\nversion = "%s"\n\n[dependencies.x]\nversion = "9.9.9"\n' "$1" "$2" \
		>"$src/vendor/$1/Cargo.toml"
	{ echo "Copyright (c) 2020 The authors of $1"; mit; } >"$src/vendor/$1/$3"
	echo 'another licence, which is not read' >"$src/vendor/$1/LICENSE-APACHE"
}

# fresh makes $src, XARA's source with four crates in vendor/, and the lines
# that cargo prints for them.
count=0
fresh() {
	count=$((count + 1))
	src=$tmp/src$count
	out=$tmp/out$count
	mkdir -p "$src/crates/xara"
	vendor rustfft 6.4.1 LICENSE-MIT
	vendor libc 0.2.191 LICENSE-MIT
	vendor alsa-sys 0.3.1 LICENSE
	vendor miniz_oxide 0.8.9 LICENSE-MIT.md
	rm -f "$tmp/broken" "$tmp/asked" "$tmp/folder"
	cat >"$tmp/tree" <<LINES
xara v1.3.0 ($src/crates/xara)|MIT
rustfft v6.4.1|MIT OR Apache-2.0
libc v0.2.191|MIT OR Apache-2.0
alsa-sys v0.3.1|MIT
libc v0.2.191|MIT OR Apache-2.0 (*)
LINES
}

run() {
	bash "$script" "$src" aarch64-unknown-linux-gnu alsa,registered "$out" >"$tmp/said" 2>&1
}
nothing() { [ ! -e "$out" ] || [ -z "$(ls -A "$out")" ]; }
# refused WORDS... expects a failure that crates.sh, or licence.sh for it,
# explains with each of WORDS, and nothing in $out.
refused() {
	if run; then return 1; fi
	for words in "$@"; do
		grep -E '^(crates|licence)\.sh: ' "$tmp/said" | grep -qF -- "$words" || return 1
	done
	nothing
}
# part ID FIELD prints that field of the part's line.
part() { awk -F '\t' -v id="$1" -v field="$2" '$1 == id { print $field }' "$out/crates.txt"; }
ids() { cut -f 1 "$out/crates.txt" | tr '\n' ' '; }

fresh
check "the crates that cargo names are written: the script succeeds" run
check "the crates that cargo names are written, each once, with its MIT text" \
	[ "$(ids)" = "crates.io/alsa-sys crates.io/libc crates.io/rustfft " ]
check "three texts" [ "$(cd "$out/licenses" && find . -type f | LC_ALL=C sort | tr '\n' ' ')" = \
	"./crates.io/alsa-sys.txt ./crates.io/libc.txt ./crates.io/rustfft.txt " ]
check "the text is the crate's MIT text" cmp "$src/vendor/rustfft/LICENSE-MIT" "$out/licenses/crates.io/rustfft.txt"
check "that of alsa-sys is in LICENSE" cmp "$src/vendor/alsa-sys/LICENSE" "$out/licenses/crates.io/alsa-sys.txt"
check "the seven columns" [ "$(grep '^crates\.io/rustfft' "$out/crates.txt")" = "$(printf '%s\t' \
	crates.io/rustfft rustfft 6.4.1 MIT \
	"the crate rustfft 6.4.1 of crates.io, as XARA's Cargo.lock pins it and its vendor archive holds it" \
	https://crates.io/crates/rustfft/6.4.1)its project offers it under MIT OR Apache-2.0; patcc takes it under MIT" ]
check "cargo is asked offline, for the target, without what only builds" [ "$(cat "$tmp/asked")" = \
	"tree --locked --offline -p xara --no-default-features --features alsa,registered --target aarch64-unknown-linux-gnu -e normal --prefix none --format {p}|{l}" ]
check "in the source" [ "$(cat "$tmp/folder")" = "$src" ]
check "the note says what the project offers" [ "$(part crates.io/rustfft 7)" = \
	"its project offers it under MIT OR Apache-2.0; patcc takes it under MIT" ]
check "a crate that offers MIT only has no note" [ -z "$(part crates.io/alsa-sys 7)" ]
check "a second time into the same folder fails" bash -c '! bash "$@" >/dev/null 2>&1' - \
	"$script" "$src" aarch64-unknown-linux-gnu alsa,registered "$out"

fresh
echo 'miniz_oxide v0.8.9|MIT OR Zlib OR Apache-2.0' >"$tmp/tree"
# The crate has this file too, which is not the one to take.
echo 'MIT OR Zlib OR Apache-2.0, see the other files' >"$src/vendor/miniz_oxide/LICENSE"
mkdir "$out"
check "miniz_oxide's text is LICENSE-MIT.md, into an empty folder" run
check "it is that text" cmp "$src/vendor/miniz_oxide/LICENSE-MIT.md" "$out/licenses/crates.io/miniz_oxide.txt"

fresh
echo 'pkg-config v0.3.34|MIT OR Apache-2.0' >>"$tmp/tree"
vendor pkg-config 0.3.34 LICENSE-MIT
check "a crate that nobody has looked at stops it" refused "pkg-config 0.3.34" "nobody has looked"

fresh
echo 'libc v0.2.999|MIT OR Apache-2.0' >>"$tmp/tree"
check "another version than the one looked at stops it" refused "libc 0.2.999" "nobody has looked"

fresh
echo 'rustfft v6.4.1|MIT' >"$tmp/tree"
check "another licence than the one looked at stops it" refused "rustfft 6.4.1" "cargo says \"MIT\""

fresh
vendor libc 0.2.190 LICENSE-MIT
check "a vendor folder of another version stops it" refused "libc 0.2.191" "0.2.190"

fresh
rm "$src/vendor/libc/LICENSE-MIT"
check "a crate without its MIT text stops it" refused "libc 0.2.191" "no MIT text"

fresh
echo 'The Software may not be sold.' >>"$src/vendor/libc/LICENSE-MIT"
check "a text that is not MIT stops it" refused crates.io/libc "not a licence text"

fresh
{
	echo 'Copyright (c) 2014 Example. All rights reserved.'
	cat <<'TEXT'
Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:
1. Redistributions of source code must retain the above copyright notice, this
list of conditions and the following disclaimer.
2. Redistributions in binary form must reproduce the above copyright notice,
this list of conditions and the following disclaimer in the documentation
and/or other materials provided with the distribution.
THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
TEXT
} >"$src/vendor/libc/LICENSE-MIT"
check "another licence that is known, in place of MIT, stops it" refused "libc 0.2.191" BSD-2-Clause

fresh
echo 'other v1.0.0 (/elsewhere/other)|MIT' >>"$tmp/tree"
check "a crate from a folder outside XARA's own stops it" refused "other 1.0.0" /elsewhere/other

fresh
: >"$tmp/tree"
check "a cargo that names nothing stops it" refused "no crate"

fresh
: >"$tmp/broken"
check "when cargo fails nothing is written" refused "cargo tree failed"

exit "$failed"
