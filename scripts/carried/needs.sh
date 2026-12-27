#!/usr/bin/env bash
# Says what a built program needs from the system it will run on, and
# whether every system of that kind has it.
#
# Usage: needs.sh FILE TARGET
#
# It prints the libraries that FILE loads, one on each line. It exits 1 and
# says why when one of them is not on the list for TARGET, when a Linux
# program needs a newer glibc than 2.31 (the one of Debian 11 and Raspberry
# Pi OS 11), when a program for linux/arm is not for ARMv6 with hardware
# floating point, and when FILE is not a program for TARGET. It exits 2 for a
# TARGET that it does not know.
#
# Needs readelf, of binutils; that of any system reads the programs of every
# target. It reads FILE and does not run it.

set -euo pipefail

# die STATUS WORDS...
die() {
	status=$1
	shift
	echo "needs.sh: $*" >&2
	exit "$status"
}

[ $# -eq 2 ] || die 2 "usage: needs.sh FILE TARGET"
file=$1
target=$2

# What readelf says of a program for TARGET, and the libraries of a fresh
# system: all of them are glibc itself, so no system has one without the
# others.
allowed="libc.so.6 libm.so.6 libdl.so.2 libpthread.so.0 libresolv.so.2 librt.so.1"
case $target in
linux/amd64)
	machine="ELF64 Advanced Micro Devices X86-64"
	allowed="$allowed ld-linux-x86-64.so.2"
	;;
linux/arm64)
	machine="ELF64 AArch64"
	allowed="$allowed ld-linux-aarch64.so.1"
	;;
linux/arm)
	machine="ELF32 ARM"
	allowed="$allowed ld-linux-armhf.so.3"
	;;
*) die 2 "does not know the target $target" ;;
esac

command -v readelf >/dev/null 2>&1 || die 1 "readelf is not here"
# read_elf OPTION prints that part of what readelf knows of the file.
read_elf() {
	LC_ALL=C readelf -W "$1" "$file" 2>/dev/null || die 1 "readelf cannot read $file"
}
# For some other files readelf fails, for others it only prints nothing.
is=$(read_elf -h 2>/dev/null | awk -F ': *' '
	{ sub(/^ */, "", $1); sub(/ *$/, "", $2); is[$1] = $2 }
	END { if (is["Type"] ~ /^(EXEC|DYN) /) print is["Class"], is["Machine"] }') || is=
[ "$is" = "$machine" ] || die 1 "$file is not a program for $target"

failed=0
libraries=$(read_elf -d | sed -n 's/.*(NEEDED).*\[\(.*\)\].*/\1/p')
for library in $libraries; do
	echo "$library"
	case " $allowed " in
	*" $library "*) ;;
	*)
		echo "needs.sh: $file needs $library, which a fresh $target system may lack" >&2
		failed=1
		;;
	esac
done

# The versions of glibc's symbols, as in GLIBC_2.2.5. One that is not a
# number, as GLIBC_ABI_DT_RELR, came after 2.31 too.
newer=$(read_elf -V | awk '
	/^Version / { inside = /^Version needs / }
	inside {
		for (i = 1; i < NF; i++) if ($i == "Name:" && $(i + 1) ~ /^GLIBC_/) {
			split(substr($(i + 1), 7), v, ".")
			if (v[1] !~ /^[0-9]+$/ || v[1] + 0 > 2 || (v[1] + 0 == 2 && v[2] + 0 > 31)) print $(i + 1)
		}
	}' | sort -u)
for version in $newer; do
	echo "needs.sh: $file needs $version, and the oldest $target system has glibc 2.31" >&2
	failed=1
done

# The linker writes down the newest processor that any part of the program
# was compiled for, and how the parts pass floating-point numbers.
if [ "$target" = linux/arm ]; then
	attributes=$(read_elf -A)
	# attribute NAME prints what the file says of it.
	attribute() {
		sed -n "s/^ *$1: *//p" <<<"$attributes"
	}
	processor=$(attribute Tag_CPU_arch)
	if [ "$processor" != v6 ]; then
		echo "needs.sh: $file is for the processor \"${processor:-unknown}\", and the first Raspberry Pi has an ARMv6 one" >&2
		failed=1
	fi
	if [ "$(attribute Tag_ABI_VFP_args)" != "VFP registers" ]; then
		echo "needs.sh: $file is not built for hardware floating point" >&2
		failed=1
	fi
fi

exit "$failed"
