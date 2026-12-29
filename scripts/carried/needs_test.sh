#!/usr/bin/env bash
# Tests needs.sh with small programs built here. The cases for macOS need
# macOS with Xcode's command line tools. Those for Linux need 64-bit Linux
# with a C compiler and readelf, and those for the first Raspberry Pi also a
# compiler for 32-bit Arm. Those for Windows need a MinGW-w64 compiler, or
# clang with LLVM's linker, on any system. Elsewhere the cases are skipped,
# and say so.
#
# NEEDS_TEST_MUST names the cases that may not be skipped, as words out of
# macos, windows, linux and arm: a skip of one of them is a failure then. The
# workflow sets it, so that a compiler that a runner has lost is noticed.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/needs.sh
failed=0

# The small programs are built in a folder of the repository's own .build/,
# which git ignores, and not in the system's folder for temporary files. A
# virus scanner on a developer's computer may take the ones for Windows for
# malware and remove them, and a folder with a lasting name can be left out of
# its scans. Where .build/ cannot be written, as in a container that has the
# repository read-only, the system's folder serves.
top=$(cd "$here/../.." && pwd)
tmp=
if mkdir -p "$top/.build" 2>/dev/null; then
	tmp=$(mktemp -d "$top/.build/needs-test.XXXXXX" 2>/dev/null)
fi
[ -n "$tmp" ] || tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/out"
	failed=1
}

# skipped KIND WHAT WHY says that these cases are not run here.
skipped() {
	case " ${NEEDS_TEST_MUST:-} " in
	*" $1 "*)
		echo "FAIL - $2: may not be skipped here, but $3"
		failed=1
		;;
	*) echo "skipped - $2: $3" ;;
	esac
}
for word in ${NEEDS_TEST_MUST:-}; do
	case $word in
	macos | windows | linux | arm) ;;
	*)
		echo "FAIL - NEEDS_TEST_MUST names $word, and there are no such cases"
		exit 1
		;;
	esac
done

# expect STATUS WORDS FILE TARGET WHAT [COMPONENT] runs needs.sh, for that
# component if one is given, and wants that exit status and those words, if
# any, in what it prints.
expect() {
	bash "$script" "$3" "$4" ${6:+"$6"} >"$tmp/out" 2>&1
	status=$?
	if [ "$status" -ne "$1" ]; then
		bad "$5: exit status $status, not $1"
	elif [ -n "$2" ] && ! grep -qF -- "$2" "$tmp/out"; then
		bad "$5: it does not say \"$2\""
	else
		ok "$5"
	fi
}

# build NAME ARGUMENT... compiles NAME.c.
build() {
	name=$1
	shift
	if ! cc -o "$tmp/$name" "$tmp/$name.c" "$@" >"$tmp/out" 2>&1; then
		bad "$name.c does not compile"
		exit 1
	fi
}

expect 2 plan9/mips "$script" plan9/mips "a target it does not know is refused by name"

# The compiler for macOS builds for both processors, so the cases are the
# same on every Mac.
if [ "$(uname -s)" != Darwin ]; then
	skipped macos "programs for macOS" "this is not macOS"
elif ! xcrun --find clang >/dev/null 2>&1; then
	skipped macos "programs for macOS" "Xcode's command line tools are not here"
