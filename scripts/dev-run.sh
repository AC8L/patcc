#!/usr/bin/env bash
# A trial run of patcc that touches nothing of the operator's: a pretend Pat,
# folders in a temp folder, and ports of its own. Ctrl-C ends it.
#
# Add radios of Hamlib's Dummy model only:
#
#   go run . add NAME --model 1 --addr 127.0.0.1:18090
set -euo pipefail
cd "$(dirname "$0")/.."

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
