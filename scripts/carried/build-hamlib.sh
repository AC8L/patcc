#!/usr/bin/env bash
# Builds rigctld and rigctl from one Hamlib source for one platform.
#
# Usage: LIBUSB=DIR build-hamlib.sh SRC TARGET OUT
#
# SRC is a Hamlib release or a checkout, as fetch.sh leaves it, with the patches
# that the list has for TARGET, which build.sh applies. Hamlib is built inside
# it: no file of it is changed here, but the build adds its own. TARGET is the
# platform, and this must run on the build system for it.
# LIBUSB is the folder where build.sh has installed a static libusb. OUT gets
# the two programs, without their debugging information.
#
# Hamlib is built as it is in SRC, with these differences: its library
# and libusb are linked into each program, and there is no line editing and
# no C++ binding. On Linux the WiNRADiO receivers are left out. For Windows
# the compiler's runtime is linked in too, so that each program is one file.
# The programs have the protections against faults that Debian's packages
# (Linux) and newer linkers (Windows) give them.
#
# It fails when Hamlib does not build, when libusb did not get in, when on
# Linux WiNRADiO did get in or the stack protector did not, and when a program
# needs something that a fresh system of that kind lacks.

set -euo pipefail

die() {
	echo "build-hamlib.sh: $*" >&2
	exit 1
}

[ $# -eq 3 ] || die "usage: LIBUSB=DIR build-hamlib.sh SRC TARGET OUT"
here=$(cd "$(dirname "$0")" && pwd)
target=$2
. "$here/target.sh"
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
options="--disable-shared --enable-static --without-readline --without-cxx-binding"
link=
case $target in
linux/*)
	# On Linux the WiNRADiO backend compiles in a header under version 2 only of
	# the GPL, which cannot be combined with the GPL version 3 file in Hamlib's
	# library.
	options="$options --disable-winradio"
	;;
darwin/*)
	# libusb itself needs parts of macOS. libtool leaves them out when it links
	# a program with a static library, so each program names them.
	LIBS=$(pkg-config --static --libs-only-other libusb-1.0)
	export LIBS
	;;
windows/*)
	# libtool's word for linking everything in, the thread library of MinGW-w64
	# too. It is for make only: configure would hand it to the compiler, which
	# does not know it. The others let Windows choose the program's address and
	# keep it from running data as code; the last, for 64-bit programs only, lets
	# Windows use all of their address space for the first. rigctld listens on a
	# port. Newer versions of the linker have all three on by default, that of
	# Debian 11 has none.
	link="LDFLAGS=-all-static -Wl,--dynamicbase -Wl,--nxcompat"
	if [ "$target" != windows/386 ]; then
		link="$link -Wl,--high-entropy-va"
	fi
	;;
esac
options="$options${host:+ --host=$host}"
# The options are several words.
# shellcheck disable=SC2086
./configure CC="$cc${guards:+ $guards}" $options
# Without libusb configure only warns.
grep -q '^#define HAVE_LIBUSB 1' include/hamlib/config.h || die "Hamlib did not take libusb"
make -j "$(getconf _NPROCESSORS_ONLN)" ${link:+"$link"}

for program in rigctld rigctl; do
	program=$program$exe
	cp "tests/$program" "$out/$program"
	"${tools}strip" "$out/$program"
	# Hamlib's name for each model is a text in the program.
	case $target in
	linux/*)
		if grep -aq -e RIG_MODEL_WR -e initrigs._winradio "$out/$program"; then
			die "WiNRADiO got into $program"
		fi
		# What the program does when a guard of target.sh finds a fault, and the
		# functions of glibc that check what they write.
		LC_ALL=C readelf -W --dyn-syms "$out/$program" >symbols.txt
		grep -q ' __stack_chk_fail@' symbols.txt || die "$program was built without the stack protector"
		grep -q ' __[a-z]*printf_chk@' symbols.txt || die "$program was built without the checked functions of glibc"
		;;
	esac
	bash "$here/needs.sh" "$out/$program" "$target"
done
