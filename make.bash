#!/usr/bin/env bash
# Builds patcc from this source with Hamlib, Pat and XARA inside it, for the
# computer that it runs on: the same programs, built by the same scripts, as
# in an archive of a release.
#
# Usage: ./make.bash [--without-hamlib] [--without-pat] [--without-xara]
#
# The patcc that it builds carries the released Hamlib, the Hamlib for the
# Lab599 TX-500MP, Pat and the XARA modem, as third_party/components.json
# names them. --without-hamlib leaves both Hamlibs out, --without-pat leaves
# Pat out, and --without-xara leaves XARA out: such a patcc uses the one that
# is installed. With all three options this is a plain "go build", which works
# wherever Go does.
#
# The programs to carry can be built on
#   macOS with Apple silicon, with Xcode's command line tools and a few
#     tools of Homebrew. The script names those that are missing and
#     installs nothing.
#   Linux on x86-64 or 64-bit Arm, with Docker. They are built in a container
#     of Debian 11, so that they run on older systems too.
# Elsewhere take the archive of a release.
#
# The result is ./patcc. The carried programs are kept in .build/ and are
# built again only when their sources, their scripts or the options changed.
# patcc itself is built in a copy of this folder, so that the folder gets
# nothing else.
#
# It needs Go, and the network for the sources. XARA is built with a Rust that
# the build fetches for itself and removes again; none has to be installed. It
# fails when a step fails, and when the built patcc does not carry what it
# should.

set -euo pipefail

die() {
	echo "make.bash: $*" >&2
	exit 1
}

# The system that the programs for Linux are built in. The workflow names the
# same one; scripts/make_test.sh compares the two.
system=debian:bullseye-20260824@sha256:6f519a81440354a85eb592c5f32109ab80605f6b892455983a6f618bf87fabe9
releases=https://github.com/AC8L/patcc/releases

without_hamlib=
without_pat=
without_xara=
for arg in "$@"; do
	case $arg in
	--without-hamlib) without_hamlib=1 ;;
	--without-pat) without_pat=1 ;;
	--without-xara) without_xara=1 ;;
	-h | --help)
		sed -n '2,/^$/s/^# \{0,1\}//p' "$0"
		exit 0
		;;
	*) die "knows no $arg; usage: ./make.bash [--without-hamlib] [--without-pat] [--without-xara]" ;;
	esac
done
options=${without_hamlib:+ --without-hamlib}${without_pat:+ --without-pat}${without_xara:+ --without-xara}
options=${options# }
nothing="./make.bash --without-hamlib --without-pat --without-xara"

cd "$(dirname "$0")"
top=$PWD
command -v go >/dev/null 2>&1 || die "Go is not here; it is at https://go.dev/dl/"

# For this computer, whatever the caller's settings say, and without cgo, as
# the patcc of a release.
unset GOFLAGS
# With it build.sh would run XARA's own tests, which open TCP ports and start
# XARA's programs. That is for the build service, not for a builder's computer.
unset PATCC_XARA_TESTS
GOOS=$(go env GOHOSTOS)
GOARCH=$(go env GOHOSTARCH)
export GOOS GOARCH CGO_ENABLED=0
target=$GOOS/$GOARCH
program=patcc$(go env GOEXE)

if [ -n "$without_hamlib" ] && [ -n "$without_pat" ] && [ -n "$without_xara" ]; then
	go build -o "$program" .
	echo "Built ./$program. It carries nothing, and uses the Hamlib, the Pat and the XARA that are installed."
	exit 0
fi

case $target in
darwin/arm64 | linux/amd64 | linux/arm64) ;;
*)
	die "Hamlib, Pat and XARA cannot be built on $target. Take the archive of a release, at $releases," \
		"or build a patcc that carries nothing: $nothing"
	;;
esac

# The SHA-256 of what it reads.
sum() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi | cut -d ' ' -f 1
}

# Everything that decides what the carried programs are.
key=$(
	{
		echo "$target $options $system"
		# Git keeps no empty folder, so third_party/patches is gone once no
		# patch is left.
		folders="third_party/licenses scripts/carried"
		[ ! -d third_party/patches ] || folders="third_party/patches $folders"
		# $folders is several words.
		# shellcheck disable=SC2086
		find third_party/components.json $folders -type f | LC_ALL=C sort |
			while IFS= read -r file; do
				echo "$file"
				cat "$file"
			done
	} | sum
)

