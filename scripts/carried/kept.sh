#!/usr/bin/env bash
# Compares a licence text of third_party/licenses/ with the source it was
# taken from. The texts are kept by hand, so a new version of a source could
# come with another licence and nobody would see it.
#
# Usage: kept.sh TEXT SRC [FILE]
#
# SRC is the source, as fetch.sh leaves it. With FILE, TEXT must be the same as
# that file of it, byte for byte.
#
# Without FILE, TEXT is made of parts, each after a line "==== From FILE ====".
# A part with a licence as a file of its own, named COPYING and so on, must be
# that whole file. Any other is the notice of a source file, and must be in that
# file as it stands. Empty lines around a part do not count, nor whether a line
# ends with LF or CR LF. A part after
# another line that begins with "==== " is not from the source, and is not
# compared.
#
# It fails and names the file when one differs or is not there, and when TEXT
# names no file.

set -euo pipefail

die() {
	echo "kept.sh: $*" >&2
	exit 1
}

[ $# -eq 2 ] || [ $# -eq 3 ] || die "usage: kept.sh TEXT SRC [FILE]"
text=$1
src=$2
[ -s "$text" ] || die "no text at $text"

if [ $# -eq 3 ]; then
	cmp "$text" "$src/$3" >&2 || die "$text is not the $3 of its source"
	exit 0
fi

files=$(sed -n 's/^==== From \(.*\) ====$/\1/p' "$text")
[ -n "$files" ] || die "$text names no file that it is from"
while IFS= read -r file; do
	[ -s "$src/$file" ] || die "$text has a part from $file, which its source does not have"
	case ${file##*/} in
	COPYING* | LICEN[CS]E*) whole=1 ;;
	*) whole=0 ;;
	esac
	LC_ALL=C awk -v wanted="==== From $file ====" -v whole="$whole" '
		function trimmed(lines) {
			sub(/^\n+/, "", lines)
			sub(/\n+$/, "", lines)
			return lines
		}
		FNR == 1 { input++ }
		{ sub(/\r$/, "") }
		input == 1 && /^==== / { inside = $0 == wanted; next }
		input == 1 { if (inside) part = part $0 "\n"; next }
		{ source = source $0 "\n" }
		END {
			part = trimmed(part)
			if (part == "") exit 1
			if (whole) exit part != trimmed(source)
			# With a line end on both sides, so that whole lines are compared.
			exit !index("\n" source, "\n" part "\n")
		}' "$text" "$src/$file" || die "the part of $text from $file is not in that file of its source"
done <<<"$files"
