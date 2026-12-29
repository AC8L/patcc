#!/usr/bin/env bash
# Says whether a change is documentation only, so that the build service
# can skip building it.
#
# Reads the changed paths on standard input, one a line, as
# "git diff --name-only --no-renames" prints them. Exits 0 when there is
# at least one path and every one is documentation, and 1 otherwise.
# Prints nothing.
#
# Documentation is this list and nothing else:
#   README.md, HAMLIB_AND_PAT.md, XARA.md, THIRD_PARTY_COMPONENTS.md,
#   CHECKLIST.md, CLAUDE.md and .gitignore at the top of the repository, and
#   everything under docs/.
# man/, LICENSE and internal/web/static/ are never on it.
#
# It fails towards building: no path, an empty line, a path with ".." in
# it, a name that git quoted and any path not on the list all mean that
# the build runs.

found=1
# The second test keeps a last line that has no newline.
while IFS= read -r path || [ -n "$path" ]; do
	case $path in
	*..* | \"*) exit 1 ;;
	README.md | HAMLIB_AND_PAT.md | XARA.md | THIRD_PARTY_COMPONENTS.md | CHECKLIST.md | CLAUDE.md | .gitignore | docs/?*) found=0 ;;
	*) exit 1 ;;
	esac
done

exit "$found"
