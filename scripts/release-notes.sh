#!/usr/bin/env bash
# Prints a release's notes: the version, what was committed since the
# previous release and how to check a download. Run it inside the
# repository, with its full history.
#
# Usage: release-notes.sh VERSION PREVIOUS_TAG
# An empty PREVIOUS_TAG lists every commit.

version=$1
previous=$2

changes=$(git log --no-merges --format='- %s' "${previous:+$previous..}HEAD") || exit 1

cat <<NOTES
patcc $version

## Changes

$changes

## Check a download

Put \`SHA256SUMS\` in the folder that holds the downloaded archive, and run
there:

- Linux: \`sha256sum -c --ignore-missing SHA256SUMS\`
- macOS: \`shasum -a 256 -c --ignore-missing SHA256SUMS\`
- Windows (PowerShell): \`Get-FileHash <archive>\`, and compare the hash with
  the archive's line in \`SHA256SUMS\`.
NOTES
