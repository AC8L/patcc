#!/usr/bin/env bash
# Says what a built program needs from the system it will run on, and
# whether every system of that kind has it.
#
# Usage: needs.sh FILE TARGET [COMPONENT]
#
# It prints the libraries that FILE loads, one on each line. It exits 1 and
# says why when one of them is not on the list for TARGET, when a Linux
# program needs a newer glibc than 2.31 (the one of Debian 11 and Raspberry
# Pi OS 11), when a program for linux/arm is not for ARMv6 with hardware
# floating point, or is for a later floating point than VFPv2 or for NEON, when
# a macOS program needs a newer macOS than 12, when a program for windows/amd64
# or windows/arm64 needs a newer Windows than 10 and one for windows/386 a newer
# one than 7, when a Windows program lacks one of the protections that are named
# at the end of check_windows, and when FILE is not a program for TARGET. A file
# for several processors is not one.
# It exits 2 for a TARGET that it does not know.
#
# COMPONENT is the id of the carried program that FILE belongs to. It counts for
# xara on Linux only, which may load two libraries that no other program may.
#
# For Windows a library that lies beside FILE is allowed as well, since
# Windows looks there first. FILE may be such a library, so that it can be
# checked like the programs. A library that a program asks for only while it
# runs is not seen here.
#
# For windows/386 it also compares each function that FILE names in its table of
# imports with those that Windows 7 with Service Pack 1 has. The lists are in
# windows7/, one for each library that a program may need, and each says where
# it is from. They are of the 32-bit Windows 7; the 32-bit libraries of the
# 64-bit one were not looked at.
# That a function is there does not say that it does the same as in a newer
# Windows, and a function that a program looks up while it runs is not seen. A
# program made by Go looks up most of them so. For such a one the table says
# little, and it starts on Windows 7 because of the Go that built it: here it
# must be go-legacy-win7. Only a start on Windows 7 proves any of it.
#
# For macOS every library whose path is one of the system's passes. That macOS 12
# has it already, or has a function that the program asks it for, is not
# compared: only the minimum version that the program itself gives is.
#
# For Linux it needs readelf, of binutils; that of any system reads the
# programs of every Linux target. For macOS it needs lipo and otool, of Xcode's
# command line tools, which are on macOS only. For Windows it needs od and dd,
# which every system here has, Git's bash on Windows too: the objdump of
# binutils finds no libraries in a program that Go made. It reads FILE and does
# not run it.

set -euo pipefail

# die STATUS WORDS...
die() {
	status=$1
	shift
	echo "needs.sh: $*" >&2
	exit "$status"
}

