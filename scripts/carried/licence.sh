#!/usr/bin/env bash
# Says under which licence a Go module is, and gathers its licence text.
#
# Usage: licence.sh MODULE VERSION DIR TEXT
#
# DIR holds the module. TEXT, a file, gets the licence text. It prints one
# line of three parts with tabs between them: the licence as its SPDX id;
# a note, or nothing; and where the text is from when it is not from the
# module, or nothing.
#
# The licence is read from the text, which must be a licence known here from
# its first word to its last. Only the title and the copyright lines above it
# may differ. It never guesses. It fails, names the module and writes no text
# when the module has no licence file, more than one, or one that it does not
# know, and when a subfolder holds a licence or copyright file.
#
# The modules that need more than that are listed in one place, below.

set -euo pipefail

[ $# -eq 4 ] || {
	echo "licence.sh: usage: licence.sh MODULE VERSION DIR TEXT" >&2
	exit 1
}
module=$1
version=$2
dir=$3
text=$4
here=$(cd "$(dirname "$0")" && pwd)

die() {
	echo "licence.sh: $module $version: $*" >&2
	exit 1
}

# What a person has looked at, each for one version of one module only:
#   given    a file here with the text of a module that has no licence file,
#   given_sum    its SHA-256, and
#   given_from    where that text is from
#   told     a file in a subfolder that belongs with the licence text
#   note     what the manifest says about it
given="" given_sum="" given_from="" told="" note=""
case "$module $version" in
"github.com/harenber/Pat-PTB v0.0.1-beta1")
	given=$here/licences/Pat-PTB-v0.0.1-beta1.txt
	given_sum=f9e10b4bc626b7294922c256e7c8e6a5dde0c7f6a7ed8762f4a7272ec0c64447
	given_from="commit 86e72ff7aa7c10c186fd73142a42f55dd6efb1e8 of https://github.com/harenber/Pat-PTB"
	note="this version came without a licence file; its author put the code under this licence on 2026-12-13"
	;;
"github.com/la5nta/wl2k-go v1.0.2")
	told=lzhuf/COPYRIGHT
	note="its lzhuf part has a notice of its own, which is with the licence text"
	;;
esac

sum() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum
	else
		shasum -a 256
	fi | cut -d ' ' -f 1
}

# words FILE prints the text as one line of lower-case words and numbers,
# without the title and the copyright lines above it. A copyright line that
# speaks of what is allowed is not left out.
words() {
	LC_ALL=C awk '
		!body {
			line = tolower($0)
			gsub(/[^a-z0-9]+/, " ", line)
			gsub(/^ | $/, "", line)
			if (line == "" || line == "all rights reserved") next
			if (line ~ /^(the )?mit license( mit)?$/) next
			if (line ~ /^(the )?bsd [23] clause license$/) next
			if (line ~ /^(portions )?copyright / &&
				(" " line " ") !~ / (licen[sc]ed?|permi[a-z]*|grant[a-z]*|use[ds]?|only|may|must|not) /) next
			body = 1
		}
		{ print }' "$1" | LC_ALL=C tr '[:upper:]' '[:lower:]' | LC_ALL=C tr -cs 'a-z0-9' ' ' | sed 's/^ //; s/ $//'
}

# SPDX lets the MIT licence say "(including the next paragraph)" or not.
mit="permission is hereby granted free of charge to any person obtaining a copy of this software and associated documentation files the software to deal in the software without restriction including without limitation the rights to use copy modify merge publish distribute sublicense and or sell copies of the software and to permit persons to whom the software is furnished to do so subject to the following conditions the above copyright notice and this permission notice (including the next paragraph )?shall be included in all copies or substantial portions of the software the software is provided as is without warranty of any kind express or implied including but not limited to the warranties of merchantability fitness for a particular purpose and noninfringement in no event shall the authors or copyright holders be liable for any claim damages or other liability whether in an action of contract tort or otherwise arising from out of or in connection with the software or the use or other dealings in the software"

