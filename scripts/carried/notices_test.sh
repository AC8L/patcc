#!/usr/bin/env bash
# Tests notices.sh with small manifests made here. The text of the program
# "hamlib" is the one in third_party/licenses/; the others lie beside the
# manifest, as build.sh leaves them.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/notices.sh
failed=0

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

# notices NAME runs the script on the manifest NAME, into $out.
notices() {
	out=$tmp/$1-out
	bash "$script" "$tmp/$1/manifest.in.json" "$patcc" "$out" >"$tmp/said" 2>&1
}

fails() { ! "$@"; }
# refused COMMAND... expects a failure that notices.sh itself explains.
refused() { fails "$@" && grep -q '^notices\.sh: ' "$tmp/said"; }
# has TEXT looks for a whole line of THIRD-PARTY.md, line_of gives its number.
has() { grep -qxF -- "$1" "$out/THIRD-PARTY.md"; }
line_of() { grep -nxF -- "$1" "$out/THIRD-PARTY.md" | cut -d : -f 1; }
before() { [ -n "$(line_of "$1")" ] && [ -n "$(line_of "$2")" ] && [ "$(line_of "$1")" -lt "$(line_of "$2")" ]; }
texts() { (cd "$out/licenses" && find . -type f ! -path './patcc/*' | LC_ALL=C sort | tr '\n' ' '); }
nothing_written() { [ ! -e "$out/THIRD-PARTY.md" ] && [ ! -e "$out/licenses" ]; }

# What modules.sh leaves for patcc itself.
patcc=$tmp/patcc
mkdir -p "$patcc/licenses/example.org/flag"
printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' \
	go-standard-library "Go standard library" go1.2 BSD-3-Clause "the Go toolchain go1.2" https://example.org/go.tar.gz "" \
	example.org/flag/v2 example.org/flag/v2 v2.1 MIT "the Go module" https://example.org/flag.zip "a note" >"$patcc/modules.txt"
echo 'the text of Go' >"$patcc/licenses/go-standard-library.txt"
echo 'the text of flag' >"$patcc/licenses/example.org/flag/v2.txt"

# The part comes first, so that its place is not the manifest's doing.
mkdir -p "$tmp/two/licenses/example.org"
cat >"$tmp/two/manifest.in.json" <<'JSON'
{"platform": "linux/amd64", "components": [
  {"id": "example.org/part", "name": "Part", "version": "v0.2", "from": "the source archive of release 0.2",
   "licence": "LGPL-2.1-or-later", "source": "https://example.org/part-0.2.tar.bz2",
   "inside": "hamlib", "built_by": "patcc's build service"},
  {"id": "hamlib", "name": "Hamlib", "version": "1.5", "from": "commit 0123456789 (tag) of https://example.org/hamlib",
   "licence": "GPL-2.0-or-later AND MIT", "source": "https://example.org/hamlib/tree/0123456789abcdef0123456789abcdef01234567",
   "built_by": "patcc's build service", "note": "a build for a test", "models": [2060]},
  {"id": "other", "name": "Other", "version": "3", "from": "release 3",
   "licence": "MIT", "source": "https://example.org/other.zip", "built_by": "somebody"}
]}
JSON
echo 'the text of the part' >"$tmp/two/licenses/example.org/part.txt"
echo 'the text of the other' >"$tmp/two/licenses/other.txt"
echo 'of no component' >"$tmp/two/licenses/stray.txt"

