#!/usr/bin/env bash
# Prints the tag of a release, v<VERSION>. Fails when the remote has that
# tag already, so that a release never moves or reuses a tag.
#
# Usage: release-tag.sh VERSION [REMOTE]

version=$1
remote=${2:-origin}

if [ -z "$version" ]; then
	echo "usage: release-tag.sh VERSION [REMOTE]" >&2
	exit 1
fi
tag=v$version

if ! found=$(git ls-remote "$remote" "refs/tags/$tag"); then
	echo "cannot list the tags of $remote" >&2
	exit 1
fi
if [ -n "$found" ]; then
	echo "tag $tag exists already: raise VERSION" >&2
	exit 1
fi
echo "$tag"