# In the BSD licences the numbers of the clauses and the names differ.
bsd_start="redistribution and use in source and binary forms with or without modification are permitted provided that the following conditions are met (1 )?redistributions of source code must retain the above copyright notice this list of conditions and the following disclaimer (2 )?redistributions in binary form must reproduce the above copyright notice this list of conditions and the following disclaimer in the documentation and or other materials provided with the distribution"
bsd_third="(3 )?neither the names? of ([a-z0-9]+ ){1,8}nor the names of its contributors may be used to endorse or promote products derived from this software without specific prior written permission"
bsd_end="this software is provided by the copyright holders and contributors as is and any express or implied warranties including but not limited to the implied warranties of merchantability and fitness for a particular purpose are disclaimed in no event shall the copyright (holders?|owner) or contributors be liable for any direct indirect incidental special exemplary or consequential damages including but not limited to procurement of substitute goods or services loss of use data or profits or business interruption however caused and on any theory of liability whether in contract strict liability or tort including negligence or otherwise arising in any way out of the use of this software even if advised of the possibility of such damage"

# The long ones are known by the SHA-256 of their words. Both were compared
# with the texts that Apache and Mozilla publish; in the MPL here the address
# at its end begins with http, where Mozilla's page has https now.
apache2=95f35d79ea3bab75c250549d6a03cef242e0547d78c99e26fcede49936fb0184
mpl2=f82071285728ca3ec7685ee9bc4acdae0b8267142a4d20b8f1805eabedb4a98a

# recognise FILE prints the SPDX id, or fails.
recognise() {
	words "$1" >"$work/words"
	if grep -qxE "$mit" "$work/words"; then
		echo MIT
	elif grep -qxE "$bsd_start $bsd_end" "$work/words"; then
		echo BSD-2-Clause
	elif grep -qxE "$bsd_start $bsd_third $bsd_end" "$work/words"; then
		echo BSD-3-Clause
	else
		case $(tr -d '\n' <"$work/words" | sum) in
		"$apache2") echo Apache-2.0 ;;
		"$mpl2") echo MPL-2.0 ;;
		*) return 1 ;;
		esac
	fi
}

[ -d "$dir" ] || die "no module at $dir"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# find_named OPTION... finds what is named like a licence below DIR, as also
# MIT-LICENSE.txt is.
find_named() {
	(cd "$dir" && find . "$@" \( -iname '*licen[sc]e*' -o -iname '*copying*' \
		-o -iname '*copyright*' -o -iname '*notice*' \) -print | sed 's,^\./,,' | LC_ALL=C sort)
}

# A folder of that name counts as well. Go leaves out folders named testdata.
find_named -mindepth 1 -name testdata -prune -o -mindepth 1 >"$work/named"
own=
others=
while IFS= read -r name; do
	if [ "$name" = "$told" ]; then
		continue
	fi
	case $name in
	*/*) others="$others $name" ;;
	*)
		if [ -d "$dir/$name" ]; then
			others="$others $name"
		else
			[ -z "$own" ] || die "more than one licence file: $own and $name"
			own=$name
		fi
		;;
	esac
done <"$work/named"
[ -z "$others" ] || die "a licence or copyright file that this script has not been told about:$others"
if [ -n "$told" ]; then
	[ -f "$dir/$told" ] || die "$told is not there"
fi

if [ -n "$own" ]; then
	file=$dir/$own
	given_from=
elif [ -n "$given" ]; then
	[ "$(sum <"$given")" = "$given_sum" ] || die "the licence text kept for it has changed"
	file=$given
else
	die "no licence file"
fi
licence=$(recognise "$file") || die "${file##*/} is not a licence text that this script knows"

cat "$file" >"$work/text" # a copy would be read-only, as a module's files are
if [ -n "$told" ]; then
	# bash 3.2, macOS's own, goes on when the file cannot be written.
	{
		printf '\n\n---- The file %s of %s %s ----\n\n' "$told" "$module" "$version"
		cat "$dir/$told"
	} >>"$work/text" || die "cannot add $told to the licence text"
fi
mkdir -p "$(dirname "$text")"
cat "$work/text" >"$text"
printf '%s\t%s\t%s\n' "$licence" "$note" "$given_from"
