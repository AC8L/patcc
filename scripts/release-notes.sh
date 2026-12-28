#!/usr/bin/env bash
# Prints a release's notes, the text that GitHub shows above a release's
# files: the version, what was committed since the previous release, and
# release-notes.md beside this script, which says what the files are, which
# systems they are for and how to check a download. Run it inside the
# repository, with its full history.
#
# Usage: release-notes.sh VERSION PREVIOUS_TAG
# An empty PREVIOUS_TAG lists every commit.

version=$1
previous=$2

changes=$(git log --no-merges --format='- %s' "${previous:+$previous..}HEAD") || exit 1

text=$(dirname "$0")/release-notes.md
[ -s "$text" ] || {
	echo "release-notes.sh: no text in $text" >&2
	exit 1
}

cat <<NOTES
patcc $version

## Changes

$changes

NOTES
cat "$text"
