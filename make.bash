#!/usr/bin/env bash
# Builds patcc from this source with Hamlib and Pat inside it, for the
# computer that it runs on: the same programs, built by the same scripts, as
# in an archive of a release.
#
# Usage: ./make.bash [--without-hamlib] [--without-pat]
#
# The patcc that it builds carries the released Hamlib, the Hamlib for the
# Lab599 TX-500MP and Pat, as third_party/components.json names them.
# --without-hamlib leaves both Hamlibs out, and --without-pat leaves Pat out:
# such a patcc uses the one that is installed. With both options this is a
# plain "go build", which works wherever Go does.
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
# It needs Go, and the network for the sources. It fails when a step fails,
# and when the built patcc does not carry what it should.

set -euo pipefail

die() {
	echo "make.bash: $*" >&2
	exit 1
}

# The system that the programs for Linux and Windows are built in. The
# workflow names the same one; scripts/make_test.sh compares the two.
system=debian:bullseye-20260824@sha256:6f519a81440354a85eb592c5f32109ab80605f6b892455983a6f618bf87fabe9
releases=https://github.com/AC8L/patcc/releases

without_hamlib=
without_pat=
for arg in "$@"; do
	case $arg in
	--without-hamlib) without_hamlib=1 ;;
	--without-pat) without_pat=1 ;;
	-h | --help)
		sed -n '2,/^$/s/^# \{0,1\}//p' "$0"
		exit 0
		;;
	*) die "knows no $arg; usage: ./make.bash [--without-hamlib] [--without-pat]" ;;
	esac
done
options=${without_hamlib:+--without-hamlib}${without_pat:+ --without-pat}
options=${options# }

cd "$(dirname "$0")"
top=$PWD
command -v go >/dev/null 2>&1 || die "Go is not here; it is at https://go.dev/dl/"

# For this computer, whatever the caller's settings say, and without cgo, as
# the patcc of a release.
unset GOFLAGS
GOOS=$(go env GOHOSTOS)
GOARCH=$(go env GOHOSTARCH)
export GOOS GOARCH CGO_ENABLED=0
target=$GOOS/$GOARCH
program=patcc$(go env GOEXE)

if [ -n "$without_hamlib" ] && [ -n "$without_pat" ]; then
	go build -o "$program" .
	echo "Built ./$program. It carries nothing, and uses the Hamlib and the Pat that are installed."
	exit 0
fi

case $target in
darwin/arm64 | linux/amd64 | linux/arm64) ;;
*)
	die "Hamlib and Pat cannot be built on $target. Take the archive of a release, at $releases," \
		"or build a patcc that carries nothing: ./make.bash --without-hamlib --without-pat"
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
		find third_party/components.json third_party/licenses scripts/carried -type f | LC_ALL=C sort |
			while IFS= read -r file; do
				echo "$file"
				cat "$file"
			done
	} | sum
)

built=$top/.build/carried/$GOOS-$GOARCH${without_hamlib:+-without-hamlib}${without_pat:+-without-pat}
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
				"or build a patcc that carries nothing: ./make.bash --without-hamlib --without-pat"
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
"$work/$program" carried-check
mv "$work/$program" "$top/$program"

carries="Hamlib and Pat"
[ -z "$without_hamlib" ] || carries="Pat, and uses the Hamlib that is installed"
[ -z "$without_pat" ] || carries="Hamlib, and uses the Pat that is installed"
echo "Built ./$program. It carries $carries; \"./$program components\" names each part."
echo "Start it with: ./$program http"
