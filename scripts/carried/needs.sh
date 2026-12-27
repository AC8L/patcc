#!/usr/bin/env bash
# Says what a built program needs from the system it will run on, and
# whether every system of that kind has it.
#
# Usage: needs.sh FILE TARGET
#
# It prints the libraries that FILE loads, one on each line. It exits 1 and
# says why when one of them is not on the list for TARGET, when a Linux
# program needs a newer glibc than 2.31 (the one of Debian 11 and Raspberry
# Pi OS 11), and when FILE is not a program for TARGET. It exits 2 for a
# TARGET that it does not know.
#
# Needs objdump, of binutils. It reads FILE and does not run it.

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

# The format as objdump names it, and the libraries of a fresh system.
case $target in
linux/amd64)
	format=elf64-x86-64
	# All of them are glibc itself, so no system has one without the others.
	allowed="libc.so.6 libm.so.6 libdl.so.2 libpthread.so.0 libresolv.so.2 librt.so.1 ld-linux-x86-64.so.2"
	;;
*) die 2 "does not know the target $target" ;;
esac

command -v objdump >/dev/null 2>&1 || die 1 "objdump is not here"
headers=$(LC_ALL=C objdump -p "$file") || die 1 "$file is not a program for $target"
case $headers in
*"file format $format"*) ;;
*) die 1 "$file is not a program for $target" ;;
esac

failed=0
libraries=$(awk '$1 == "NEEDED" { print $2 }' <<<"$headers")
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
newer=$(awk '
	/^Version References:/ { inside = 1; next }
	/^[^ \t]/ { inside = 0 }
	inside && $NF ~ /^GLIBC_/ {
		split(substr($NF, 7), v, ".")
		if (v[1] !~ /^[0-9]+$/ || v[1] + 0 > 2 || (v[1] + 0 == 2 && v[2] + 0 > 31)) print $NF
	}' <<<"$headers" | sort -u)
for version in $newer; do
	echo "needs.sh: $file needs $version, and the oldest $target system has glibc 2.31" >&2
	failed=1
done

exit "$failed"