else
	echo 'int main(void) { return 0; }' >"$tmp/mac.c"
	# build_mac NAME MINIMUM ARGUMENT... compiles it for Apple silicon.
	build_mac() {
		name=$1
		minimum=$2
		shift 2
		if ! xcrun clang -arch arm64 -mmacosx-version-min="$minimum" -o "$tmp/$name" "$tmp/mac.c" "$@" >"$tmp/out" 2>&1; then
			bad "mac.c does not compile as $name"
			exit 1
		fi
	}
	build_mac mac12 12.0 -framework CoreFoundation
	expect 0 /System/Library/Frameworks/CoreFoundation.framework/ "$tmp/mac12" darwin/arm64 "a program for macOS 12 that needs only the system passes"
	expect 1 "not a program for darwin/amd64" "$tmp/mac12" darwin/amd64 "a program for Apple silicon is not one for Intel"
	build_mac mac12.1 12.1
	expect 1 "needs macOS 12.1" "$tmp/mac12.1" darwin/arm64 "a program for macOS 12.1 fails and names it"
	build_mac mac13 13.0
	expect 1 "needs macOS 13.0" "$tmp/mac13" darwin/arm64 "a program for macOS 13 fails and names it"

	# The load command that older linkers wrote.
	xcrun vtool -set-version-min macos 12.0 12.0 -replace -output "$tmp/old12" "$tmp/mac12" >"$tmp/out" 2>&1
	expect 0 "" "$tmp/old12" darwin/arm64 "the older form of the minimum system passes with 12.0"
	xcrun vtool -set-version-min macos 13.0 13.0 -replace -output "$tmp/old13" "$tmp/mac12" >"$tmp/out" 2>&1
	expect 1 "needs macOS 13.0" "$tmp/old13" darwin/arm64 "the older form of the minimum system fails with 13.0"
	xcrun vtool -set-build-version ios 12.0 12.0 -replace -output "$tmp/phone" "$tmp/mac12" >"$tmp/out" 2>&1
	expect 1 "does not say which macOS it needs" "$tmp/phone" darwin/arm64 "a program for another system of Apple fails"

	# Stand-ins for a library of Homebrew: only the name in them counts.
	outside=/opt/homebrew/opt/libusb/lib/libusb-1.0.0.dylib
	build_mac libusb.dylib 12.0 -dynamiclib -install_name "$outside"
	expect 1 "not a program for darwin/arm64" "$tmp/libusb.dylib" darwin/arm64 "a library is not a program"
	build_mac brewed 12.0 -Wl,-needed_library,"$tmp/libusb.dylib"
	expect 1 "needs $outside" "$tmp/brewed" darwin/arm64 "a program that needs a library of Homebrew fails and names it"
	expect 1 "needs $outside" "$tmp/brewed" darwin/arm64 "a component's name changes nothing for macOS" xara
	build_mac weak 12.0 -Wl,-weak_library,"$tmp/libusb.dylib"
	expect 1 "needs $outside" "$tmp/weak" darwin/arm64 "a library outside the system that may be missing fails too"
	build_mac librel.dylib 12.0 -dynamiclib -install_name @rpath/librel.dylib
	build_mac beside 12.0 -Wl,-needed_library,"$tmp/librel.dylib"
	expect 1 "needs @rpath/librel.dylib" "$tmp/beside" darwin/arm64 "a library beside the program fails and is named"

	build_mac both 12.0 -arch x86_64
	expect 1 "not a program for darwin/arm64" "$tmp/both" darwin/arm64 "a program for both processors in one file fails"
	echo text >"$tmp/text"
	expect 1 "not a program for darwin/arm64" "$tmp/text" darwin/arm64 "a file that is no program fails on macOS"
fi

# For Windows, either compiler will do. The programs are never run.
if command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1; then
	windows=x86_64-w64-mingw32-gcc
	windows32="x86_64-w64-mingw32-gcc -m32 -Wl,-mi386pe"
elif command -v clang >/dev/null 2>&1 && clang -print-prog-name=ld.lld | grep -q /; then
	windows="clang --target=x86_64-w64-mingw32 -fuse-ld=lld"
	windows32="clang --target=i686-w64-mingw32 -fuse-ld=lld"
else
	windows=
	skipped windows "programs for Windows" "there is no compiler for Windows"
