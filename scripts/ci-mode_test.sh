#!/usr/bin/env bash
# Tests ci-mode.sh: which build mode each event gets. Each case makes its
# own throwaway repository and runs the script inside it.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/ci-mode.sh
n=0
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

# The repositories must not depend on, or reach, anything outside them.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

commit() {
	git add -A &&
		git -c user.name=test -c user.email=test@example.invalid commit -q -m test
}

# change FILE... adds a line to each file and commits.
change() {
	for file in "$@"; do
		mkdir -p "$(dirname "$file")"
		echo changed >>"$file"
	done
	commit
}

# start BRANCH leaves the shell in a new repository, on BRANCH, made from
# a main that origin/main points at. "before" is that commit.
start() {
	repo=$tmp/repo$n
	mkdir "$repo" && cd "$repo" || exit 1
	git init -q
	git symbolic-ref HEAD refs/heads/main
	echo 0.1.0 >VERSION
	echo read me >README.md
	echo 'package main' >main.go
	commit || exit 1
	before=$(git rev-parse HEAD)
	git update-ref refs/remotes/origin/main "$before"
	if [ "$1" != main ]; then
		git checkout -q -b "$1"
	fi
}

# The two names of the gate job.
ours=gate
other='gate (not for main)'

# check WHAT MODE GATE VARIABLE=VALUE... runs the script with those
# variables and no others of its own. It must exit with 0 and print
# "mode=MODE", one "why=" line and "gate=GATE".
check() {
	what=$1
	want=$2
	gate=$3
	shift 3
	n=$((n + 1))
	out=$(env EVENT= REF_NAME= BASE_REF= HEAD_REF= HEAD_REPO= REPO= BEFORE= "$@" \
		bash "$script" 2>"$tmp/stderr")
	got=$?
	first=${out%%$'\n'*}
	rest=${out#*$'\n'}
	second=${rest%%$'\n'*}
	third=${rest#*$'\n'}
	if [ "$got" -eq 0 ] && [ "$first" = "mode=$want" ] &&
		[[ $second == why=?* ]] && [ "$third" = "gate=$gate" ]; then
		echo "ok $n - $what"
	else
		echo "not ok $n - $what (exit $got, want mode=$want gate=$gate, printed: $out $(cat "$tmp/stderr"))"
		failed=1
	fi
}

# reason TEXT checks that the "why=" line of the last run holds TEXT.
reason() {
	n=$((n + 1))
	line=${out#*$'\n'}
	if [[ ${line%%$'\n'*} == why=*"$1"* ]]; then
		echo "ok $n - the reason says $1"
	else
		echo "not ok $n - the reason does not say $1: $out"
		failed=1
	fi
}

start topic
check 'a run started by hand' draft "$other" EVENT=workflow_dispatch REF_NAME=topic

start main
change VERSION
check 'main, the version raised' release "$other" EVENT=push REF_NAME=main BEFORE="$before"

start main
git rm -q VERSION && commit
before=$(git rev-parse HEAD)
change VERSION
check 'main, VERSION is new' none "$other" EVENT=push REF_NAME=main BEFORE="$before"
reason 'VERSION is new in this push.'

start main
change README.md
check 'main, the version as it was' none "$other" EVENT=push REF_NAME=main BEFORE="$before"

start main
change main.go
check 'main, code changed, the version as it was' none "$other" EVENT=push REF_NAME=main BEFORE="$before"

start main
change VERSION
check 'main, BEFORE unknown' none "$other" EVENT=push REF_NAME=main

start main
change VERSION
check 'main, BEFORE all zeros' none "$other" EVENT=push REF_NAME=main BEFORE=0000000000000000000000000000000000000000

start main
change VERSION
check 'main, BEFORE not in the repository' none "$other" EVENT=push REF_NAME=main BEFORE=1111111111111111111111111111111111111111

start v1
change README.md docs/a.md
check 'v1, documentation only' none "$ours" EVENT=push REF_NAME=v1

start v1
change README.md main.go
check 'v1, code changed' draft "$ours" EVENT=push REF_NAME=v1

start main
change docs/a.md
git update-ref refs/remotes/origin/main HEAD
git checkout -q -b v1
git mv docs/a.md a.go && commit
check 'v1, a file renamed out of docs/' draft "$ours" EVENT=push REF_NAME=v1

start v1
change README.md
git checkout -q main
change main.go
git update-ref refs/remotes/origin/main HEAD
git checkout -q v1
check 'v1, documentation only, main has moved on' none "$ours" EVENT=push REF_NAME=v1

start v1
change README.md
git update-ref -d refs/remotes/origin/main
check 'v1, no origin/main' draft "$ours" EVENT=push REF_NAME=v1

start v1
git checkout -q --orphan alone
change README.md
check 'v1, nothing in common with origin/main' draft "$ours" EVENT=push REF_NAME=v1

start topic
change main.go
check 'a push to another branch, code changed' quick "$other" EVENT=push REF_NAME=topic

start topic
change README.md docs/a.md
check 'a push to another branch, documentation only' none "$other" EVENT=push REF_NAME=topic
reason 'The branch differs from main in documentation only.'

start topic
change README.md
git update-ref -d refs/remotes/origin/main
check 'a push to another branch, no origin/main' quick "$other" EVENT=push REF_NAME=topic

start V1
change main.go
check 'a push to a branch named V1' quick "$other" EVENT=push REF_NAME=V1

start v1
change main.go
check 'a pull request to main from v1' none "$other" EVENT=pull_request BASE_REF=main HEAD_REF=v1 HEAD_REPO=AC8L/patcc REPO=AC8L/patcc
reason 'has decided about this commit'

start v1
change main.go
check "a pull request from a fork's v1, code changed" draft "$ours" EVENT=pull_request BASE_REF=main HEAD_REF=v1 HEAD_REPO=someone/patcc REPO=AC8L/patcc

start v1
change README.md
check "a pull request from a fork's v1, documentation only" none "$ours" EVENT=pull_request BASE_REF=main HEAD_REF=v1 HEAD_REPO=someone/patcc REPO=AC8L/patcc
# The mode alone does not tell this "none" from the one for our own v1.
reason 'documentation only'

start v1
change main.go
check 'a pull request from v1 of unknown repositories' draft "$ours" EVENT=pull_request BASE_REF=main HEAD_REF=v1

start topic
change README.md
check 'a pull request to main, documentation only' none "$ours" EVENT=pull_request BASE_REF=main HEAD_REF=topic

start topic
change main.go
check 'a pull request to main, code changed' draft "$ours" EVENT=pull_request BASE_REF=main HEAD_REF=topic

start topic
change README.md
git update-ref -d refs/remotes/origin/main
check 'a pull request to main, no origin/main' draft "$ours" EVENT=pull_request BASE_REF=main HEAD_REF=topic

start topic
change main.go
check 'a pull request to another branch' none "$other" EVENT=pull_request BASE_REF=v1 HEAD_REF=topic

exit "$failed"
