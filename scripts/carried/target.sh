# What the scripts that compile must know of each target. They read this
# file with ". target.sh" after they have set "target", and it sets
#
#   host    the kind of system that the compiler builds for, as configure's
#           --host wants it; empty where the build system builds for itself
#   guards  options for the C code of the Hamlib programs, libusb in them too,
#           that make faults in it harder to use; empty where there are none
#   tools   what the names of the compiler's tools begin with: "$tools"strip
#   cc      the C compiler, with the options that every use of it needs
#   exe     how the file name of a program ends: ".exe" for Windows
#   rust    Rust's name for the target; empty for Windows, which nothing in Rust
#           is built for
#
# It ends the script for a target that cannot be built. prepare.sh installs
# the tools.
# shellcheck shell=bash disable=SC2034,SC2154

case $target in
linux/amd64 | linux/arm64) host="" ;;
linux/arm) host=arm-raspbian-linux-gnueabihf ;;
darwin/arm64) host="" ;;
darwin/amd64) host=x86_64-apple-darwin ;;
windows/amd64) host=x86_64-w64-mingw32 ;;
windows/386) host=i686-w64-mingw32 ;;
windows/arm64) host=aarch64-w64-mingw32 ;;
*) die "cannot build for $target" ;;
esac
case $target in
linux/amd64) rust=x86_64-unknown-linux-gnu ;;
linux/arm64) rust=aarch64-unknown-linux-gnu ;;
linux/arm) rust=arm-unknown-linux-gnueabihf ;;
darwin/arm64) rust=aarch64-apple-darwin ;;
darwin/amd64) rust=x86_64-apple-darwin ;;
*) rust="" ;;
esac
exe=""
guards=""
case $target in
linux/*)
	tools=${host:+$host-}
	cc=${tools}gcc
	# Debian and Raspberry Pi OS build their own Hamlib packages with these two:
	# a program that writes past the end of a variable is ended.
	guards="-fstack-protector-strong -D_FORTIFY_SOURCE=2"
	;;
darwin/*)
	# Apple's one compiler builds for both processors.
	tools=""
	sdk=$(xcrun --sdk macosx --show-sdk-path) || die "Xcode's command line tools are not here"
	# With the system's own headers and libraries named (-isysroot), the
	# compiler and its linker no longer look into /usr/local, where Homebrew is
	# on an Intel Mac. Those headers know newer systems too: that C code uses
	# something which they say macOS 12 lacks is an error. That sees only C code
	# built with this compiler and these headers. It does not see what configure
	# finds in Apple's library, nor what is looked up while the program runs.
	# Apple's compiler has the guards by itself.
	cc="clang -arch $([ "$target" = darwin/amd64 ] && echo x86_64 || echo arm64) -isysroot $sdk"
	cc="$cc -mmacosx-version-min=12.0 -Werror=unguarded-availability-new"
	;;
windows/*)
	exe=.exe
	# No guards here: the stack protector for the Hamlibs for Windows is left for
	# later, for all three Windows targets alike.
	tools=$host-
	# The oldest Windows that the program is for, Windows 10 for a 64-bit one
	# and Windows 7 for a 32-bit one. Debian 11's MinGW-w64 would take that of
	# 2003, and its headers would hide what came later, which the Hamlib for the
	# TX-500MP needs. The C library is msvcrt.dll for the x86 targets, which every
	# Windows has, and for Arm the Universal C Runtime, a part of Windows 10.
	cc="${tools}gcc -D_WIN32_WINNT=$([ "$target" = windows/386 ] && echo 0x0601 || echo 0x0A00)"
	;;
esac
