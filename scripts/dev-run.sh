#!/usr/bin/env bash
# A trial run of patcc that touches nothing of the operator's: a pretend Pat,
# folders in a temp folder, and ports of its own. Ctrl-C ends it.
#
# Add radios of Hamlib's Dummy model only:
#
#   go run . add NAME --model 1 --addr 127.0.0.1:18090
#
# With --carried, patcc is one that carries programs: stand-ins for two Hamlibs
# and a Pat, so no Hamlib is needed. It is built from a copy of the files that
# git tracks. Models 1 and 2057 run on the first Hamlib, 2060 on the second;
# 2060 takes the pretend serial port that the script names, never a real one.
set -euo pipefail
cd "$(dirname "$0")/.."

carried=
if [ "${1-}" = --carried ]; then
  carried=1
fi

pat=127.0.0.1:18081
page=127.0.0.1:18090

# taken HOST:PORT says whether something listens there.
taken() { (exec 3<>"/dev/tcp/${1%:*}/${1#*:}") 2>/dev/null; }

for addr in "$pat" "$page"; do
  if taken "$addr"; then
    echo "$addr is taken; not starting" >&2
    exit 1
  fi
done

dir="$(mktemp -d)"
fakepat_pid=
patcc_pid=
finish() {
  trap '' INT TERM
  # patcc first: it stops every rigctld that it started.
  for pid in $patcc_pid $fakepat_pid; do
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
  rm -rf "$dir"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# standin COMPONENT VERSION MODELS PROGRAM... puts the stand-in into the folder
# of a carried component under the names of its programs. MODELS is a JSON list
# of the lines that "rigctl -l" lists besides the usual ones.
standin() {
  local folder="$dir/from/$1" version="$2" models="$3" name
  shift 3
  mkdir -p "$folder"
  for name in "$@"; do
    cp "$dir/standin" "$folder/$name$(go env GOEXE)"
  done
  printf '{"Version":"%s","Models":%s,"Trial":true}\n' "$version" "$models" >"$folder/testkit.json"
}

# component ID NAME VERSION FROM LICENCE is a manifest's entry, without the
# closing brace, so that more can follow.
component() {
  printf '{"id":"%s","name":"%s","version":"%s","from":"%s","licence":"%s",' "$1" "$2" "$3" "$4" "$5"
  printf '"source":"https://example.org/source/of/%s","built_by":"scripts/dev-run.sh"' "$1"
}

# pack_carried copies the source into the temp folder, puts stand-ins into the
# copy's payload and goes there; the working tree stays as it is.
pack_carried() {
  mkdir "$dir/src"
  git ls-files -z | tar --null -T - -cf - | tar -xf - -C "$dir/src"
  cd "$dir/src"
  go build -o "$dir/standin" ./internal/testkit/cmd/standin
  standin hamlib 4.7.2 '[]' rigctl rigctld
  standin hamlib-tx500mp '4.8~git' \
    '["  2060  Lab599                 TX-500MP                20250101.0      Stable      RIG_MODEL_LAB599_TX500MP"]' \
    rigctl rigctld
  standin pat 1.1.0 '[]' pat
  {
    printf '{"platform":"%s/%s","components":[\n' "$(go env GOOS)" "$(go env GOARCH)"
    component hamlib Hamlib 4.7.2 "release 4.7.2" LGPL-2.1-or-later
    printf '},\n'
    component hamlib-tx500mp "Hamlib for the Lab599 TX-500MP" '4.8~git' "a stand-in commit" LGPL-2.1-or-later
    printf ',"note":"AC8L\x27s build","models":[2060]},\n'
    component pat Pat 1.1.0 "release 1.1.0" MIT
    printf '},\n'
    component libusb libusb 1.0.29 "release 1.0.29" LGPL-2.1-or-later
    printf ',"inside":"hamlib"}\n]}\n'
  } >"$dir/manifest.json"
  go run ./internal/carried/cmd/pack -manifest "$dir/manifest.json" -from "$dir/from" \
    -out internal/carried/payload

  # A plain file, as the tests use: the stand-in rigctld opens no port.
  : >"$dir/pretend-port"
  unset PATCC_HAMLIB_DIR # or the carried Hamlibs would not be used
  echo "a radio of the second Hamlib:"
  echo "  go run . add NAME --model 2060 --port $dir/pretend-port --addr $page"
}

if [ -n "$carried" ]; then
  pack_carried
fi

# Built, not "go run", so that the process ids are those of the programs.
go build -o "$dir/fakepat" ./internal/fakepat/cmd/fakepat
go build -o "$dir/patcc" .

"$dir/fakepat" -addr "$pat" &
fakepat_pid=$!
until taken "$pat"; do
  kill -0 "$fakepat_pid" 2>/dev/null || exit 1
  sleep 0.1
done
kill -0 "$fakepat_pid" 2>/dev/null || exit 1 # another program was faster

# There is no Pat program here on purpose: "Start Pat" must not run a real one.
unset PATCC_ADDR PATCC_WITH_PAT
PATCC_CONFIG_DIR="$dir/config" \
PATCC_STATE_DIR="$dir/state" \
PATCC_PAT_ADDR="http://$pat" \
PATCC_PAT_BIN="$dir/no-pat" \
PATCC_FIRST_PORT=45900 \
  "$dir/patcc" http -a "$page" &
patcc_pid=$!
wait "$patcc_pid"
