# What the scripts that compile must know of each target. They read this
# file with ". target.sh" after they have set "target", and it sets
#
#   host    the kind of system that the compiler builds for, as configure's
#           --host wants it; empty where the build system builds for itself
#   tools   what the names of the compiler's tools begin with: "$tools"strip
#   cc      the C compiler, with the options that every use of it needs
#
# It ends the script for a target that cannot be built. prepare.sh installs
# the tools.
# shellcheck shell=bash disable=SC2034,SC2154

case $target in
linux/amd64 | linux/arm64) host="" ;;
linux/arm) host=arm-raspbian-linux-gnueabihf ;;
darwin/arm64) host="" ;;
darwin/amd64) host=x86_64-apple-darwin ;;
*) die "cannot build for $target yet" ;;
esac
case $target in
linux/*)
	tools=${host:+$host-}
	cc=${tools}gcc
	;;
darwin/*)
	# Apple's one compiler builds for both processors.
	tools=""
	sdk=$(xcrun --sdk macosx --show-sdk-path) || die "Xcode's command line tools are not here"
	# With the system's own headers and libraries named (-isysroot), the
	# compiler and its linker no longer look into /usr/local, where Homebrew is
	# on an Intel Mac. Those headers know newer systems too: what macOS 12 lacks
	# is an error, so that no program names a function that is not there.
	cc="clang -arch $([ "$target" = darwin/amd64 ] && echo x86_64 || echo arm64) -isysroot $sdk"
	cc="$cc -mmacosx-version-min=12.0 -Werror=unguarded-availability-new"
	;;
esac
