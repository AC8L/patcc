#!/usr/bin/env bash
# Shows that patcc for linux/arm runs its programs on the processor of the
# first Raspberry Pi, and not on a newer one that would hide a program made for
# ARMv7. Of the programs that patcc starts, a library shows it for each. Of
# patcc itself only the run shows it: Go made it without a C library, so
# nothing can be loaded into it, and this script starts it with QEMU_CPU.
#
# Usage: QEMU_CPU=arm1176 check-armv6.sh IMAGE PATCC COMPONENTS
#
# IMAGE is a container image of Raspberry Pi OS 11. PATCC is the folder that
# holds the program patcc. COMPONENTS is a file with what
# "patcc components --json" printed.
#
# This machine has no 32-bit Arm processor: qemu runs each of the programs,
# and takes the processor to play from QEMU_CPU. So a program that is started
# without that variable gets qemu's own choice, which knows ARMv7 and more.
# To see what each one got, a small library (armv7-probe.c) is loaded into
# it, tries an ARMv7 instruction and writes down what came of it.
#
# It fails when the instruction does not run on a newer processor (then the
# library proves nothing), when it runs on this one, and when "patcc
# carried-check" fails or one of the carried programs left no line. The
# programs are all files that COMPONENTS names, so XARA's is one of them.
#
# Needs docker, with qemu set up for 32-bit Arm, jq and
# arm-linux-gnueabihf-gcc.

set -euo pipefail

die() {
	echo "check-armv6.sh: $*" >&2
	exit 1
}

[ $# -eq 3 ] || die "usage: QEMU_CPU=arm1176 check-armv6.sh IMAGE PATCC COMPONENTS"
image=$1
patcc=$(cd "$2" && pwd)
components=$3
here=$(cd "$(dirname "$0")" && pwd)
[ -n "${QEMU_CPU:-}" ] || die "QEMU_CPU names no processor"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Without the compiler's own start files, which are ARMv7.
arm-linux-gnueabihf-gcc -march=armv6 -mfpu=vfp -mfloat-abi=hard -marm -O2 -Wall \
	-shared -fPIC -nostartfiles -o "$work/probe.so" "$here/armv7-probe.c"

jq -r '.files[].path' "$components" >"$work/files"
[ -s "$work/files" ] || die "$components names no files"

# check CPU WANT runs carried-check on that processor, and wants the
# instruction to end that way in each of the carried programs.
check() {
	rm -f "$work/said"
	docker run --rm --init --network none --platform linux/arm -v "$patcc:/patcc:ro" -v "$work:/probe" \
		-e QEMU_CPU="$1" -e LD_PRELOAD=/probe/probe.so -e ARMV7_PROBE=/probe/said \
		"$image" /patcc/patcc carried-check
	[ -s "$work/said" ] || die "the library was loaded into no program"
	echo "The programs that patcc started on $1:"
	cat "$work/said"
	if grep -qv ": ARMv7 instruction $2\$" "$work/said"; then
		die "on $1 the ARMv7 instruction should be: $2"
	fi
	while IFS= read -r path; do
		grep -qF "/$path: " "$work/said" || die "patcc did not start $path, or not with its own environment"
	done <"$work/files"
}

check cortex-a7 runs
check "$QEMU_CPU" refused