built=$top/.build/carried/$GOOS-$GOARCH${without_hamlib:+-without-hamlib}${without_pat:+-without-pat}${without_xara:+-without-xara}
if [ -f "$built/manifest.in.json" ] && [ "$(cat "$built.key" 2>/dev/null)" = "$key" ]; then
	echo "The programs to carry are built already, in $built"
else
	rm -rf "$built" "$built.key"
	mkdir -p "$built"
	export PATCC_BUILT_BY="make.bash, on the builder's own computer"
	echo "Building the programs to carry. This takes several minutes."
	case $GOOS in
	darwin)
		bash scripts/carried/prepare.sh --check "$target"
		# $options is several words, or none.
		# shellcheck disable=SC2086
		bash scripts/carried/build.sh $options "$target" "$built"
		;;
	linux)
		command -v docker >/dev/null 2>&1 ||
			die "Docker is not here, and the programs to carry are built in a container." \
				"Install Docker, or take the archive of a release, at $releases," \
				"or build a patcc that carries nothing: $nothing"
		# The container works as root. What it leaves is given to the caller, so
		# that the next run can remove it.
		docker run --rm -e PATCC_BUILT_BY -e OWNER="$(id -u):$(id -g)" \
			-v "$top:/patcc:ro" -v "$built:/out" "$system" bash -c '
				cd /patcc/scripts/carried && bash prepare.sh "$1" && bash build.sh $2 "$1" /out
				status=$?
				chown -R "$OWNER" /out
				exit $status' make.bash "$target" "$options"
		;;
	esac
	echo "$key" >"$built.key"
fi

work=$(mktemp -d)
# Go makes its module folders read-only.
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
mkdir "$work/src"
tar --exclude ./.git --exclude ./.build --exclude ./dist -cf - . | tar -xf - -C "$work/src"
# A payload that was left in this folder is not what this build carries.
find "$work/src/internal/carried/payload" -mindepth 1 -maxdepth 1 ! -name .keep -exec rm -rf {} +
(
	cd "$work/src"
	go run ./internal/carried/cmd/pack -manifest "$built/manifest.in.json" -from "$built" -out internal/carried/payload
	go build -o "$work/$program" .
)

# The built patcc runs what it carries, and fails if that is not what the
# manifest says.
status=0
"$work/$program" carried-check 2>"$work/said" || status=$?
cat "$work/said" >&2
if [ "$status" -ne 0 ]; then
	# On a Linux without ALSA's library XARA cannot start, and the check then
	# says that libasound is missing. It can fail for other reasons too.
	[ "$GOOS" != linux ] || [ -n "$without_xara" ] || ! grep -q libasound "$work/said" ||
		die "XARA needs the system's libasound: the package libasound2, or libasound2t64 on newer systems." \
			"Or build without XARA: ./make.bash --without-xara"
	exit 1
fi
mv "$work/$program" "$top/$program"

# Names as a sentence has them: "a", "a and b", "a, b and c".
listed() {
	local all=$1
	shift
	while [ $# -gt 1 ]; do
		all="$all, $1"
		shift
	done
	[ $# -eq 0 ] || all="$all and $1"
	echo "$all"
}
inside=()
outside=()
if [ -z "$without_hamlib" ]; then inside+=(Hamlib); else outside+=("the Hamlib"); fi
if [ -z "$without_pat" ]; then inside+=(Pat); else outside+=("the Pat"); fi
if [ -z "$without_xara" ]; then inside+=(XARA); else outside+=("the XARA"); fi
carries=$(listed "${inside[@]}")
case ${#outside[@]} in
0) ;;
1) carries="$carries, and uses $(listed "${outside[@]}") that is installed" ;;
*) carries="$carries, and uses $(listed "${outside[@]}") that are installed" ;;
esac
echo "Built ./$program. It carries $carries; \"./$program components\" names each part."
echo "Start it with: ./$program http"
