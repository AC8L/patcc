#!/usr/bin/env bash
# Builds the modem xara from its source for one platform, with Link705's drive
# change in it.
#
# Usage: build-xara.sh SRC TARGET OUT
#
# SRC is XARA's source as fetch.sh leaves it, in a folder named xara, which is
# the name that the patch has for it. XARA is built inside it, and the build
# changes it: the crates and the patch go in. TARGET is the platform, and this
# must run on the build system for it. OUT gets
#
#   xara          the program, without its debugging information. The other two
#                 programs of XARA are not carried
#   crates.txt    what is inside it: each crate as crates.sh writes it, then
#                 Rust's standard library
#   licenses/     the licence text of each of these. Also rust/, the Rust
#                 project's list of what its library holds
#
# Rust comes from fetch.sh, as rust.json has it, and is unpacked in a working
# folder: nothing is installed on this machine, and no Rust that is on it is
# used, nor any setting for one. cargo builds without the network, from the
# crates in XARA's vendor archive. cargo also reads the settings in every folder
# above the source, so there may be none there.
#
# For linux/arm it is built on 64-bit Arm Linux, with the compiler for the first
# Raspberry Pi that prepare.sh makes, and not run.
#
# On macOS the program is for macOS 12 and later, and it is built with Apple's
# linker and SDK, for either processor on Apple silicon.
#
# With PATCC_XARA_TESTS=1 it also runs XARA's own tests. They open TCP ports on
# 127.0.0.1 and start XARA's programs, so they are for a build system that
# nobody works on. Tests that fail are run once more, and the build stops when
# they fail again. On a Mac with Apple silicon one test is left out, and the
# build says which. Where this machine cannot run a program for TARGET it says
# so and goes on.
#
# It fails, and puts nothing into OUT, when a folder above SRC has settings for
# cargo, when XARA does not build, when the Rust is not the one that XARA names,
# when the drive change is not in the source or in the program, when the program
# needs something that it may not (needs.sh), when it holds the path of the
# working folder, when a test fails, and when crates.sh cannot name what is
# inside.

set -euo pipefail

die() {
	echo "build-xara.sh: $*" >&2
	exit 1
}

[ $# -eq 3 ] || die "usage: build-xara.sh SRC TARGET OUT"
here=$(cd "$(dirname "$0")" && pwd)
target=$2
. "$here/target.sh"
[ -n "$rust" ] || die "XARA is not built for $target"
[ -f "$1/Cargo.toml" ] || die "no source of XARA at $1"
# cargo names a folder by where it really is.
src=$(cd "$1" && pwd -P)
[ "${src##*/}" = xara ] || die "the folder of XARA's source must be named xara, and this is $src"
above=$(dirname "$src")
# cargo reads these in every folder above the one it builds in, whatever
# CARGO_HOME is: a builder's own settings would change the program.
folder=$above
while :; do
	for file in "${folder%/}/.cargo/config.toml" "${folder%/}/.cargo/config"; do
		[ ! -e "$file" ] || die "$file holds settings for cargo, which would count for XARA; build where no cargo settings lie above the source"
	done
	[ "$folder" != / ] || break
	folder=$(dirname "$folder")
done
mkdir -p "$3"
out=$(cd "$3" && pwd)

case "$(uname -s) $(uname -m)" in
"Linux x86_64") machine=linux/amd64 machine_rust=x86_64-unknown-linux-gnu ;;
"Linux aarch64") machine=linux/arm64 machine_rust=aarch64-unknown-linux-gnu ;;
"Darwin arm64") machine=darwin/arm64 machine_rust=aarch64-apple-darwin ;;
*) die "knows no Rust for this machine, $(uname -s) $(uname -m)" ;;
esac
case "$machine $target" in
"linux/amd64 linux/amd64" | "linux/arm64 linux/arm64" | "linux/arm64 linux/arm") features=alsa,registered ;;
"darwin/arm64 darwin/arm64" | "darwin/arm64 darwin/amd64") features=registered ;;
*) die "cannot build for $target on $machine" ;;
esac
runs=
[ "$target" != "$machine" ] || runs=1

