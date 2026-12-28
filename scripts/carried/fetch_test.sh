#!/usr/bin/env bash
# Tests fetch.sh with a list of its own: archives read through file:// and
# a git repository made here. It uses no network.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/fetch.sh
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

# The repository must not depend on, or reach, anything outside it.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/out"
	failed=1
}

sum() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	else
		shasum -a 256 "$1" | cut -d ' ' -f 1
	fi
}

commit() {
	echo "$1" >>"$tmp/repo/file" &&
		git -C "$tmp/repo" add -A &&
		git -C "$tmp/repo" -c user.name=test -c user.email=test@example.invalid commit -q -m "$1" &&
		git -C "$tmp/repo" rev-parse HEAD
}

# An archive with one top folder, and one with two.
mkdir -p "$tmp/pack/thing-1.0/sub" "$tmp/pack/other"
echo source >"$tmp/pack/thing-1.0/sub/file"
tar -czf "$tmp/one.tar.gz" -C "$tmp/pack" thing-1.0 || exit 1
tar -czf "$tmp/two.tar.gz" -C "$tmp/pack" thing-1.0 other || exit 1
# A file that is no archive, with a line that ends with CR LF.
printf 'a change\r\n' >"$tmp/change.patch"

# A repository whose first commit has a plain and an annotated tag, and
# with a tagged commit that is on no branch.
git init -q "$tmp/repo" || exit 1
first=$(commit first) || exit 1
git -C "$tmp/repo" tag plain
git -C "$tmp/repo" -c user.name=test -c user.email=test@example.invalid tag -a -m a annotated
git -C "$tmp/repo" checkout -q --detach
aside=$(commit aside) || exit 1
git -C "$tmp/repo" tag aside
git -C "$tmp/repo" checkout -q -
second=$(commit second) || exit 1
git -C "$tmp/repo" tag moved

url=file://$tmp
list=$tmp/list.json
cat >"$list" <<JSON
{"sources": [
  {"id": "right-sum", "archive": "$url/one.tar.gz", "sha256": "$(sum "$tmp/one.tar.gz")"},
  {"id": "comes-with", "archive": "$url/one.tar.gz", "sha256": "$(sum "$tmp/one.tar.gz")", "with": [
    {"id": "with-archive", "archive": "$url/one.tar.gz", "sha256": "$(sum "$tmp/one.tar.gz")"},
    {"id": "with-wrong-sum", "archive": "$url/one.tar.gz", "sha256": "$(sum "$tmp/two.tar.gz")"},
    {"id": "with-file", "archive": "$url/change.patch", "sha256": "$(sum "$tmp/change.patch")"}
  ]},
  {"id": "wrong-sum", "archive": "$url/one.tar.gz", "sha256": "$(sum "$tmp/two.tar.gz")"},
  {"id": "two-folders", "archive": "$url/two.tar.gz", "sha256": "$(sum "$tmp/two.tar.gz")"},
  {"id": "no-archive", "archive": "$url/absent.tar.gz", "sha256": "$(sum "$tmp/one.tar.gz")"},
  {"id": "plain", "git": "$url/repo", "ref": "plain", "commit": "$first"},
  {"id": "annotated", "git": "$url/repo", "ref": "annotated", "commit": "$first"},
  {"id": "aside", "git": "$url/repo", "ref": "aside", "commit": "$aside"},
  {"id": "moved", "git": "$url/repo", "ref": "moved", "commit": "$first"},
  {"id": "no-ref", "git": "$url/repo", "ref": "absent", "commit": "$first"}
]}
JSON

# fetch ID runs the script into an empty place of its own, $dest.
fetch() {
	dest=$tmp/dest/$1
	bash "$script" "$1" "$dest" "$list" >"$tmp/out" 2>&1
}

# refused ID WHAT expects a failure that leaves nothing in DEST.
refused() {
	if fetch "$1"; then
		bad "$2: it did not fail"
	elif [ -n "$(ls -A "$dest" 2>/dev/null)" ]; then
		bad "$2: DEST is not empty"
	elif ! grep -q '^fetch\.sh: ' "$tmp/out"; then
		bad "$2: fetch.sh does not say why"
	else
		ok "$2"
	fi
}