fi
if [ -n "$windows" ]; then
	# build_windows COMPILER NAME SOURCE ARGUMENT... compiles for Windows, with
	# nothing of a C library, so that no part of MinGW-w64 is needed.
	build_windows() {
		compiler=$1
		name=$2
		echo "$3" >"$tmp/windows.c"
		shift 3
		# The compiler is several words.
		# shellcheck disable=SC2086
		if ! $compiler -nostdlib -ffreestanding -o "$tmp/$name" "$tmp/windows.c" "$@" >"$tmp/out" 2>&1; then
			bad "windows.c does not compile as $name"
			exit 1
		fi
	}
	# Stand-ins for the libraries: only the names in them count. Each comes
	# with what a program is linked with to load it.
	mkdir "$tmp/lib" "$tmp/apart" "$tmp/together"
	library() {
		build_windows "$windows" "lib/$1" "__declspec(dllexport) int $2(void) { return 0; }" \
			-shared -Wl,-e,"$2" -Wl,--out-implib,"$tmp/lib/$1.a"
	}
	library KERNEL32.dll system_call
	library libwinpthread-1.dll thread_call
	# Each holds the address of a function, so that it has something to correct
	# when it is loaded at another address than the one it was linked for.
	system='__declspec(dllimport) int system_call(void); int start(void);
		int (*volatile address)(void) = start; int start(void) { return address != start || system_call(); }'
	thread='__declspec(dllimport) int thread_call(void); int start(void);
		int (*volatile address)(void) = start; int start(void) { return address != start || thread_call(); }'
	# The protections that needs.sh wants. The second is for 64-bit ones only.
	movable="-Wl,--dynamicbase -Wl,--nxcompat"
	anywhere=-Wl,--high-entropy-va

	# number FILE BYTES PLACE prints the number of so many bytes there.
	number() {
		LC_ALL=C od -An -t "u$2" -j "$3" -N "$2" "$1" | tr -d ' \n'
	}
	# put FILE PLACE NUMBER writes the number there, in two bytes.
	put() {
		# The format is the two bytes.
		# shellcheck disable=SC2059
		printf "$(printf '\\%03o\\%03o' $(($3 % 256)) $(($3 / 256)))" |
			dd of="$1" bs=1 seek="$2" conv=notrunc 2>/dev/null
	}

	# The options are several words.
	# shellcheck disable=SC2086
	{
		build_windows "$windows" plain.exe "$system" $movable $anywhere -Wl,-e,start "$tmp/lib/KERNEL32.dll.a"
		build_windows "$windows" apart/threads.exe "$thread" $movable $anywhere -Wl,-e,start "$tmp/lib/libwinpthread-1.dll.a"
		build_windows "$windows" newer.exe "$system" $movable $anywhere -Wl,-e,start "$tmp/lib/KERNEL32.dll.a" \
			-Wl,--major-subsystem-version=10 -Wl,--minor-subsystem-version=1
	}
	expect 0 KERNEL32.dll "$tmp/plain.exe" windows/amd64 "a program that needs only Windows passes"
	expect 1 "needs libwinpthread-1.dll" "$tmp/apart/threads.exe" windows/amd64 "a program that needs a library of the compiler fails and names it"
	cp "$tmp/apart/threads.exe" "$tmp/together/threads.exe"
	cp "$tmp/lib/libwinpthread-1.dll" "$tmp/together/LibWinPthread-1.dll"
	expect 0 libwinpthread-1.dll "$tmp/together/threads.exe" windows/amd64 "the same program passes with that library beside it"
	expect 1 "needs Windows 10.1" "$tmp/newer.exe" windows/amd64 "a program for a newer Windows fails and names it"

	# Each of these is the program that passes, with one thing about loading it
	# at another address changed in the file.
	header=$(number "$tmp/plain.exe" 4 60)
	flags=$((header + 24 + 70))
	table=$((header + 24 + 112 + 5 * 8))
	cp "$tmp/plain.exe" "$tmp/fixed.exe"
	put "$tmp/fixed.exe" $flags $(($(number "$tmp/plain.exe" 2 $flags) & ~64))
	expect 1 "does not let Windows choose its address" "$tmp/fixed.exe" windows/amd64 "a program without address randomisation fails"
	cp "$tmp/plain.exe" "$tmp/data.exe"
	put "$tmp/data.exe" $flags $(($(number "$tmp/plain.exe" 2 $flags) & ~256))
	expect 1 "NX_COMPAT" "$tmp/data.exe" windows/amd64 "a program that lets data run as code fails"
	cp "$tmp/plain.exe" "$tmp/low.exe"
	put "$tmp/low.exe" $flags $(($(number "$tmp/plain.exe" 2 $flags) & ~32))
	expect 1 "HIGH_ENTROPY_VA" "$tmp/low.exe" windows/amd64 "a 64-bit program that stays in low addresses fails"
	cp "$tmp/plain.exe" "$tmp/stripped.exe"
	put "$tmp/stripped.exe" $((header + 22)) $(($(number "$tmp/plain.exe" 2 $((header + 22))) | 1))
	expect 1 "cannot be loaded at another address" "$tmp/stripped.exe" windows/amd64 "a program that only says it can be moved fails"
	cp "$tmp/plain.exe" "$tmp/tableless.exe"
	for place in 0 2 4 6; do put "$tmp/tableless.exe" $((table + place)) 0; done
	expect 1 "cannot be loaded at another address" "$tmp/tableless.exe" windows/amd64 "a program without its table of addresses fails"
	# The table is a section of its own, named .reloc. After the name come the
	# length and address in memory, then those in the file.
	section=$(LC_ALL=C grep -abo '\.reloc' "$tmp/plain.exe" | sed -n '1s/:.*//p')
	first=$(number "$tmp/plain.exe" 4 $((section + 20)))
	cp "$tmp/plain.exe" "$tmp/padded.exe"
	size=$(number "$tmp/plain.exe" 4 $((table + 4)))
	for ((place = 8; place < size; place += 2)); do put "$tmp/padded.exe" $((first + place)) 0; done
	expect 1 "cannot be loaded at another address" "$tmp/padded.exe" windows/amd64 "a program whose table names no address fails"

	# Windows on Arm. needs.sh knows the processor of a program by one number
	# in the file, so an x86-64 program with Arm64's number written over its own
	# stands in for one, and no compiler for Arm is needed.
	# as_arm NAME makes arm-NAME from NAME so.
	as_arm() {
		cp "$tmp/$1" "$tmp/arm-$1"
		put "$tmp/arm-$1" $(($(number "$tmp/$1" 4 60) + 4)) 43620
	}
	# Two programs that need a C library: that of Windows 10 and later, and the
	# older one that every Windows has.
	library api-ms-win-crt-heap-l1-1-0.dll heap_call
	library msvcrt.dll old_call
	universal='__declspec(dllimport) int heap_call(void); int start(void);
		int (*volatile address)(void) = start; int start(void) { return address != start || heap_call(); }'
	older='__declspec(dllimport) int old_call(void); int start(void);
		int (*volatile address)(void) = start; int start(void) { return address != start || old_call(); }'
	# The options are several words.
	# shellcheck disable=SC2086
	{
		build_windows "$windows" universal.exe "$universal" $movable $anywhere -Wl,-e,start "$tmp/lib/api-ms-win-crt-heap-l1-1-0.dll.a"
		build_windows "$windows" older.exe "$older" $movable $anywhere -Wl,-e,start "$tmp/lib/msvcrt.dll.a"
	}
	for name in plain universal older newer fixed data low tableless; do as_arm "$name.exe"; done
	expect 0 KERNEL32.dll "$tmp/arm-plain.exe" windows/arm64 "a program for Windows on Arm that needs only Windows passes"
	expect 0 api-ms-win-crt-heap-l1-1-0.dll "$tmp/arm-universal.exe" windows/arm64 "a program for Arm that needs the C library of Windows 10 passes"
	expect 1 "needs msvcrt.dll" "$tmp/arm-older.exe" windows/arm64 "a program for Arm that needs the older C library fails and names it"
	expect 0 msvcrt.dll "$tmp/older.exe" windows/amd64 "the same program for x86-64 passes"
	expect 1 "needs api-ms-win-crt-heap-l1-1-0.dll" "$tmp/universal.exe" windows/amd64 "for x86-64 the newer C library fails and is named"
	expect 1 "not a program for windows/arm64" "$tmp/plain.exe" windows/arm64 "a program for x86-64 is not one for Arm"
	expect 1 "not a program for windows/amd64" "$tmp/arm-plain.exe" windows/amd64 "a program for Arm is not one for x86-64"
	expect 1 "not a program for windows/386" "$tmp/arm-plain.exe" windows/386 "a program for Arm is not one for 32-bit Windows"
	expect 1 "needs Windows 10.1" "$tmp/arm-newer.exe" windows/arm64 "a program for Arm for a newer Windows fails and names it"
	expect 1 "does not let Windows choose its address" "$tmp/arm-fixed.exe" windows/arm64 "on Arm too, a program without address randomisation fails"
	expect 1 "NX_COMPAT" "$tmp/arm-data.exe" windows/arm64 "on Arm too, a program that lets data run as code fails"
	expect 1 "HIGH_ENTROPY_VA" "$tmp/arm-low.exe" windows/arm64 "on Arm too, a program that stays in low addresses fails"
	expect 1 "cannot be loaded at another address" "$tmp/arm-tableless.exe" windows/arm64 "on Arm too, a program without its table of addresses fails"

	# The 32-bit program is for Windows 7, so the functions that it asks for
	# count too.
	# build_small NAME LIBRARY FUNCTION ARGUMENT... compiles a program that asks
	# for that function of that library.
	build_small() {
		program=$1
		small=$2
		wanted=$3
		shift 3
		mkdir -p "$tmp/lib32"
		build_windows "$windows32" "lib32/$small" "__declspec(dllexport) int $wanted(void) { return 0; }" \
			-shared -Wl,-e,"_$wanted" -Wl,--out-implib,"$tmp/lib32/$small.a"
		build_windows "$windows32" "$program" "__declspec(dllimport) int $wanted(void); int start(void);
			int (*volatile address)(void) = start; int start(void) { return address != start || $wanted(); }" \
			$movable -Wl,-e,_start "$tmp/lib32/$small.a" "$@"
	}
	seven="-Wl,--major-subsystem-version=6 -Wl,--minor-subsystem-version=1"
	# The options are several words.
	# shellcheck disable=SC2086
	{
		build_small small.exe KERNEL32.dll GetTickCount64 $seven
		build_small eight.exe KERNEL32.dll GetSystemTimePreciseAsFileTime $seven
		build_small unknown.exe winmm.dll timeGetTime $seven
		build_small runtime.exe ucrtbase.dll malloc $seven
		build_small sets.exe api-ms-win-crt-heap-l1-1-0.dll malloc $seven
	}
	build_small later.exe KERNEL32.dll GetTickCount64 -Wl,--major-subsystem-version=6 -Wl,--minor-subsystem-version=2
	expect 1 "not a program for windows/amd64" "$tmp/small.exe" windows/amd64 "a 32-bit program for Windows is not a 64-bit one"
	expect 1 "not a program for windows/386" "$tmp/plain.exe" windows/386 "a 64-bit program for Windows is not a 32-bit one"
	expect 0 KERNEL32.dll "$tmp/small.exe" windows/386 "a program that needs only what Windows 7 has passes"
	expect 1 "GetSystemTimePreciseAsFileTime of kernel32.dll" "$tmp/eight.exe" windows/386 "a program that needs a function of Windows 8 fails and names it"
	expect 1 "needs winmm.dll" "$tmp/unknown.exe" windows/386 "a library whose functions are not listed fails and is named"
	expect 1 "needs Windows 6.2" "$tmp/later.exe" windows/386 "a program for Windows 8 fails and names it"
	# Beside the program, where another library would pass.
	mkdir "$tmp/runtimes"
	cp "$tmp/runtime.exe" "$tmp/sets.exe" "$tmp/lib32/ucrtbase.dll" "$tmp/lib32/api-ms-win-crt-heap-l1-1-0.dll" "$tmp/runtimes"
	expect 1 "needs ucrtbase.dll" "$tmp/runtimes/runtime.exe" windows/386 "a program that needs the newer C library fails and names it"
	expect 1 "needs api-ms-win-crt-heap-l1-1-0.dll" "$tmp/runtimes/sets.exe" windows/386 "a program that needs a part of the newer C library fails too"
	header=$(number "$tmp/small.exe" 4 60)
	cp "$tmp/small.exe" "$tmp/fixed32.exe"
	put "$tmp/fixed32.exe" $((header + 24 + 70)) $(($(number "$tmp/small.exe" 2 $((header + 24 + 70))) & ~64))
	expect 1 "does not let Windows choose its address" "$tmp/fixed32.exe" windows/386 "a 32-bit program without address randomisation fails"
	cp "$tmp/small.exe" "$tmp/data32.exe"
	put "$tmp/data32.exe" $((header + 24 + 70)) $(($(number "$tmp/small.exe" 2 $((header + 24 + 70))) & ~256))
	expect 1 "NX_COMPAT" "$tmp/data32.exe" windows/386 "a 32-bit program that lets data run as code fails"
	# A grep that fails is not one that found every function in the list. This
	# one fails where a list is given.
	mkdir "$tmp/failing"
	printf '#!/bin/sh\ncase " $* " in *" -f "*) exit 2 ;; esac\nexec %s "$@"\n' "$(command -v grep)" >"$tmp/failing/grep"
	chmod +x "$tmp/failing/grep"
	usual=$PATH
	PATH=$tmp/failing:$PATH
	expect 1 "cannot compare with the list" "$tmp/small.exe" windows/386 "a list that cannot be compared with fails"
	PATH=$usual
	# Texts that Go and its version for Windows 7 leave in every program.
	{ cat "$tmp/small.exe" && printf ' Go buildinf:'; } >"$tmp/go.exe"
	expect 1 "was not built with go-legacy-win7" "$tmp/go.exe" windows/386 "a program of the usual Go fails"
	{ cat "$tmp/go.exe" && printf 'neither ProcessPrng nor RtlGenRandom found'; } >"$tmp/legacy.exe"
	expect 0 KERNEL32.dll "$tmp/legacy.exe" windows/386 "a program of the Go for Windows 7 passes"
	head -c 600 "$tmp/plain.exe" >"$tmp/cut.exe"
	expect 1 "cut.exe" "$tmp/cut.exe" windows/amd64 "a program for Windows that ends too early fails"
	build_windows "$windows" object.o 'int start(void) { return 0; }' -c
	expect 1 "not a program for windows/amd64" "$tmp/object.o" windows/amd64 "a compiled file that is not linked fails"
	echo text >"$tmp/text"
	expect 1 "not a program for windows/amd64" "$tmp/text" windows/amd64 "a file that is no program fails on Windows"