[ $# -eq 2 ] || [ $# -eq 3 ] || die 2 "usage: needs.sh FILE TARGET [COMPONENT]"
file=$1
target=$2
component=${3-}

# check_mac PROCESSOR does all of it for macOS and ends the script.
check_mac() {
	for tool in lipo otool; do
		xcrun --find "$tool" >/dev/null 2>&1 ||
			die 1 "$tool is not here: a program for macOS can be checked only on macOS, with Xcode's command line tools"
	done
	processors=$(xcrun lipo -archs "$file" 2>/dev/null) || processors=
	# The type of the file is the fifth word of the line after the titles.
	type=$(xcrun otool -hv "$file" 2>/dev/null | awk 'titles { print $5; exit } $1 == "magic" { titles = 1 }') || type=
	# lipo ends its line with a space.
	[ "${processors% }" = "$1" ] && [ "$type" = EXECUTE ] || die 1 "$file is not a program for $target"

	failed=0
	commands=$(xcrun otool -l "$file") || die 1 "otool cannot read $file"
	# Every way to load a library is a command named so, also the one for a
	# library that may be missing.
	libraries=$(awk '
		$1 == "cmd" { loads = $2 ~ /^LC_(LOAD|LOAD_WEAK|REEXPORT|LAZY_LOAD|LOAD_UPWARD)_DYLIB$/ }
		loads && $1 == "name" {
			sub(/^ *name /, "")
			sub(/ \(offset [0-9]+\)$/, "")
			print
		}' <<<"$commands")
	[ -n "$libraries" ] || die 1 "$file names no library, and every macOS program needs one"
	while IFS= read -r library; do
		echo "$library"
		case $library in
		*/../*) ;;
		/usr/lib/* | /System/Library/*) continue ;;
		esac
		echo "needs.sh: $file needs $library, which is not a part of macOS" >&2
		failed=1
	done <<<"$libraries"

	# The oldest macOS that it starts on is in one of two commands. Platform 1
	# is macOS; the older command is for macOS only.
	oldest=$(awk '
		$1 == "cmd" { command = $2; platform = "" }
		command == "LC_BUILD_VERSION" && $1 == "platform" { platform = $2 }
		command == "LC_BUILD_VERSION" && $1 == "minos" && platform == 1 { print $2 }
		command == "LC_VERSION_MIN_MACOSX" && $1 == "version" { print $2 }' <<<"$commands")
	[ -n "$oldest" ] || die 1 "$file does not say which macOS it needs"
	for version in $oldest; do
		if ! awk -v version="$version" 'BEGIN {
			split(version, v, ".")
			exit !(v[1] + 0 < 12 || (v[1] + 0 == 12 && v[2] + 0 == 0 && v[3] + 0 == 0))
		}'; then
			echo "needs.sh: $file needs macOS $version, and the oldest one that patcc is for is 12.0" >&2
			failed=1
		fi
	done
	exit "$failed"
}

# check_windows PROCESSOR FORMAT MAJOR MINOR C_LIBRARY [LISTS] does all of it
# for Windows and ends the script. The first two are the numbers that a program
# for TARGET has for its processor and for its form, 32-bit or 64-bit; the next
# two are the version of the oldest Windows that it must start on. C_LIBRARY is
# the file names of the C library that the program may load, separated by
# spaces. LISTS is the folder with what that Windows has, for a 32-bit program
# only. The places of all that is read here are in Microsoft's "PE Format".
check_windows() {
	# Each is a part of every Windows 10. For the first three, the page of each
	# function in Microsoft's reference (learn.microsoft.com/windows/win32/api)
	# names the library and the first Windows that has it. The C library differs
	# with the target. msvcrt.dll is the one that comes with every Windows
	# (msys2.org/docs/environments). The Universal C Runtime is a part of Windows
	# 10 and later
	# (https://learn.microsoft.com/en-us/cpp/windows/universal-crt-deployment),
	# and a program loads it by the names api-ms-win-crt-*, those that are in
	# llvm-mingw's libucrt.a.
	# In small letters: Windows does not tell them from capital ones.
	allowed="kernel32.dll ws2_32.dll iphlpapi.dll $5"
	lists=${6-}
	if [ -n "$lists" ]; then
		allowed=
		for list in "$lists"/*.txt; do
			[ -s "$list" ] || die 1 "no lists of what Windows has in $lists"
			list=${list##*/}
			allowed="$allowed ${list%.txt}"
		done
	fi

	# numbers BYTES COUNT PLACE prints that many numbers of so many bytes each.
	numbers() {
		found=$(LC_ALL=C od -An -v -t "u$1" -j "$3" -N "$(($1 * $2))" "$file" 2>/dev/null | tr -s ' \n' ' ') || found=
		# shellcheck disable=SC2086
		set -- "$2" $found
		[ $# -eq $(($1 + 1)) ] || die 1 "$file is not a program for $target"
		shift
		echo "$*"
	}
	[ "$(numbers 2 1 0)" = 23117 ] || die 1 "$file is not a program for $target" # "MZ"
	head=$(numbers 4 1 60)
	[ "$(numbers 4 1 "$head")" = 17744 ] || die 1 "$file is not a program for $target" # "PE"
	processor=$(numbers 2 1 $((head + 4)))
	count=$(numbers 2 1 $((head + 6)))
	size=$(numbers 2 1 $((head + 20)))
	about=$(numbers 2 1 $((head + 22)))
	head=$((head + 24))
	format=$(numbers 2 1 "$head")
	[ "$processor $format" = "$1 $2" ] || die 1 "$file is not a program for $target"
	major=$(numbers 2 1 $((head + 48)))
	minor=$(numbers 2 1 $((head + 50)))
	flags=$(numbers 2 1 $((head + 70)))
	# The table of tables; the addresses before it are longer in 64-bit programs.
	tables=$((head + 96))
	[ "$format" != 523 ] || tables=$((head + 112))
	# Ten numbers for each section. The fourth is its address in memory, the
	# fifth its length in the file, the sixth its place there.
	sections=$(numbers 4 $((count * 10)) $((head + size)))
	# shellcheck disable=SC2206
	sections=($sections)

	# bash forgets "set -e" inside $(...), where the next four are run.
	# section ADDRESS prints which section holds that address in memory.
	section() {
		for ((i = 0; i < count; i++)); do
			start=${sections[i * 10 + 3]}
			if [ "$1" -ge "$start" ] && [ "$1" -lt $((start + sections[i * 10 + 4])) ]; then
				echo "$i"
				return
			fi
		done
		die 1 "$file has a table that cannot be found"
	}
	# place ADDRESS prints where in the file that address in memory is.
	place() {
		set -e
		in=$(section "$1")
		echo $(($1 - sections[in * 10 + 3] + sections[in * 10 + 5]))
	}
	# names TABLE STEP NAME prints the libraries of that table of tables' entry.
	# A line of it is STEP bytes long, and the address of the name is at NAME.
	names() {
		set -e
		address=$(numbers 4 1 $((tables + $1 * 8)))
		[ "$address" -ne 0 ] || return 0
		line=$(place "$address")
		while :; do
			address=$(numbers 4 1 $((line + $3)))
			[ "$address" -ne 0 ] || return 0
			name=$(place "$address")
			dd if="$file" bs=1 skip="$name" count=260 2>/dev/null | LC_ALL=C tr '\0' '\n' | LC_ALL=C sed -n 1p
			line=$((line + $2))
		done
	}
	# functions TABLE STEP NAME LIST prints each function of a 32-bit program's
	# table, after its library in small letters. The first three are as for
	# names; the address of the list of functions is at LIST. A function that is
	# asked for by its number gets "number" for a name, which no list has. The
	# section is read once and as a whole, since a start of od for each function
	# takes long on Windows. All of the table must be in it.
	functions() {
		set -e
		address=$(numbers 4 1 $((tables + $1 * 8)))
		[ "$address" -ne 0 ] || return 0
		in=$(section "$address")
		start=${sections[in * 10 + 3]}
		numbers 1 "${sections[in * 10 + 4]}" "${sections[in * 10 + 5]}" | tr ' ' '\n' |
			LC_ALL=C awk -v start="$start" -v line="$address" -v step="$2" -v name="$3" -v list="$4" '
				function byte(address) {
					if (address < start || address >= start + NR) exit 1
					return bytes[address - start]
				}
				function number(address) {
					return byte(address) + 256 * (byte(address + 1) + 256 * (byte(address + 2) + 256 * byte(address + 3)))
				}
				function text(address,    all, one) {
					while ((one = byte(address++)) != 0) all = all sprintf("%c", one)
					return all
				}
				{ bytes[NR - 1] = $1 + 0 }
				END {
					for (; number(line + name) != 0; line += step) {
						library = tolower(text(number(line + name)))
						for (at = number(line + list); (wanted = number(at)) != 0; at += 4)
							print library, (wanted >= 2147483648 ? "number" : text(wanted + 2))
					}
				}' || die 1 "$file has a table of functions that cannot be read"
	}

	failed=0
	# Those that it is started with, and those that it loads at their first use.
	libraries=$(names 1 20 12)
	[ -n "$libraries" ] || die 1 "$file names no library, and every Windows program needs one"
	late=$(names 13 32 4)
	libraries=$libraries${late:+$'\n'$late}
	beside=$(ls -A "$(dirname "$file")" | tr '[:upper:]' '[:lower:]')
	while IFS= read -r library; do
		echo "$library"
		small=$(tr '[:upper:]' '[:lower:]' <<<"$library")
		case " $allowed " in
		*" $small "*) continue ;;
		esac
		if ! grep -qxF -- "$small" <<<"$beside"; then
			echo "needs.sh: $file needs $library, which a fresh $target system may lack and which is not beside it" >&2
			failed=1
		fi
	done <<<"$libraries"

	if [ -n "$lists" ]; then
		wanted=$(functions 1 20 12 0)
		[ -n "$wanted" ] || die 1 "$file names no function, and every Windows program needs one"
		late=$(functions 13 32 4 16)
		wanted=$wanted${late:+$'\n'$late}
		for small in $allowed; do
			# grep ends with 1 when nothing is left, and with more when it failed.
			status=0
			lacks=$(sed -n "s/^$small //p" <<<"$wanted" | grep -vxF -f "$lists/$small.txt") || status=$?
			[ "$status" -le 1 ] || die 1 "cannot compare with the list $lists/$small.txt"
			[ "$status" -eq 0 ] || continue
			for function in $lacks; do
				echo "needs.sh: $file needs $function of $small, which Windows $3.$4 lacks" >&2
			done
			failed=1
		done
		# The C library of newer systems, also when it lies beside the program.
		small=$(tr '[:upper:]' '[:lower:]' <<<"$libraries" | grep -E '^(ucrtbase|api-ms-win-crt-.*)\.dll$') || small=
		if [ -n "$small" ]; then
			echo "needs.sh: $file needs" $small "of the C library that Windows $3.$4 does not come with" >&2
			failed=1
		fi
		# Go writes the first text into every program. The version of Go that it
		# writes is the same for both Gos. The second is in the runtime of
		# go-legacy-win7 only, in the part that starts a program on Windows 7,
		# where the usual one stops.
		if LC_ALL=C grep -aqF ' Go buildinf:' "$file" &&
			! LC_ALL=C grep -aqF 'neither ProcessPrng nor RtlGenRandom found' "$file"; then
			echo "needs.sh: $file was not built with go-legacy-win7, and the usual Go makes no programs for Windows 7" >&2
			failed=1
		fi
	fi

	if [ "$major" -gt "$3" ] || { [ "$major" -eq "$3" ] && [ "$minor" -gt "$4" ]; }; then
		echo "needs.sh: $file needs Windows $major.$minor, and the oldest one that this program is for is $3.$4" >&2
		failed=1
	fi

	# The protections. All Windows programs here have them, Go's too.
	# Windows chooses another address for the program at each start of the
	# system, which makes a fault in it harder to use, only when the program
	# allows it (DYNAMIC_BASE).
	if [ $((flags & 64)) -eq 0 ]; then
		echo "needs.sh: $file does not let Windows choose its address in memory" >&2
		failed=1
	fi
	# A 64-bit program must also say that it can be anywhere in the large address
	# space (HIGH_ENTROPY_VA), or Windows chooses from a small part of it.
	if [ "$format" = 523 ] && [ $((flags & 32)) -eq 0 ]; then
		echo "needs.sh: $file does not let Windows use its whole address space (HIGH_ENTROPY_VA)" >&2
		failed=1
	fi
	# Windows runs no data as code in a program that says so (NX_COMPAT). For a
	# 64-bit one it does that anyway, for a 32-bit one it usually does not.
	if [ $((flags & 256)) -eq 0 ]; then
		echo "needs.sh: $file does not have Windows refuse to run data as code (NX_COMPAT)" >&2
		failed=1
	fi
	# A program can allow another address and still not be movable. Windows must
	# correct each address that is written in the program, and finds them in a
	# table, which a linker may leave out. Then the program says so
	# (RELOCS_STRIPPED), or the table is absent or empty. That the table is
	# complete is not seen here.
	corrections=0
	address=$(numbers 4 1 $((tables + 5 * 8)))
	size=$(numbers 4 1 $((tables + 5 * 8 + 4)))
	if [ $((about & 1)) -eq 0 ] && [ "$address" -ne 0 ] && [ "$size" -ge 8 ]; then
		table=$(place "$address")
		# It is made of blocks: an address and the block's length, of four bytes
		# each, then two bytes for each correction. Their highest four bits are
		# its kind: 3 in a 32-bit program, 10 in a 64-bit one, and 0 for none.
		corrections=$(numbers 2 $((size / 2)) "$table" | awk -v kind="$([ "$format" = 523 ] && echo 10 || echo 3)" '{
			for (i = 1; i + 3 <= NF; i += length_ / 2) {
				length_ = $(i + 2) + 65536 * $(i + 3)
				if (length_ < 8 || length_ % 2 || i + length_ / 2 > NF + 1) { count = 0; exit }
				for (j = i + 4; j < i + length_ / 2; j++) {
					is = int($j / 4096)
					if (is == kind) count++
					else if (is != 0) { count = 0; exit }
				}
			}
		} END { print count + 0 }')
	fi
	if [ "$corrections" -eq 0 ]; then
		echo "needs.sh: $file cannot be loaded at another address: it has no table of what to correct then" >&2
		failed=1
	fi
	exit "$failed"
}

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
darwin/arm64) check_mac arm64 ;;
darwin/amd64) check_mac x86_64 ;;
windows/amd64) check_windows 34404 523 10 0 msvcrt.dll ;;
windows/arm64)
	runtime=
	for part in conio convert environment filesystem heap locale math multibyte \
		private process runtime stdio string time utility; do
		runtime="$runtime api-ms-win-crt-$part-l1-1-0.dll"
	done
	check_windows 43620 523 10 0 "$runtime"
	;;
