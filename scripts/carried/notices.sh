#!/usr/bin/env bash
# Writes what an archive of patcc says about the programs in it.
#
# Usage: notices.sh MANIFEST OUT
#
# MANIFEST is the manifest.in.json that build.sh left, with the licence texts
# that build.sh gathered in licenses/ beside it. It is what gets packed into
# patcc, so "patcc components" says the same. OUT gets
#
#   THIRD-PARTY.md   each program with what is inside it: version, licence,
#                    what it was built from, by whom, where its source is
#   licenses/        the licence text of each component, as ID.txt: the one in
#                    third_party/licenses/, or the one that build.sh gathered.
#                    With Pat also pat-web/, the notices of the libraries in
#                    its web page (build-pat.sh)
#
# THIRD-PARTY.md is made from the manifest and fixed sentences alone.
#
# It fails, and puts nothing into OUT, when a component has no licence text,
# when one under the GPL or the LGPL has a source that sources.sh makes no
# archive of, and when OUT has one of the two already.

set -euo pipefail

die() {
	echo "notices.sh: $*" >&2
	exit 1
}

[ $# -eq 2 ] || die "usage: notices.sh MANIFEST OUT"
manifest=$1
out=$2
here=$(cd "$(dirname "$0")" && pwd)
kept=$here/../../third_party/licenses
gathered=$(dirname "$manifest")/licenses
[ -f "$manifest" ] || die "no manifest at $manifest"
[ ! -e "$out/THIRD-PARTY.md" ] && [ ! -e "$out/licenses" ] || die "$out has notices already"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/licenses"

jq -r '.components[].id' "$manifest" >"$work/ids" || die "cannot read $manifest"
[ -s "$work/ids" ] || die "$manifest names no component"
while IFS= read -r id; do
	text=$gathered/$id.txt
	[ -e "$text" ] || text=$kept/$id.txt
	[ -s "$text" ] || die "$id has no licence text"
	mkdir -p "$(dirname "$work/licenses/$id.txt")"
	cp "$text" "$work/licenses/$id.txt"
	if [ "$id" = pat ]; then
		[ -s "$gathered/pat-web/LICENSES.md" ] || die "the notices of Pat's web page are not there"
		cp -R "$gathered/pat-web" "$work/licenses/pat-web"
	fi
done <"$work/ids"

jq -r -L "$here" 'include "source-archive";
	def about:
		"",
		"- Built from: \(.from)",
		"- Built by: \(.built_by)\(if .inside then "" else ", not by its own project" end)",
		"- Licence: \(.licence), with the text in [licenses/\(.id).txt](licenses/\(.id).txt)",
		"- Source: <\(.source)>",
		(select(.licence | needs_source_archive)
			| "- Source archive in the release: `\(source_archive(.id; .version; .source))`"),
		(select(.note) | "- Note: \(.note)"),
		(select(.models) | "- Carried for these of Hamlib\u0027s models only: \(.models | map(tostring) | join(", "))"),
		(select(.id == "pat")
			| "- Its web page holds libraries of other projects. Their notices are the files in `licenses/pat-web/`, as they are in Pat\u0027s source.");
	.components as $all
	| "# Third-party components",
	"",
	"This patcc, for \(.platform), carries the programs below. They are the work of other projects, each under its",
	"own licence, and patcc runs them as separate programs. They are not the builds that those projects hand out:",
	"patcc\u0027s build service built them from the sources named here, with the scripts in `scripts/carried/` of",
	"<https://github.com/AC8L/patcc> at the version of this release.",
	"",
	"`patcc components` names the same components. The licence texts are in the folder `licenses`. Where a licence",
	"line joins several licences with AND, each is the licence of some part of that component. A program with a part",
	"under GPL-3.0-or-later goes out, as a whole, under the GPL version 3. patcc itself is under the MIT License, in",
	"the file `LICENSE`.",
	"",
	"Of each component under the GPL or the LGPL the release holds the source archive, under the name given here: it is",
	"beside this archive on <https://github.com/AC8L/patcc/releases>. A draft build belongs to no release and has no",
	"source archives beside it; the sources are then at the addresses given here.",
	($all[] | select(.inside == null) | . as $program
		| "",
		"## \(.name) \(.version)",
		about,
		($all[] | select(.inside == $program.id)
			| "",
			"### \(.name) \(.version)",
			"",
			"Inside \($program.name).",
			about))' "$manifest" >"$work/THIRD-PARTY.md" || die "cannot write THIRD-PARTY.md from $manifest"

mkdir -p "$out"
cp -R "$work/licenses" "$work/THIRD-PARTY.md" "$out/"