rust_version=$(jq -r .version "$here/rust.json" | tr -d '\r')
wanted=$(tr -d '[:space:]' <"$src/.rust-version")
[ "$wanted" = "$rust_version" ] || die "XARA is to be built with Rust $wanted, and rust.json has $rust_version"
[ ! -e "$src/vendor" ] && [ ! -e "$src/.cargo" ] || die "$src has a vendor or a .cargo folder already"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/out"

# The patch comes last, so that nothing can overwrite what it changed. XARA
# without it gives the same version, so its option is looked for here, and in
# the program below.
bash "$here/fetch.sh" xara-vendor "$work/vendor"
cp -R "$work/vendor/." "$src/"
bash "$here/fetch.sh" --packed xara-patch "$work/patch"
(cd "$above" && patch -p1 -s <"$work/patch") || die "the drive change does not fit XARA's source"
for file in README.md crates/xara/src/main.rs; do
	grep -qF -- --drive-max-db "$src/$file" || die "the drive change is not in $file"
done

# Rust's archives come with a script that installs them into any folder.
bash "$here/fetch.sh" "$machine" "$work/toolchain" "$here/rust.json"
bash "$work/toolchain/install.sh" --prefix="$work/rust" --components="rustc,cargo,rust-std-$machine_rust" --disable-ldconfig
if [ "$rust" != "$machine_rust" ]; then
	bash "$here/fetch.sh" "std/$rust" "$work/std" "$here/rust.json"
	bash "$work/std/install.sh" --prefix="$work/rust" --disable-ldconfig
fi

# None of the builder's own settings for Rust, and no other Rust than this one.
# The path of the source would get into the program, and it is another one
# with each build.
for name in $(compgen -e); do
	case $name in
	CARGO* | RUST*) unset "$name" ;;
	esac