windows/386) check_windows 332 267 6 1 msvcrt.dll "$(dirname "$0")/windows7" ;;
*) die 2 "does not know the target $target" ;;
esac
# XARA plays and records through ALSA's library, which the operator installs
# where it is not there yet. libgcc_s, which Rust's library uses to clean up
# after a fault, is on every Debian: apt itself needs it.
if [ "$component" = xara ]; then
	allowed="$allowed libasound.so.2 libgcc_s.so.1"
fi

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

# The versions of glibc's symbols, as in GLIBC_2.2.5. One that is not a number
# fails too: GLIBC_ABI_DT_RELR came after 2.31, and what has GLIBC_PRIVATE is
# for glibc's own use and may change with each version.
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
	# Its floating point is VFPv2 without NEON. A part made for a later one can
	# be in a file that says ARMv6.
	floating=$(attribute Tag_FP_arch)
	if [ -n "$floating" ] && [ "$floating" != VFPv2 ]; then
		echo "needs.sh: $file is for the floating point \"$floating\", and the first Raspberry Pi has VFPv2" >&2
		failed=1
	fi
	neon=$(attribute Tag_Advanced_SIMD_arch)
	if [ -n "$neon" ]; then
		echo "needs.sh: $file uses NEON ($neon), which the first Raspberry Pi does not have" >&2
		failed=1
	fi
fi

exit "$failed"
