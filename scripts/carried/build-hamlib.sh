#!/usr/bin/env bash
# Builds rigctld and rigctl from one Hamlib source for one platform.
#
# Usage: LIBUSB=DIR build-hamlib.sh SRC TARGET OUT
#
# SRC is a Hamlib release or a checkout, as fetch.sh leaves it. Hamlib is
# built inside it: no file of the source is changed, but the build adds its
# own. TARGET is the platform, and this must run on the build system for it.
# LIBUSB is the folder where build.sh has installed a static libusb. OUT gets
# the two programs, without their debugging information.
#
# Hamlib is built as it was released, with these differences: its library
# and libusb are linked into each program, and there is no line editing and
# no C++ binding.
#
# It fails when Hamlib does not build, when libusb did not get in, and when
# a program needs something that a fresh system of that kind lacks.

set -euo pipefail

die() {
	echo "build-hamlib.sh: $*" >&2
	exit 1
}

[ $# -eq 3 ] || die "usage: LIBUSB=DIR build-hamlib.sh SRC TARGET OUT"
here=$(cd "$(dirname "$0")" && pwd)
target=$2
case $target in
linux/amd64) ;;
*) die "cannot build for $target yet" ;;
esac
[ -d "$1" ] || die "no source at $1"
[ -f "${LIBUSB:-}/lib/pkgconfig/libusb-1.0.pc" ] || die "LIBUSB does not name a folder with libusb in it"
mkdir -p "$3"
out=$(cd "$3" && pwd)
cd "$1"

# A checkout has no configure yet.
if [ ! -f configure ]; then
	./bootstrap
fi
# Hamlib puts git's short hash into its version. Its length would follow the
# builder's own settings and the size of the repository; this fixes it.
if [ -d .git ]; then
	git config core.abbrev 9
fi

# pkg-config looks nowhere else, so that only this libusb can be found.
export PKG_CONFIG_LIBDIR=$LIBUSB/lib/pkgconfig
./configure --disable-shared --enable-static --without-readline --without-cxx-binding
# Without libusb configure only warns.
grep -q '^#define HAVE_LIBUSB 1' include/hamlib/config.h || die "Hamlib did not take libusb"
make -j "$(getconf _NPROCESSORS_ONLN)"

for program in rigctld rigctl; do
	cp "tests/$program" "$out/$program"
	strip "$out/$program"
	bash "$here/needs.sh" "$out/$program" "$target"
done
