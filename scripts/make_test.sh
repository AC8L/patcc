#!/usr/bin/env bash
# Tests make.bash in a folder made here, with stand-ins for go and docker, so
# that nothing is built and nothing is fetched. What the stand-ins were asked
# is in a log.

here=$(cd "$(dirname "$0")" && pwd)
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/said"
	[ ! -f "$tmp/log" ] || sed 's/^/    log: /' "$tmp/log"
	failed=1
}

# Only these programs of the system, so that a Docker that is installed is
# not found.
mkdir "$tmp/bin" "$tmp/docker"
for tool in bash cat chmod cut dirname env find grep id ls mkdir mktemp mv rm sed sort tar touch; do
	ln -s "$(command -v "$tool")" "$tmp/bin/$tool"
done
for tool in sha256sum shasum; do
	if command -v "$tool" >/dev/null 2>&1; then ln -s "$(command -v "$tool")" "$tmp/bin/$tool"; fi
done

# go says which computer this is from MACHINE, and writes a patcc that logs
# what it is asked, and that fails with the words of CHECK_FAILS when it is set.
cat >"$tmp/bin/go" <<'GO'
#!/usr/bin/env bash
echo "go $* [GOOS=${GOOS-} CGO_ENABLED=${CGO_ENABLED-}]" >>"$LOG"
case "$1 ${2-}" in
"env GOHOSTOS") echo "${MACHINE%/*}" ;;
"env GOHOSTARCH") echo "${MACHINE#*/}" ;;
"env GOEXE") [ "$GOOS" != windows ] || echo .exe ;;
"run ./internal/carried/cmd/pack") echo "payload: $(ls -A internal/carried/payload | tr '\n' ' ')" >>"$LOG" ;;
"build -o")
	cat >"$3" <<'PATCC'
#!/usr/bin/env bash
echo "patcc $*" >>"$LOG"
[ -z "${CHECK_FAILS-}" ] || { echo "$CHECK_FAILS" >&2; exit 1; }
PATCC
	chmod +x "$3"
	;;
esac
GO
# docker leaves a manifest in the folder that is /out in the container.
cat >"$tmp/docker/docker" <<'DOCKER'
#!/usr/bin/env bash
echo "docker $*" >>"$LOG"
for word in "$@"; do
	case $word in
	*:/out) : >"${word%:/out}/manifest.in.json" ;;
	esac
done
DOCKER
chmod +x "$tmp/bin/go" "$tmp/docker/docker"
ln -s "$(command -v tr)" "$tmp/bin/tr"

# A folder like the repository, with a payload that somebody left.
mkdir -p "$tmp/top/third_party/licenses" "$tmp/top/third_party/patches" "$tmp/top/scripts/carried" "$tmp/top/internal/carried/payload/files"
cp "$here/../make.bash" "$tmp/top/"
echo '{}' >"$tmp/top/third_party/components.json"
echo text >"$tmp/top/third_party/licenses/a.txt"
echo patch >"$tmp/top/third_party/patches/a.patch"
# For macOS make.bash runs these two itself. The second leaves a manifest in
# the folder that is its last argument.
cat >"$tmp/top/scripts/carried/prepare.sh" <<'PREPARE'
echo "prepare.sh $*" >>"$LOG"
PREPARE
cat >"$tmp/top/scripts/carried/build.sh" <<'BUILD'
echo "build.sh $* [PATCC_XARA_TESTS=${PATCC_XARA_TESTS-}]" >>"$LOG"
for out in "$@"; do :; done
: >"$out/manifest.in.json"
BUILD
: >"$tmp/top/internal/carried/payload/.keep"
: >"$tmp/top/internal/carried/payload/manifest.json"

# make MACHINE DOCKER ARGUMENT... runs make.bash as on MACHINE, with docker
# when DOCKER is "docker". It starts a new log.
make() {
	machine=$1
	path=$tmp/bin
	[ "$2" != docker ] || path=$path:$tmp/docker
	shift 2
	: >"$tmp/log"
	env -i PATH="$path" LOG="$tmp/log" MACHINE="$machine" TMPDIR="$tmp" GOOS=plan9 GOFLAGS=-x \
		PATCC_XARA_TESTS=1 CHECK_FAILS="${CHECK_FAILS-}" \
		bash "$tmp/top/make.bash" "$@" >"$tmp/said" 2>&1
}

