#!/usr/bin/env bash
# Tests release-tag.sh against a throwaway repository that stands for the
# remote.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/release-tag.sh
n=0
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

# The repositories must not depend on, or reach, anything outside them.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

git init -q --bare "$tmp/remote.git" || exit 1
git init -q "$tmp/work" && cd "$tmp/work" || exit 1
git -c user.name=test -c user.email=test@example.invalid commit -q --allow-empty -m test || exit 1
git tag v0.1.0
git -c user.name=test -c user.email=test@example.invalid tag -a -m test v0.3.0
git remote add origin "$tmp/remote.git"
git push -q origin HEAD:refs/heads/main v0.1.0 v0.3.0 || exit 1
# A tag that is here but not on the remote does not count.
git tag v0.4.0

# check WHAT STATUS STDOUT STDERR ARGUMENT... runs the script. STDERR is a
# piece of what it must print there; when empty, it must print nothing.
check() {
	what=$1
	status=$2
	want=$3
	message=$4
	shift 4
	n=$((n + 1))
	out=$(bash "$script" "$@" 2>"$tmp/stderr")
	got=$?
	err=$(cat "$tmp/stderr")
	if [ "$got" -eq "$status" ] && [ "$out" = "$want" ] &&
		{ [ -n "$message" ] && [[ $err == *"$message"* ]] || [ "$message$err" = "" ]; }; then
		echo "ok $n - $what"
	else
		echo "not ok $n - $what (exit $got, printed: $out; stderr: $err)"
		failed=1
	fi
}

check 'a version whose tag exists' 1 '' 'tag v0.1.0 exists already: raise VERSION' 0.1.0
check 'a version whose tag is annotated' 1 '' 'tag v0.3.0 exists already: raise VERSION' 0.3.0
check 'a new version' 0 v0.2.0 '' 0.2.0
check 'a tag that is only here' 0 v0.4.0 '' 0.4.0
check 'a remote named by its path' 1 '' 'tag v0.1.0 exists already' 0.1.0 "$tmp/remote.git"
check 'a remote that cannot be asked' 1 '' 'cannot list the tags' 0.2.0 "$tmp/nowhere.git"
check 'no version' 1 '' 'usage:' ''

exit "$failed"
