#!/usr/bin/env bash
# Tests docs-only.sh: which lists of changed paths are documentation only.

script="$(dirname "$0")/docs-only.sh"
n=0
failed=0

# check WHAT EXIT [PATH...] runs the script with the paths on standard
# input, one a line. It must exit with EXIT and print nothing.
check() {
	what=$1
	want=$2
	shift 2
	n=$((n + 1))
	out=$(
		if [ $# -gt 0 ]; then
			printf '%s\n' "$@"
		fi | bash "$script" 2>&1
	)
	got=$?
	if [ "$got" -eq "$want" ] && [ -z "$out" ]; then
		echo "ok $n - $what"
	else
		echo "not ok $n - $what (exit $got, want $want${out:+, printed: $out})"
		failed=1
	fi
}

check 'the README' 0 README.md
check 'the documents at the top' 0 README.md CHECKLIST.md CLAUDE.md .gitignore
check 'the document on Hamlib and Pat' 0 HAMLIB_AND_PAT.md
check 'the document on XARA' 0 XARA.md
check 'the page on third-party components' 0 THIRD_PARTY_COMPONENTS.md
check 'that page below the top' 1 internal/THIRD_PARTY_COMPONENTS.md
check 'another document at the top' 1 OTHER.md
check 'files under docs/' 0 docs/radio.png docs/sub/a.md
check 'no path at all' 1
check 'an empty line' 1 ''
check 'a manual page' 1 man/patcc.1
check 'the licence' 1 LICENSE
check 'the web page' 1 internal/web/static/index.html
check 'a document and code' 1 README.md internal/cli/cli.go
check 'a README below the top' 1 internal/README.md
check 'a path that leaves docs/' 1 docs/../main.go
check 'docs/ with nothing after it' 1 docs/
check 'a name git quoted' 1 '"docs/a b.png"'
check 'the version' 1 VERSION

exit "$failed"