done
export PATH="$work/rust/bin:$PATH" CARGO_HOME="$work/cargo" RUSTFLAGS="--remap-path-prefix=$above=/build"
# For macOS: the oldest one that the program starts on, and the SDK that
# target.sh found. XARA asks for no debugging information, so cargo would strip
# it, with the toolchain's own tool, which cannot run here: it does not find its
# library. cargo only warns then. This script strips the program itself, with
# the system's strip.
case $target in
darwin/*) export MACOSX_DEPLOYMENT_TARGET=12.0 SDKROOT="$sdk" CARGO_PROFILE_RELEASE_STRIP=false ;;
linux/arm)
	# For the first Raspberry Pi: the compiler that prepare.sh made links, and
	# pkg-config finds ALSA's library in the folder with Raspberry Pi OS and not
	# in this system, whose own is for another processor.
	root=$("$cc" -print-sysroot)
	[ -d "$root" ] || die "$cc names no folder with Raspberry Pi OS"
	export CARGO_TARGET_ARM_UNKNOWN_LINUX_GNUEABIHF_LINKER="$cc" PKG_CONFIG_ALLOW_CROSS=1 \
		PKG_CONFIG_SYSROOT_DIR="$root" PKG_CONFIG_LIBDIR="$root/usr/lib/arm-linux-gnueabihf/pkgconfig"
	;;
esac
said=$(rustc --version) || die "the Rust that was fetched does not run"
echo "$said"
case $said in
"rustc $rust_version "*) ;;
*) die "rust.json names $rust_version, but the Rust that was fetched is $said" ;;
esac

case $target in
linux/*)
	pkg-config --exists alsa || die "ALSA's library is not here to build with; Debian has it in libasound2-dev"
	;;
esac

cd "$src"
cargo build --release --locked --offline --target "$rust" -p xara --no-default-features --features "$features"
program=$work/out/xara
cp "target/$rust/release/xara" "$program"
"${tools}strip" "$program"
bash "$here/needs.sh" "$program" "$target" xara
if LC_ALL=C grep -aqF -- "$above" "$program"; then
	die "the program holds the path of the folder it was built in, $above"
fi

if [ -n "$runs" ]; then
	version=$(jq -r '.sources[] | select(.id == "xara") | .version' "$here/../../third_party/components.json" | tr -d '\r')
	said=$("$program" --version) || die "xara --version fails"
	[ "$said" = "xara $version" ] || die "xara --version says \"$said\", and the list has $version"
	said=$("$program" --help) || die "xara --help fails"
	grep -qF -- --drive-max-db <<<"$said" || die "the drive change is not in the program"
fi

# tests ARGUMENT... runs those tests and prints how each program of them ended,
# or everything when one fails. Some of XARA's tests measure time, and on a
# busy build machine one of them fails now and then. So tests that fail are
# run once more: everything of the first run is printed, with the tests that
# failed named again below it, and only a second failure stops the build.
tests() {
	local failed=
	set -- "$@" -- ${left_out:+--skip "$left_out"}
	if ! cargo test --release --locked --offline --target "$rust" "$@" >"$work/tests" 2>&1; then
		cat "$work/tests" >&2
		failed=$(grep '^test .* FAILED$' "$work/tests" | tr '\n' ';' || true)
		echo "XARA's own tests failed and are run once more. Failed: ${failed:-not named}" >&2
		if ! cargo test --release --locked --offline --target "$rust" "$@" >"$work/tests" 2>&1; then
			cat "$work/tests" >&2
			die "XARA's own tests fail, twice in a row"
		fi
		echo "XARA's own tests passed when run once more. Failed the first time: ${failed:-not named}"
	fi
	grep '^test result:' "$work/tests" || die "none of XARA's own tests ran"
}
# A test that is left out on this machine. XARA's page sends a keepalive after
# every 20 turns of its loop, which are meant to take 100 ms each, and the test
# wants two of them in the 6 seconds before a silent page is dropped. On
# GitHub's machines with Apple silicon it got one, in two runs of three: the
# loop is slower there. The test is in xara-ui, and runs on the Linux machines.
left_out=
case $machine in
darwin/arm64) left_out=a_closed_or_silent_control_page_is_reported_gone ;;
esac
if [ "${PATCC_XARA_TESTS:-}" = 1 ]; then
	if [ -n "$runs" ]; then
		[ -z "$left_out" ] || echo "Of XARA's own tests, $left_out is left out on this machine, $machine"
		tests -p xara --no-default-features --features "$features"
		tests -p xara-phy -p xara-arq -p xara-host -p xara-ui -p xara-testkit
	else
		echo "XARA's own tests are not run: this machine, $machine, does not run programs for $target"
	fi
fi

bash "$here/crates.sh" "$src" "$rust" "$features" "$work/inside"

# Rust's own library is a part of every program that Rust builds. The archive
# holds more than the library, so its MIT text is read on its own. COPYRIGHT
# says how the licences go together, and the page names the parts that come
# from other projects.
library="rust-standard-library"
notes="the file COPYRIGHT of the Rust toolchain $rust_version"
mkdir "$work/library" "$work/inside/licenses/rust"
cp "$work/toolchain/LICENSE-MIT" "$work/library/"
known=$(bash "$here/licence.sh" "$library" "$rust_version" "$work/library" "$work/inside/licenses/$library.txt")
[ "$(cut -f 1 <<<"$known")" = MIT ] || die "the LICENSE-MIT of Rust $rust_version is not the MIT licence"
[ -s "$work/toolchain/COPYRIGHT" ] || die "$notes is not there"
{
	printf '\n\n---- %s ----\n\n' "$notes"
	cat "$work/toolchain/COPYRIGHT"
} >>"$work/inside/licenses/$library.txt" || die "cannot add $notes to the licence text"
cp "$work/toolchain/rustc/share/doc/rust/COPYRIGHT-library.html" "$work/inside/licenses/rust/"
printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$library" "Rust standard library" "$rust_version" MIT \
	"the Rust toolchain $rust_version, which built XARA" \
	"https://static.rust-lang.org/dist/rustc-$rust_version-src.tar.xz" \
	"the Rust project offers it under MIT OR Apache-2.0; patcc takes it under MIT. It holds parts of other projects, which licenses/rust/COPYRIGHT-library.html names" \
	>>"$work/inside/crates.txt"

cp "$program" "$work/inside/crates.txt" "$out/"
cp -R "$work/inside/licenses" "$out/licenses"
