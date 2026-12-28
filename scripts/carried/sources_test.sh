#!/usr/bin/env bash
# Tests sources.sh with a list of its own: an archive read through file://
# and a git repository made here. It uses no network.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/sources.sh
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

# The repository must not depend on, or reach, anything outside it.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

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
fails() { ! "$@"; }
# refused COMMAND... expects a failure that sources.sh itself explains.
refused() { fails "$@" && grep -q '^sources\.sh: ' "$tmp/said"; }

sum() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	else
		shasum -a 256 "$1" | cut -d ' ' -f 1
	fi
}

mkdir -p "$tmp/pack/thing-1.0"
echo source >"$tmp/pack/thing-1.0/file"
tar -cjf "$tmp/thing.tar.bz2" -C "$tmp/pack" thing-1.0 || exit 1

# The repository asks git to leave a file out of archives and to change one.
git init -q "$tmp/repo" || exit 1
mkdir "$tmp/repo/sub"
echo inner >"$tmp/repo/sub/file"
echo '$Format:%H$' >"$tmp/repo/stamp"
printf 'sub export-ignore\nstamp export-subst\n' >"$tmp/repo/.gitattributes"
git -C "$tmp/repo" add -A &&
	git -C "$tmp/repo" -c user.name=test -c user.email=test@example.invalid commit -q -m first || exit 1
commit=$(git -C "$tmp/repo" rev-parse HEAD)
git -C "$tmp/repo" tag kept
short=$(printf %.10s "$commit")

cat >"$tmp/list.json" <<JSON
{"sources": [
  {"id": "thing", "version": "1.0", "licence": "LGPL-2.1-or-later",
   "archive": "file://$tmp/thing.tar.bz2", "sha256": "$(sum "$tmp/thing.tar.bz2")"},
  {"id": "checkout", "version": "5~git", "licence": "MIT AND GPL-3.0-or-later",
   "git": "file://$tmp/repo", "ref": "kept", "commit": "$commit"},
  {"id": "holder", "version": "3", "licence": "MIT",
   "git": "file://$tmp/repo", "ref": "kept", "commit": "$commit"},
  {"id": "linked", "version": "4", "licence": "LGPL-2.1-or-later", "inside": ["other", "holder"],
   "archive": "file://$tmp/thing.tar.bz2", "sha256": "$(sum "$tmp/thing.tar.bz2")"},
  {"id": "free", "version": "2", "licence": "MIT", "archive": "file://$tmp/absent.tar.gz", "sha256": "0"}
]}
JSON

# sources NAME LIST runs the script into $out.
sources() {
	out=$tmp/$1
	bash "$script" "$out" "$2" >"$tmp/said" 2>&1
}

check "the script succeeds" sources one "$tmp/list.json"
check "it leaves one archive for each GPL or LGPL source and each program with one linked in, and no other file" \
	[ "$(ls -A "$out" | tr '\n' ' ')" = "checkout-$short-source.tar.gz holder-$short-source.tar.gz linked-4-source.tar.bz2 thing-1.0-source.tar.bz2 " ]
check "an archive keeps its bytes" cmp "$out/thing-1.0-source.tar.bz2" "$tmp/thing.tar.bz2"
mkdir "$tmp/unpacked"
check "the archive of a commit unpacks" tar -xzf "$out/checkout-$short-source.tar.gz" -C "$tmp/unpacked"
check "it is one folder named after the source and the commit" [ "$(ls -A "$tmp/unpacked")" = "checkout-$short" ]
check "it holds every file as committed" \
	diff -r -x .git "$tmp/repo" "$tmp/unpacked/checkout-$short"

sleep 1 # so that a time of day in the archive would show
check "a second run succeeds" sources two "$tmp/list.json"
check "and gives the same bytes" diff -r "$tmp/one" "$tmp/two"
check "a folder that is not empty is refused" refused sources two "$tmp/list.json"

sed "s/$(sum "$tmp/thing.tar.bz2")/$(sum "$tmp/list.json")/" "$tmp/list.json" >"$tmp/wrong-sum.json"
check "an archive with another SHA-256 fails" refused sources wrong-sum "$tmp/wrong-sum.json"
check "nothing is left then" [ -z "$(ls -A "$out" 2>/dev/null)" ]
sed 's/GPL/XPL/g' "$tmp/list.json" >"$tmp/none.json"
check "a list without a GPL or LGPL source fails" refused sources none "$tmp/none.json"

exit "$failed"