fi

skip=
case "$(uname -s) $(uname -m)" in
"Linux x86_64") target=linux/amd64 other=linux/arm64 ;;
"Linux aarch64") target=linux/arm64 other=linux/amd64 ;;
*) skip="this is not 64-bit Linux" ;;
esac
if [ -n "$skip" ]; then
	:
elif ! command -v cc >/dev/null 2>&1; then
	skip="there is no C compiler"
elif ! command -v readelf >/dev/null 2>&1; then
	skip="there is no readelf"
fi
if [ -n "$skip" ]; then
	skipped linux "programs for Linux" "$skip"
	skipped arm "programs for the first Raspberry Pi" "$skip"
	exit "$failed"
fi

# A start of its own: the one that a newer glibc adds to a program needs
# that newer glibc.
cat >"$tmp/plain.c" <<'C'
#include <unistd.h>
void _start(void) { _exit(0); }
C
build plain -nostartfiles
expect 0 libc.so.6 "$tmp/plain" "$target" "a program that needs only libc passes"
expect 1 "not a program for $other" "$tmp/plain" "$other" "a program for another 64-bit processor fails"
expect 1 "not a program for linux/arm" "$tmp/plain" linux/arm "a 64-bit program is not one for 32-bit Arm"

# A stand-in for libz, so that the real one need not be installed.
echo 'int zlibVersion(void) { return 0; }' >"$tmp/libz.so.c"
build libz.so -shared -fPIC -Wl,-soname,libz.so.1
cat >"$tmp/zipped.c" <<'C'
#include <unistd.h>
int zlibVersion(void);
void _start(void) { _exit(zlibVersion()); }
C
build zipped -nostartfiles "$tmp/libz.so"
expect 1 "needs libz.so.1" "$tmp/zipped" "$target" "a program that needs libz fails and names it"
expect 1 "needs libz.so.1" "$tmp/zipped" "$target" "as XARA's, a program that needs libz still fails" xara

