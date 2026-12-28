#!/usr/bin/env bash
# Makes the source archives that go out with a release: one for each source of
# the list that is under the GPL or the LGPL, alone or with other licences, and
# one for each program of the list that has such a part linked in, as Pat has
# libax25. source-archive.jq has the rule.
#
# Usage: sources.sh OUT [LIST]
#
# LIST is third_party/components.json when it is not given. OUT must be
# absent or an empty folder. A source that the list has as an archive stays
# the very same file, so its SHA-256 is the one in the list; it is named
# ID-VERSION-source.tar.ENDING, with the ending it came with. A git source
# becomes ID-COMMIT-source.tar.gz, with the first 10 digits of the commit. It
# holds every file of the commit, as committed, and none of git's own. Two runs
# with the same git and gzip give the same bytes.
#
# It fails, and puts nothing into OUT, when a source cannot be fetched or is
# not the one in the list (fetch.sh), and when the list has no such source.

set -euo pipefail

# git, when it runs a script itself, as in a hook, names its own repository in
# these. They would go before the folder that git is told to work in here.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_COMMON_DIR GIT_NAMESPACE

die() {
	echo "sources.sh: $*" >&2
	exit 1
}

[ $# -eq 1 ] || [ $# -eq 2 ] || die "usage: sources.sh OUT [LIST]"
out=$1
here=$(cd "$(dirname "$0")" && pwd)
list=${2:-$here/../../third_party/components.json}
if [ -e "$out" ]; then
	[ -d "$out" ] && [ -z "$(ls -A "$out")" ] || die "$out is there already and is not an empty folder"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/out"

# The address is put together as build.sh does it for the manifest.
jq -r -L "$here" 'include "source-archive";
	.sources as $all | $all[] | select(needs_source_archive($all))
	| [.id, source_archive(.id; .version; .archive // "\(.git)/tree/\(.commit)"), .commit // ""]
	| join(" ")' "$list" >"$work/sources" || die "cannot read $list"
[ -s "$work/sources" ] || die "$list has no source under the GPL or the LGPL"

while IFS=' ' read -r id name commit; do
	if [ -z "$commit" ]; then
		bash "$here/fetch.sh" --packed "$id" "$work/out/$name" "$list" || die "$id: no source"
		continue
	fi
	checkout=$work/checkout-$id
	bash "$here/fetch.sh" "$id" "$checkout" "$list" || die "$id: no source"
	# A project can have git leave files out of an archive, or change them.
	mkdir -p "$checkout/.git/info"
	echo '* -export-ignore -export-subst' >"$checkout/.git/info/attributes"
	# The times in it are the commit's. The mask is git's own usual one, so that
	# the caller's settings do not count; gzip -n adds no time.
	git -C "$checkout" -c tar.umask=0002 archive --format=tar --prefix="${name%-source.tar.gz}/" "$commit" |
		gzip -n -9 >"$work/out/$name"
done <"$work/sources"

mkdir -p "$out"
cp "$work"/out/* "$out/"