logged() { grep -qF -- "$1" "$tmp/log"; }
said() { grep -qF -- "$1" "$tmp/said"; }

if make linux/amd64 docker --with-everything; then
	bad "an option that it does not know: it did not fail"
elif ! said "usage: ./make.bash"; then
	bad "an option that it does not know: the usage is not said"
else ok "an option that it does not know"; fi

if make linux/amd64 docker --help && said "Usage: ./make.bash" && ! said "set -euo" && [ ! -s "$tmp/log" ]; then
	ok "--help says how it is used and builds nothing"
else bad "--help"; fi

if make linux/amd64 docker --without-hamlib --without-pat --without-xara && logged "go build -o patcc . [GOOS=linux CGO_ENABLED=0]" &&
	! logged docker && ! logged "go run" && said "carries nothing, and uses the Hamlib, the Pat and the XARA that are installed" && [ -x "$tmp/top/patcc" ]; then
	ok "without all three it is a plain build, for this computer"
else bad "without all three"; fi
rm -f "$tmp/top/patcc"

if make windows/amd64 docker --without-hamlib --without-pat --without-xara && [ -x "$tmp/top/patcc.exe" ]; then
	ok "without all three on Windows it builds patcc.exe"
else bad "without all three on Windows"; fi
rm -f "$tmp/top/patcc.exe"

for machine in windows/amd64 darwin/amd64 linux/arm; do
	if make "$machine" docker; then
		bad "$machine: it did not fail"
	elif ! said "cannot be built on $machine" || ! said "/releases" || ! said "--without-hamlib --without-pat --without-xara"; then
		bad "$machine: it does not say what to do instead"
	elif [ -e "$tmp/top/.build" ] || logged docker; then
		bad "$machine: it began to build"
	else ok "$machine cannot build the programs, and says what to do instead"; fi
done

if make linux/arm64 none; then
	bad "no Docker: it did not fail"
elif ! said "Docker is not here" || ! said "/releases"; then
	bad "no Docker: it does not say so"
else ok "Linux without Docker"; fi

system=$(sed -n 's/^system=//p' "$tmp/top/make.bash")
built=$tmp/top/.build/carried/linux-arm64
if ! make linux/arm64 docker; then
	bad "all in one: it failed"
elif ! logged "$system bash -c" || ! logged " make.bash linux/arm64 " || ! logged "$tmp/top:/patcc:ro" || ! logged "$built:/out"; then
	bad "all in one: the container is not asked as it should be"
elif ! logged "pack -manifest $built/manifest.in.json -from $built -out internal/carried/payload"; then
	bad "all in one: the programs are not packed"
elif ! logged "payload: .keep " || [ ! -f "$tmp/top/internal/carried/payload/manifest.json" ]; then
	bad "all in one: the payload that was left got in, or the folder's own was touched"
elif ! logged "patcc carried-check" || [ ! -x "$tmp/top/patcc" ] || ! said "carries Hamlib, Pat and XARA"; then
	bad "all in one: patcc is not checked or not there"
elif [ ! -s "$built.key" ]; then
	bad "all in one: no key is kept"
else ok "all in one: built in the container, packed in a copy, checked"; fi

if make linux/arm64 docker && ! logged docker && logged "go build" && said "built already"; then
	ok "a second run builds patcc only"
else bad "a second run"; fi

echo "# changed" >>"$tmp/top/scripts/carried/build.sh"
if make linux/arm64 docker && logged docker; then
	ok "a changed script builds the programs again"
else bad "a changed script"; fi

echo changed >>"$tmp/top/third_party/patches/a.patch"
if make linux/arm64 docker && logged docker; then
	ok "a changed patch builds the programs again"
else bad "a changed patch"; fi

# Git keeps no empty folder, so the folder is gone once no patch is left.
rm -r "$tmp/top/third_party/patches"
if make linux/arm64 docker && logged docker && make linux/arm64 docker && ! logged docker && said "built already"; then
	ok "without a folder of patches it builds, and keeps what it built"
else bad "without a folder of patches"; fi