check "a manifest with all its texts: the script succeeds" notices two
check "the platform is named" grep -qF linux/amd64 "$out/THIRD-PARTY.md"
check "the program has a heading" has '## Hamlib 1.5'
check "what is inside it is under the program" before '## Hamlib 1.5' '### Part v0.2'
check "and before the next program" before '### Part v0.2' '## Other 3'
check "what is inside patcc itself comes first" before '## Inside patcc itself' '## Hamlib 1.5'
check "Go's library is under it" before '### Go standard library go1.2' '## Hamlib 1.5'
check "and each module, with its licence" has '- Licence: MIT, with the text in [licenses/patcc/example.org/flag/v2.txt](licenses/patcc/example.org/flag/v2.txt)'
check "its source" has '- Source: <https://example.org/flag.zip>'
check "and its note" has '- Note: a note'
check "the texts for patcc are there" cmp "$out/licenses/patcc/example.org/flag/v2.txt" "$patcc/licenses/example.org/flag/v2.txt"
check "the notices of the stylesheet are there" cmp "$out/licenses/patcc/page/PAT-WEB-LICENSES.md" "$here/../../internal/web/static/PAT-WEB-LICENSES.md"
check "what it was built from is named" has '- Built from: commit 0123456789 (tag) of https://example.org/hamlib'
check "a program is not its project's build" has "- Built by: patcc's build service, not by its own project"
check "another builder is named as the manifest has it" has '- Built by: somebody, not by its own project'
check "the licence and its text are named" has '- Licence: GPL-2.0-or-later AND MIT, with the text in [licenses/hamlib.txt](licenses/hamlib.txt)'
check "the source is named" has '- Source: <https://example.org/part-0.2.tar.bz2>'
check "the note is there" has '- Note: a build for a test'
check "the project of a source of the list is named" has '- Project: <https://github.com/Hamlib/Hamlib>'
check "what is not in the list has no such line" [ "$(grep -c '^- Project' "$out/THIRD-PARTY.md")" = 1 ]
check "it says that a release holds no sources" grep -q 'holds no copies of the sources' "$out/THIRD-PARTY.md"
check "and where the source of each is" grep -q 'the line Source gives the' "$out/THIRD-PARTY.md"
check "and that the Note names what was changed in it" grep -q 'built from, with the changes that its Note names\.' "$out/THIRD-PARTY.md"
check "the models are there" has "- Carried for these of Hamlib's models only: 2060"
check "GPL and LGPL: no source archive of the release is named" fails grep -q -i -e 'source archive in' -e '-source\.tar' "$out/THIRD-PARTY.md"
check "there is one text for each component" [ "$(texts)" = './example.org/part.txt ./hamlib.txt ./other.txt ' ]
check "a text kept in the repository is that one" cmp "$out/licenses/hamlib.txt" "$here/../../third_party/licenses/hamlib.txt"
check "a gathered text is that one" cmp "$out/licenses/example.org/part.txt" "$tmp/two/licenses/example.org/part.txt"
check "Pat's web page is not spoken of without Pat" fails grep -q 'licenses/pat-web' "$out/THIRD-PARTY.md"
check "a second time into the same folder fails" refused notices two

cp -R "$tmp/two" "$tmp/missing"
rm "$tmp/missing/licenses/example.org/part.txt"
check "a missing text fails" refused notices missing
check "the message names the component" grep -q '^notices\.sh: .*example\.org/part' "$tmp/said"
check "nothing is written then" nothing_written
patcc=$tmp/textless
cp -R "$tmp/patcc" "$patcc"
rm "$patcc/licenses/example.org/flag/v2.txt"
cp -R "$tmp/two" "$tmp/two-textless"
check "a missing text of a part of patcc fails" refused notices two-textless
check "the message names the part" grep -q '^notices\.sh: .*example\.org/flag/v2' "$tmp/said"
patcc=$tmp/patcc

# notices.sh writes a program and what is inside it, and no deeper.
cp -R "$tmp/two" "$tmp/deep"
sed 's/"built_by": "somebody"/"inside": "example.org\/part", "built_by": "somebody"/' \
	"$tmp/two/manifest.in.json" >"$tmp/deep/manifest.in.json"
check "a component inside a part fails" refused notices deep
check "the message names it" grep -q '^notices\.sh: .* other$' "$tmp/said"

cp -R "$tmp/two" "$tmp/empty"
: >"$tmp/empty/licenses/example.org/part.txt"
check "an empty text fails" refused notices empty

