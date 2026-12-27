#!/usr/bin/env bash
# Says which build the build service is to run.
#
# Prints three lines, "mode=<none|quick|draft|release>", "why=<one
# sentence>" and "gate=<name>", from these environment variables:
#
#   EVENT     push, pull_request or workflow_dispatch
#   REF_NAME  the branch pushed to
#   BASE_REF  the branch a pull request is to
#   HEAD_REF  the branch a pull request is from
#   HEAD_REPO the repository a pull request is from, as owner/name
#   REPO      this repository, as owner/name
#   BEFORE    the commit that main was at before a push to it
#
# The "gate=" line is the name of the run's gate job: "gate", the check
# that main requires, only in the run that decides about a commit for
# main, and "gate (not for main)" in every other run.
#
# It runs git in the current checkout. Where the question is whether a
# change is documentation only and git cannot answer, the build runs. A
# release is never made on a guess.

here=$(dirname "$0")

# Only the two cases below that decide for main change this.
gate='gate (not for main)'

say() {
	printf 'mode=%s\nwhy=%s\ngate=%s\n' "$1" "$2" "$gate"
	exit 0
}

# docs_only BRANCH succeeds when everything the checked-out commit adds
# to BRANCH is documentation. It fails when git cannot compare the two.
docs_only() {
	paths=$(git diff --name-only --no-renames "$1...HEAD") || return 1
	printf '%s\n' "$paths" | bash "$here/docs-only.sh"
}

case ${EVENT:-} in
workflow_dispatch)
	say draft 'The run was started by hand.'
	;;
push)
	case ${REF_NAME:-} in
	main)
		# This fails too when BEFORE is empty or all zeros.
		git cat-file -e "${BEFORE:-}^{commit}" ||
			say none 'The commit main was at before this push is not known.'
		# A file that appears differs from nothing, and is no release.
		git cat-file -e "$BEFORE:VERSION" ||
			say none 'VERSION is new in this push.'
		git diff --quiet "$BEFORE" HEAD -- VERSION
		# 1 means that they differ; anything above it is an error.
		[ $? -eq 1 ] && say release 'This push to main changes VERSION.'
		say none 'This push to main does not change VERSION.'
		;;
	v1)
		gate=gate
		docs_only origin/main &&
			say none 'v1 differs from main in documentation only.'
		say draft 'A push to v1 gets the full build.'
		;;
	*)
		docs_only origin/main &&
			say none 'The branch differs from main in documentation only.'
		say quick 'A push to a working branch gets the quick check.'
		;;
	esac
	;;
pull_request)
	[ "${BASE_REF:-}" = main ] ||
		say none 'Only a pull request to main is built.'
	# A fork's v1 was never pushed here. Unknown names count as a fork.
	[ "${HEAD_REF:-}" = v1 ] && [ -n "${REPO:-}" ] &&
		[ "${HEAD_REPO:-}" = "$REPO" ] &&
		say none 'The push to v1 has decided about this commit.'
	gate=gate
	docs_only "origin/$BASE_REF" &&
		say none 'The pull request is documentation only.'
	say draft 'A pull request to main gets the full build.'
	;;
*)
	echo "ci-mode.sh: unknown EVENT: ${EVENT:-}" >&2
	exit 1
	;;
esac
