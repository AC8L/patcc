#!/usr/bin/env bash
# Writes what an archive of patcc says about the work of others in it: what is
# inside patcc itself, and the programs that it carries.
#
# Usage: notices.sh MANIFEST PATCC OUT
#
# MANIFEST is the manifest.in.json that build.sh left, with the licence texts
# that build.sh gathered in licenses/ beside it. It is what gets packed into
# patcc, so "patcc components" says the same. PATCC is the folder that
# modules.sh made for the built patcc. OUT gets
#
#   THIRD-PARTY.md   what is inside patcc itself, then each program with what is inside it: version, licence,
#                    what it was built from, by whom, where its source is
#   licenses/        the licence text of each component, as ID.txt: the one in
#                    third_party/licenses/, or the one that build.sh gathered.
#                    With Pat also pat-web/, the notices of the libraries in
#                    its web page (build-pat.sh). In patcc/ are the texts for
#                    patcc itself: those of PATCC, and in page/ those of
#                    the stylesheet and the font, from internal/web/static/
#
# THIRD-PARTY.md is made from the manifest, what modules.sh wrote, the address
# of each project in third_party/components.json, and fixed sentences.
#
# It fails, and puts nothing into OUT, when a component or a part of patcc has
# no licence text, when one that needs a source archive (source-archive.jq) has
# a source that sources.sh makes no archive of, when a component is inside one
# that is not a program of the manifest, since such a one would be left out,
# and when OUT has one of the two already.

set -euo pipefail

die() {
	echo "notices.sh: $*" >&2
	exit 1
}

[ $# -eq 3 ] || die "usage: notices.sh MANIFEST PATCC OUT"
manifest=$1
patcc=$2
out=$3
here=$(cd "$(dirname "$0")" && pwd)
kept=$here/../../third_party/licenses
list=$here/../../third_party/components.json
page=$here/../../internal/web/static
gathered=$(dirname "$manifest")/licenses
[ -f "$manifest" ] || die "no manifest at $manifest"
[ -s "$patcc/modules.txt" ] || die "nothing of modules.sh in $patcc"
[ ! -e "$out/THIRD-PARTY.md" ] && [ ! -e "$out/licenses" ] || die "$out has notices already"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/licenses"

jq -r '.components[].id' "$manifest" >"$work/ids" || die "cannot read $manifest"
[ -s "$work/ids" ] || die "$manifest names no component"
lost=$(jq -r '[.components[] | select(.inside == null) | .id] as $programs
	| .components[] | select(.inside) | select(.inside as $in | $programs | index($in) | not) | .id' "$manifest") ||
	die "cannot read $manifest"
[ -z "$lost" ] || die "inside something that is not a program of the manifest:" $lost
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

mkdir -p "$work/licenses/patcc/page"
while IFS=$'\t' read -r id _; do
	[ -s "$patcc/licenses/$id.txt" ] || die "$id, inside patcc, has no licence text"
	mkdir -p "$(dirname "$work/licenses/patcc/$id.txt")"
	cp "$patcc/licenses/$id.txt" "$work/licenses/patcc/$id.txt"
done <"$patcc/modules.txt"
for text in PAT-LICENSE PAT-WEB-LICENSES.md; do
	[ -s "$page/$text" ] || die "$text of patcc's page is not there"
	cp "$page/$text" "$work/licenses/patcc/page/$text"
done

jq -r -L "$here" --rawfile modules "$patcc/modules.txt" --slurpfile list "$list" 'include "source-archive";
	.components as $all
	# A source inside several programs has the id SOURCE-in-PROGRAM. A Go module
	# is not in the list, and has no line for its project.
	| def project: (.id | sub("-in-.*"; "")) as $id
		| $list[0].sources[] | select(.id == $id) | "- Project: <\(.home)>";
	def about:
		"",
		project,
		"- Built from: \(.from)",
		"- Built by: \(.built_by)\(if .inside then "" else ", not by its own project" end)",
		"- Licence: \(.licence), with the text in [licenses/\(.id).txt](licenses/\(.id).txt)",
		"- Source: <\(.source)>",
		(select(needs_source_archive($all))
			| "- Source archive in the release: `\(source_archive(.id; .version; .source))`"),
		(select(.licence | asks_for_source | not) | parts_with_source($all) | select(length > 0)
			| "- Why its source archive is there: \(join(", ")) is linked into it. With that archive and the one of the part you can change the part and build the program with it again."),
		(select(.note) | "- Note: \(.note)"),
		(select(.models) | "- Carried for these of Hamlib\u0027s models only: \(.models | map(tostring) | join(", "))"),
		(select(.id == "pat")
			| "- Its web page holds libraries of other projects. Their notices are the files in `licenses/pat-web/`, as they are in Pat\u0027s source.");
	"# Third-party components",
	"",
	"This is patcc for \(.platform). It holds the work of other projects, each under its own licence: parts inside the",
	"program patcc itself, and whole programs that it carries. The licence texts are in the folder `licenses`. patcc",
	"itself is under the MIT License, in the file `LICENSE`.",
	"",
	"## Inside patcc itself",
	($modules | rtrimstr("\n") | split("\n")[] | split("\t")
		| "",
		"### \(.[1]) \(.[2])",
		"",
		"- Built from: \(.[4])",
		"- Licence: \(.[3]), with the text in [licenses/patcc/\(.[0]).txt](licenses/patcc/\(.[0]).txt)",
		"- Source: <\(.[5])>",
		(select(.[6] != "") | "- Note: \(.[6])")),
	"",
	"### The stylesheet and the font of Pat",
	"",
	"- patcc\u0027s web page uses copies of them.",
	"- Licence: MIT, with the text in [licenses/patcc/page/PAT-LICENSE](licenses/patcc/page/PAT-LICENSE)",
	"- The stylesheet holds those of Bootstrap, which the font comes with, bootstrap-select and bootstrap-tokenfield.",
	"  Their notices are in [licenses/patcc/page/PAT-WEB-LICENSES.md](licenses/patcc/page/PAT-WEB-LICENSES.md). That is",
	"  Pat\u0027s file for its whole web page, so it also names libraries that are not in patcc.",
	"- Source: <https://github.com/la5nta/pat>",
	"",
	"## The programs that patcc carries",
	"",
	"patcc runs the programs below as separate programs. They are not the builds that their projects hand out:",
	"patcc\u0027s build service built them from the sources named here, with the scripts in `scripts/carried/` of",
	"<https://github.com/AC8L/patcc> at the version of this release. `patcc components` names the same components.",
	"",
	"Where a licence line joins several licences with AND, each is the licence of some part of that component. A program",
	"with a part under GPL-3.0-or-later goes out, as a whole, under the GPL version 3.",
	"",
	"Of each component under the GPL or the LGPL, and of each program with such a part linked in, the release holds the",
	"source archive, under the name given here: it is beside this archive on",
	"<https://github.com/AC8L/patcc/releases>. A draft build belongs to no release. The run on GitHub that made it has",
	"the source archives as its artifact `sources`.",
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