# A stand-in for libasound, for the same reason.
echo 'int snd_pcm_open(void) { return 0; }' >"$tmp/libasound.so.c"
build libasound.so -shared -fPIC -Wl,-soname,libasound.so.2
cat >"$tmp/sound.c" <<'C'
#include <unistd.h>
int snd_pcm_open(void);
void _start(void) { _exit(snd_pcm_open()); }
C
build sound -nostartfiles "$tmp/libasound.so"
expect 0 libasound.so.2 "$tmp/sound" "$target" "a program that needs libasound passes as XARA's" xara
expect 1 "needs libasound.so.2" "$tmp/sound" "$target" "the same program fails as another component's, and names libasound.so.2" hamlib

echo text >"$tmp/text"
expect 1 "not a program for $target" "$tmp/text" "$target" "a file that is no program fails"

# From glibc 2.34 on, the usual start of a program needs GLIBC_2.34.
glibc=$(getconf GNU_LIBC_VERSION 2>/dev/null)
glibc=${glibc#glibc }
minor=${glibc#2.}
case $minor in
'' | *[!0-9]*) minor=0 ;;
esac
what="a program that needs a newer glibc fails and names the version"
if [ "$minor" -ge 34 ]; then
	echo 'int main(void) { return 0; }' >"$tmp/newer.c"
	build newer
	expect 1 "needs GLIBC_2.34" "$tmp/newer" "$target" "$what"
else
	skipped linux "$what" "this system has glibc ${glibc:-unknown}, and 2.34 is the first that makes one"
fi

# For 32-bit Arm, either compiler will do. The program loads nothing.
if command -v arm-linux-gnueabihf-gcc >/dev/null 2>&1; then
	arm=arm-linux-gnueabihf-gcc
elif command -v clang >/dev/null 2>&1 && clang -print-prog-name=ld.lld | grep -q /; then
	arm="clang --target=arm-linux-gnueabihf -fuse-ld=lld"
else
	skipped arm "programs for the first Raspberry Pi" "there is no compiler for 32-bit Arm"
	exit "$failed"
fi
echo 'void _start(void) { for (;;); }' >"$tmp/arm.c"
# build_arm NAME OPTION... compiles it for the processor that the options name.
build_arm() {
	name=$1
	shift
	# The compiler may be several words.
	# shellcheck disable=SC2086
	if ! $arm -static -nostdlib -marm "$@" -o "$tmp/$name" "$tmp/arm.c" >"$tmp/out" 2>&1; then
		bad "arm.c does not compile as $name"
		exit 1
	fi
}
build_arm armv6 -march=armv6 -mfpu=vfp -mfloat-abi=hard
expect 0 "" "$tmp/armv6" linux/arm "a program for ARMv6 with hardware floating point passes"
build_arm armv7 -march=armv7-a -mfpu=vfpv3-d16 -mfloat-abi=hard
expect 1 "for the processor \"v7\"" "$tmp/armv7" linux/arm "a program for ARMv7 fails and names the processor"
# These say ARMv6 too, so that only the floating point gives them away.
build_arm vfpv3 -march=armv6 -mfpu=vfpv3-d16 -mfloat-abi=hard
expect 1 "for the floating point \"VFPv3-D16\"" "$tmp/vfpv3" linux/arm "a program for ARMv6 with VFPv3 fails and names it"
build_arm neon -march=armv6 -mfpu=neon -mfloat-abi=hard
expect 1 "uses NEON" "$tmp/neon" linux/arm "a program for ARMv6 with NEON fails"
build_arm soft -march=armv6 -mfloat-abi=soft
expect 1 "not built for hardware floating point" "$tmp/soft" linux/arm "a program without hardware floating point fails"
expect 1 "not a program for $target" "$tmp/armv6" "$target" "a 32-bit Arm program is not one for $target"

exit "$failed"