# checked_out ID COMMIT WHAT expects DEST to be a checkout of COMMIT.
checked_out() {
	if ! fetch "$1"; then
		bad "$3: it failed"
	elif [ "$(git -C "$dest" rev-parse HEAD 2>&1)" != "$2" ] ||
		! git -C "$dest" log -n 1 >/dev/null 2>&1 || [ ! -f "$dest/file" ]; then
		bad "$3: DEST is not a checkout of the commit"
	else
		ok "$3"
	fi
}

if fetch right-sum && [ "$(cat "$dest/sub/file" 2>/dev/null)" = source ]; then
	ok "the right sum unpacks without the top folder"
else
	bad "the right sum unpacks without the top folder"
fi
refused wrong-sum "a wrong sum fails"
refused two-folders "an archive without a single top folder fails"
refused no-archive "a missing archive fails"

checked_out plain "$first" "the right commit fetches"
checked_out annotated "$first" "an annotated tag leads to its commit"
checked_out aside "$aside" "a commit on no branch is found by its ref"
refused moved "a tag that points at another commit fails"
if grep -q "$second" "$tmp/out" && grep -q "$first" "$tmp/out"; then
	ok "the message names both commits"
else
	bad "the message names both commits"
fi
refused no-ref "a missing ref fails"

refused nothing-such "an unknown id fails"
if grep -q nothing-such "$tmp/out"; then
	ok "the message names the unknown id"
else
	bad "the message names the unknown id"
fi

# As a hook of git runs it: the variables name another repository, which must
# be left alone.
git init -q "$tmp/caller" || exit 1
cp -R "$tmp/caller" "$tmp/caller-before"
dest=$tmp/dest/from-a-hook
if ! GIT_DIR=$tmp/caller/.git GIT_WORK_TREE=$tmp/caller GIT_INDEX_FILE=$tmp/caller/.git/index \
	bash "$script" plain "$dest" "$list" >"$tmp/out" 2>&1; then
	bad "git's variables of a caller do not count: it failed"
elif [ "$(git -C "$dest" rev-parse HEAD 2>&1)" != "$first" ] || [ ! -f "$dest/file" ]; then
	bad "git's variables of a caller do not count: DEST is not a checkout of the commit"
elif ! diff -r "$tmp/caller" "$tmp/caller-before" >"$tmp/out" 2>&1; then
	bad "git's variables of a caller do not count: the caller's repository was changed"
else
	ok "git's variables of a caller do not count"
fi

# With --packed the archive itself is what is wanted.
packed() {
	dest=$tmp/dest/packed-$1
	bash "$script" --packed "$1" "$dest" "$list" >"$tmp/out" 2>&1
}
if packed right-sum && cmp "$dest" "$tmp/one.tar.gz" >>"$tmp/out" 2>&1; then
	ok "--packed leaves the archive as it came"
else
	bad "--packed leaves the archive as it came"
fi
for id in wrong-sum plain; do
	if packed "$id" || [ -e "$dest" ] || ! grep -q '^fetch\.sh: ' "$tmp/out"; then
		bad "--packed fails for $id"
	else
		ok "--packed fails for $id"
	fi
done

if fetch with-archive && [ "$(cat "$dest/sub/file" 2>/dev/null)" = source ]; then
	ok "a file that a source comes with is fetched by its own id"
else
	bad "a file that a source comes with is fetched by its own id"
fi
refused with-wrong-sum "such a file with a wrong sum fails and leaves nothing"
if packed with-file && cmp "$dest" "$tmp/change.patch" >>"$tmp/out" 2>&1; then
	ok "--packed gives such a file byte for byte, when it is no archive"
else
	bad "--packed gives such a file byte for byte, when it is no archive"
fi

# What is in DEST already is not the script's to remove.
dest=$tmp/dest/used
mkdir -p "$dest"
echo mine >"$dest/keep"
if bash "$script" right-sum "$dest" "$list" >"$tmp/out" 2>&1; then
	bad "a DEST that is not empty is refused: it did not fail"
elif ! grep -q '^fetch\.sh: ' "$tmp/out"; then
	bad "a DEST that is not empty is refused: fetch.sh does not say why"
elif [ "$(cat "$dest/keep")" != mine ] || [ "$(ls -A "$dest")" != keep ]; then
	bad "a DEST that is not empty is refused: it was changed"
else
	ok "a DEST that is not empty is refused and left alone"
fi

left=$(find "$tmp/dest" -maxdepth 1 -name '.fetch*')
if [ -z "$left" ]; then
	ok "no working folder is left behind"
else
	echo "$left" >"$tmp/out"
	bad "no working folder is left behind"
fi

exit "$failed"
