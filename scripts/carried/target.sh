# What the scripts that compile must know of each target. They read this
# file with ". target.sh" after they have set "target", and it sets
#
#   host    the kind of system that the compiler builds for, as configure's
#           --host wants it; empty where the build system builds for itself
#   tools   what the names of the compiler's tools begin with: "$tools"gcc
#
# It ends the script for a target that cannot be built. prepare.sh installs
# the tools.
# shellcheck shell=bash disable=SC2034,SC2154

case $target in
linux/amd64 | linux/arm64) host="" ;;
linux/arm) host=arm-raspbian-linux-gnueabihf ;;
*) die "cannot build for $target yet" ;;
esac
tools=${host:+$host-}