if make linux/arm64 docker --without-pat && logged " make.bash linux/arm64 --without-pat" &&
	logged "$built-without-pat:/out" && said "carries Hamlib and XARA, and uses the Pat that is installed"; then
	ok "--without-pat goes to the container, into a folder of its own"
else bad "--without-pat"; fi

if make linux/arm64 docker --without-hamlib && logged " make.bash linux/arm64 --without-hamlib" &&
	said "carries Pat and XARA, and uses the Hamlib that is installed"; then
	ok "--without-hamlib goes to the container"
else bad "--without-hamlib"; fi

if make linux/arm64 docker --without-xara && logged " make.bash linux/arm64 --without-xara" &&
	logged "$built-without-xara:/out" && said "carries Hamlib and Pat, and uses the XARA that is installed"; then
	ok "--without-xara goes to the container, into a folder of its own"
else bad "--without-xara"; fi

if make linux/arm64 docker --without-hamlib --without-pat &&
	logged " make.bash linux/arm64 --without-hamlib --without-pat" &&
	said "carries XARA, and uses the Hamlib and the Pat that are installed"; then
	ok "two options leave one program"
else bad "two options"; fi

mac=$tmp/top/.build/carried/darwin-arm64
if make darwin/arm64 none && logged "prepare.sh --check darwin/arm64" && logged "build.sh darwin/arm64 $mac [" &&
	said "carries Hamlib, Pat and XARA"; then
	ok "on macOS it builds without Docker"
else bad "on macOS"; fi
if logged "[PATCC_XARA_TESTS=]"; then
	ok "the caller's PATCC_XARA_TESTS does not reach build.sh"
else bad "the caller's PATCC_XARA_TESTS reaches build.sh"; fi

libasound="XARA needs the system's libasound: the package libasound2, or libasound2t64 on newer systems. Or build without XARA: ./make.bash --without-xara"
# What the check says on a Linux without ALSA's library, and what it says of
# another fault.
no_alsa="xara: xara --version failed: exit status 127: xara: error while loading shared libraries: libasound.so.2: cannot open shared object file"
no_model="hamlib-tx500mp: it must list model 2060, which it is carried for, but it does not"
rm -f "$tmp/top/patcc"
if CHECK_FAILS=$no_alsa make linux/arm64 docker; then
	bad "a check that lacks libasound: it did not fail"
elif ! logged "patcc carried-check" || ! said "$no_alsa" || ! said "$libasound"; then
	bad "a check that lacks libasound: its own words, libasound2 or --without-xara are not said"
elif [ -e "$tmp/top/patcc" ]; then
	bad "a check that lacks libasound: it left a patcc"
else ok "a check that lacks libasound names the package and --without-xara, and leaves no patcc"; fi

if CHECK_FAILS=$no_model make linux/arm64 docker; then
	bad "a check that fails otherwise: it did not fail"
elif ! logged "patcc carried-check" || ! said "$no_model"; then
	bad "a check that fails otherwise: its own words are not said"
elif said libasound || [ -e "$tmp/top/patcc" ]; then
	bad "a check that fails otherwise: it names libasound, or left a patcc"
else ok "a check that fails otherwise on Linux does not name libasound"; fi

if CHECK_FAILS=$no_alsa make darwin/arm64 none; then
	bad "a failed check on macOS: it did not fail"
elif ! logged "patcc carried-check" || ! said "$no_alsa" || said "$libasound" || [ -e "$tmp/top/patcc" ]; then
	bad "a failed check on macOS"
else ok "a failed check on macOS names no package of Linux"; fi

if CHECK_FAILS=$no_model make linux/arm64 docker --without-xara; then
	bad "a failed check without XARA: it did not fail"
elif ! logged "patcc carried-check" || said libasound || [ -e "$tmp/top/patcc" ]; then
	bad "a failed check without XARA"
else ok "the same without XARA does not name libasound"; fi

workflow=$(sed -n 's/.*&debian11 //p' "$here/../.github/workflows/ci.yml")
if [ -n "$system" ] && [ "$system" = "$workflow" ]; then
	ok "the system is the one that the workflow names"
else
	echo "make.bash: $system; the workflow: $workflow" >"$tmp/said"
	bad "the system is not the one that the workflow names"
fi

exit "$failed"
