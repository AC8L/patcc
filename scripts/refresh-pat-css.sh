#!/usr/bin/env bash
# Copy Pat's built stylesheet, its fonts, Pat's licence and the notices of the
# libraries that Pat's page is made with into patcc's page.
#
#   scripts/refresh-pat-css.sh PAT_DIR
#
# PAT_DIR is a copy of Pat in which "bash web/make.bash" has been run. The
# copies are never edited by hand; what Pat lacks is in patcc.css.
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 PAT_DIR" >&2
  exit 2
fi
pat=$1
static="$(cd "$(dirname "$0")/.." && pwd)/internal/web/static"

css="$pat/web/dist/css/style.css"
if ! grep -q "prefers-color-scheme" "$css"; then
  echo "$css is missing or has no dark theme; build Pat's develop branch first" >&2
  exit 1
fi

mkdir -p "$static/css" "$static/fonts"
cp "$css" "$static/css/style.css"
for ext in eot ttf woff; do
  cp "$pat/web/dist/fonts/glyphicons-halflings-regular.$ext" "$static/fonts/"
done
cp "$pat/LICENSE" "$static/PAT-LICENSE"
# The stylesheet holds some of these libraries.
cp "$pat/web/dist/static/LICENSES.md" "$static/PAT-WEB-LICENSES.md"

if [ -e "$pat/.git" ]; then
  echo "copied from Pat $(git -C "$pat" rev-parse HEAD)"
fi
