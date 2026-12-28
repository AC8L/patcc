#!/usr/bin/env bash
# Tests kept.sh with a source and texts made here.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/kept.sh
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/said"
	failed=1
}

# same WHAT ARGUMENT... expects kept.sh to succeed.
same() {
	what=$1
	shift
	if bash "$script" "$@" >"$tmp/said" 2>&1; then ok "$what"; else bad "$what"; fi
}

# differs WHAT WORDS ARGUMENT... expects a failure whose message holds WORDS.
differs() {
	what=$1
	words=$2
	shift 2
	if bash "$script" "$@" >"$tmp/said" 2>&1; then
		bad "$what: it did not fail"
	elif ! grep '^kept\.sh: ' "$tmp/said" | grep -qF -- "$words"; then
		bad "$what: the message does not say $words"
	else
		ok "$what"
	fi
}

mkdir -p "$tmp/src/lib"
printf 'The licence.\n\nIts end.\n' >"$tmp/src/COPYING"
printf '/*\n * Copyright somebody\n *\n * You may.\n */\n\nint a;\n' >"$tmp/src/lib/a.c"
cat >"$tmp/text" <<'TEXT'
==== From COPYING ====

The licence.

Its end.

==== From lib/a.c ====

 * Copyright somebody
 *
 * You may.

==== Not from the source: a text of its own ====

Something else.
TEXT

same "the same file passes" "$tmp/src/COPYING" "$tmp/src" COPYING
same "a text with the parts as they are passes" "$tmp/text" "$tmp/src"

sed $'s/$/\r/' "$tmp/src/lib/a.c" >"$tmp/a.c"
mv "$tmp/a.c" "$tmp/src/lib/a.c"
same "a source file with other line ends passes" "$tmp/text" "$tmp/src"

printf 'The licence.\n\nIts end.\nAnd more.\n' >"$tmp/src/COPYING"
differs "a file that got longer fails" "COPYING" "$tmp/text" "$tmp/src" COPYING
differs "a licence file that got longer fails as a part" "from COPYING" "$tmp/text" "$tmp/src"
printf 'The licence.\n\nIts end.\n' >"$tmp/src/COPYING"

sed 's/You may\./You may not./' "$tmp/src/lib/a.c" >"$tmp/a.c"
mv "$tmp/a.c" "$tmp/src/lib/a.c"
differs "another notice in a source file fails" "from lib/a.c" "$tmp/text" "$tmp/src"
rm "$tmp/src/lib/a.c"
differs "a source file that is gone fails" "from lib/a.c" "$tmp/text" "$tmp/src"

printf '==== From COPYING ====\n\n==== Not from the source ====\n\nx\n' >"$tmp/empty"
differs "a part with nothing in it fails" "from COPYING" "$tmp/empty" "$tmp/src"
differs "a text that names no file fails" "names no file" "$tmp/src/COPYING" "$tmp/src"

exit "$failed"