mkdir -p "$tmp/pat/licenses/pat-web"
cat >"$tmp/pat/manifest.in.json" <<'JSON'
{"platform": "linux/arm", "components": [
  {"id": "pat", "name": "Pat", "version": "1", "from": "a commit", "licence": "MIT",
   "source": "https://example.org/pat", "built_by": "patcc's build service"}
]}
JSON
echo 'a notice' >"$tmp/pat/licenses/pat-web/LICENSES.md"
echo 'another' >"$tmp/pat/licenses/pat-web/app.js.LICENSE.txt"
check "with Pat: the script succeeds" notices pat
check "it says where the notices of the web page are" grep -q 'web page.*licenses/pat-web' "$out/THIRD-PARTY.md"
check "and they are there" [ "$(texts)" = './pat-web/LICENSES.md ./pat-web/app.js.LICENSE.txt ./pat.txt ' ]
mkdir "$tmp/linked"
cp -R "$tmp/pat/licenses" "$tmp/linked/licenses"
cat >"$tmp/linked/manifest.in.json" <<'JSON'
{"platform": "linux/arm", "components": [
  {"id": "pat", "name": "Pat", "version": "1", "from": "a commit", "licence": "MIT",
   "source": "https://example.org/pat/tree/0123456789abcdef0123456789abcdef01234567", "built_by": "patcc's build service"},
  {"id": "ax", "name": "Libax", "version": "2", "from": "release 2", "licence": "LGPL-2.1-or-later",
   "source": "https://example.org/ax-2.tar.gz", "inside": "pat", "built_by": "patcc's build service"}
]}
JSON
echo 'a text' >"$tmp/linked/licenses/ax.txt"
check "a program with an LGPL part linked in: the script succeeds" notices linked
check "the source of the part is named" has '- Source: <https://example.org/ax-2.tar.gz>'
check "no source archive of the release is named for it" fails grep -q -i -e 'source archive' -e '-source\.tar' "$out/THIRD-PARTY.md"
out=$tmp/pat-out
rm -r "$tmp/pat/licenses/pat-web" "$out"
check "Pat without them fails" refused notices pat

mkdir -p "$tmp/rust/licenses/rust"
cat >"$tmp/rust/manifest.in.json" <<'JSON'
{"platform": "linux/arm64", "components": [
  {"id": "xara", "name": "XARA", "version": "1", "from": "release 1", "licence": "MIT",
   "source": "https://example.org/xara.tar.gz", "built_by": "patcc's build service"},
  {"id": "rust-standard-library", "name": "Rust standard library", "version": "1.2", "from": "the Rust toolchain 1.2",
   "licence": "MIT", "source": "https://example.org/rust.tar.xz", "inside": "xara", "built_by": "patcc's build service"}
]}
JSON
echo 'the text of the library' >"$tmp/rust/licenses/rust-standard-library.txt"
echo 'the parts of the library' >"$tmp/rust/licenses/rust/COPYRIGHT-library.html"
check "with Rust's library in the manifest: the script succeeds" notices rust
check "with Rust's library in the manifest, licenses/rust/ is copied" \
	cmp "$tmp/rust/licenses/rust/COPYRIGHT-library.html" "$out/licenses/rust/COPYRIGHT-library.html"
check "and THIRD-PARTY.md links it" \
	grep -qF '[licenses/rust/COPYRIGHT-library.html](licenses/rust/COPYRIGHT-library.html)' "$out/THIRD-PARTY.md"
cp -R "$tmp/rust" "$tmp/rustless"
rm "$tmp/rustless/licenses/rust/COPYRIGHT-library.html"
check "without COPYRIGHT-library.html it fails" refused notices rustless
check "and says so" grep -q '^notices\.sh: .*COPYRIGHT-library\.html' "$tmp/said"
check "and writes nothing" nothing_written

mkdir "$tmp/zip"
sed 's,part-0\.2\.tar\.bz2,part.zip,' "$tmp/two/manifest.in.json" >"$tmp/zip/manifest.in.json"
cp -R "$tmp/two/licenses" "$tmp/zip/licenses"
check "an LGPL component whose source is no tar archive passes" notices zip
check "and its source is named as it is" has '- Source: <https://example.org/part.zip>'
mkdir "$tmp/bad"
echo '{"platform": ' >"$tmp/bad/manifest.in.json"
check "a manifest that cannot be read fails" refused notices bad
check "nothing is written then either" nothing_written

exit "$failed"
