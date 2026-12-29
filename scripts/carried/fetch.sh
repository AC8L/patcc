#!/usr/bin/env bash
# Fetches one source of the list of carried programs and checks it.
#
# Usage: fetch.sh [--packed] ID DEST [LIST]
#
# ID is that of a source, or of a file that a source comes with (its "with").
# LIST is third_party/components.json when it is not given. DEST must be
# absent or an empty folder. An archive is unpacked into it without its one
# top folder, after its SHA-256 matched the list. A git source becomes a
# checkout of the listed commit, fetched by its ref, so that the builds can
# ask git for their version stamps.
#
# With --packed DEST becomes the archive itself, byte for byte as it came,
# after its SHA-256 matched; what is inside is not looked at. There must be
# nothing at DEST then, and a git source is refused.
#
# It fails, and puts nothing into DEST, on an unknown ID, a source that
# cannot be fetched, a SHA-256 or a commit that differs from the list, and
# an archive that is not one folder.
#
# Needs git, curl, tar, jq, and sha256sum or shasum.

set -euo pipefail

# git, when it runs a script itself, as in a hook, names its own repository in
# these. They would go before the folder that git is told to work in here.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_COMMON_DIR GIT_NAMESPACE

die() {
	echo "fetch.sh: $*" >&2
	exit 1
}

packed=
if [ "${1:-}" = --packed ]; then
	packed=yes
	shift
fi
[ $# -eq 2 ] || [ $# -eq 3 ] || die "usage: fetch.sh [--packed] ID DEST [LIST]"
id=$1
dest=$2
list=${3:-$(cd "$(dirname "$0")/../.." && pwd)/third_party/components.json}

[ -f "$list" ] || die "no list at $list"
if [ -e "$dest" ]; then
	[ -z "$packed" ] || die "$dest is there already"
	[ -d "$dest" ] && [ -z "$(ls -A "$dest")" ] || die "$dest is there already and is not an empty folder"
fi

# field NAME prints that field of the source, or of the file that a source
# comes with, or nothing. The jq of Windows ends its lines with CR LF.
field() {
	jq -r --arg id "$id" --arg name "$1" \
		'.sources[] | (., (.with // [])[]) | select(.id == $id) | .[$name] // empty' "$list" | tr -d '\r'
}

found=$(field id) || die "cannot read $list"
[ "$found" = "$id" ] || die "no source \"$id\" in $list"

# Everything is made next to DEST and moved there when it has been checked.
parent=$(dirname "$dest")
mkdir -p "$parent"
work=$(mktemp -d "$parent/.fetch.XXXXXX")
trap 'rm -rf "$work"' EXIT

archive=$(field archive)
[ -z "$packed" ] || [ -n "$archive" ] || die "$id is not an archive in the list"
if [ -n "$archive" ]; then
	want=$(field sha256)
	curl -fsSL --retry 3 -o "$work/archive" "$archive" || die "$id: cannot download $archive"
	if command -v sha256sum >/dev/null 2>&1; then
		got=$(sha256sum <"$work/archive")
	else
		got=$(shasum -a 256 <"$work/archive")
	fi
	got=${got%% *}
	[ "$got" = "$want" ] || die "$id: the SHA-256 of $archive is $got, the list has $want"
	if [ -n "$packed" ]; then
		mv "$work/archive" "$dest"
		exit 0
	fi

	mkdir "$work/unpacked"
	tar -xf "$work/archive" -C "$work/unpacked" || die "$id: cannot unpack $archive"
	top=$(ls -A "$work/unpacked")
	[ -n "$top" ] && [ -d "$work/unpacked/$top" ] || die "$id: $archive is not one folder"
	source=$work/unpacked/$top
else
	git=$(field git)
	ref=$(field ref)
	commit=$(field commit)
	source=$work/checkout
	git init -q "$source"
	# The files as committed, on Windows too.
	git -C "$source" config core.autocrlf false
	# The whole history of the ref: git makes a short hash as long as the
	# number of objects asks for, and Hamlib puts one in its version.
	git -C "$source" fetch -q --no-tags "$git" "$ref" || die "$id: cannot fetch $ref from $git"
	got=$(git -C "$source" rev-parse --verify 'FETCH_HEAD^{commit}')
	[ "$got" = "$commit" ] || die "$id: $ref of $git is commit $got, the list has $commit"
	git -C "$source" checkout -q --detach "$got"
fi

if [ -d "$dest" ]; then
	rmdir "$dest"
fi
mv "$source" "$dest"
