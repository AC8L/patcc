#!/usr/bin/env bash
# Tests appimage.sh with a list of file:// addresses, whose tool is a script
# that writes down what it was given and makes the output. It needs no
# network, and runs on any system.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/appimage.sh
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

# ok WHAT COMMAND... passes when COMMAND succeeds.
ok() {
	what=$1
	shift
	if "$@"; then
		echo "ok $what"
	else
		echo "FAIL $what (output: $out)"
		failed=1
	fi
}

sum() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi <"$1" | cut -d ' ' -f 1
}

# The stand-in writes into $tmp/seen: its arguments one to a line, ARCH,
# whether VERSION is set, and the runtime that it was handed.
cat >"$tmp/tool" <<EOF
#!/usr/bin/env bash
seen=$tmp/seen
EOF
cat >>"$tmp/tool" <<'EOF'
mkdir -p "$seen"
printf '%s\n' "$@" >"$seen/arguments"
echo "${ARCH-unset}" >"$seen/arch"
echo "${VERSION-unset}" >"$seen/version"
for last in "$@"; do
	[ "${before:-}" != --runtime-file ] || cp "$last" "$seen/runtime"
	before=$last
done
echo 'an AppImage' >"$last"
EOF
# The same tool, which fails after it has begun its output.
{
	cat "$tmp/tool"
	echo 'echo "the stand-in gives up" >&2'
	echo 'exit 3'
} >"$tmp/failing"
echo 'the runtime for x86-64' >"$tmp/runtime-x86_64"
echo 'the runtime for aarch64' >"$tmp/runtime-aarch64"

# list NAME TOOL [TOOLSUM X86SUM ARMSUM] writes a list to $tmp/NAME.
list() {
	jq -n --arg dir "file://$tmp" --arg tool "$2" \
		--arg toolsum "${3:-$(sum "$tmp/$2")}" \
		--arg x86sum "${4:-$(sum "$tmp/runtime-x86_64")}" \
		--arg armsum "${5:-$(sum "$tmp/runtime-aarch64")}" '{sources: [
		{id: "appimagetool", archive: "\($dir)/\($tool)", sha256: $toolsum},
		{id: "appimage-runtime", archive: "\($dir)/runtime-x86_64", sha256: $x86sum,
		 with: [{id: "appimage-runtime-aarch64", archive: "\($dir)/runtime-aarch64", sha256: $armsum}]}
	]}' >"$tmp/$1"
}

list good.json tool
mkdir "$tmp/AppDir"

# run TARGET LIST makes $tmp/out.AppImage, with VERSION set as a caller may
# have it.
run() {
	rm -rf "$tmp/seen" "$tmp/out.AppImage"
	out=$(cd "$tmp" && VERSION=9.9 bash "$script" AppDir "$1" out.AppImage "$2" 2>&1)
	status=$?
}

for line in 'linux/amd64 x86_64' 'linux/arm64 aarch64'; do
	target=${line% *}
	name=${line#* }
	run "$target" good.json
	ok "$target succeeds" [ "$status" -eq 0 ]
	ok "$target: ARCH is $name" [ "$(cat "$tmp/seen/arch" 2>/dev/null)" = "$name" ]
	ok "$target: the runtime for $name" cmp -s "$tmp/runtime-$name" "$tmp/seen/runtime"
	# The runtime is fetched anew every time, to a place that is not known here.
	got=$(sed '/^--runtime-file$/{n;s/.*/RUNTIME/;}' "$tmp/seen/arguments" 2>/dev/null)
	want=$(printf '%s\n' --appimage-extract-and-run -n --runtime-file RUNTIME AppDir out.AppImage)
	ok "$target: the options of the tool" [ "$got" = "$want" ]
	ok "$target: VERSION does not reach the tool" [ "$(cat "$tmp/seen/version" 2>/dev/null)" = unset ]
	ok "$target: the AppImage is executable" [ -x "$tmp/out.AppImage" ]
done

# fails WHAT TARGET LIST runs the script over an AppImage of an earlier run.
fails() {
	rm -rf "$tmp/seen"
	echo 'an earlier one' >"$tmp/out.AppImage"
	out=$(cd "$tmp" && bash "$script" AppDir "$2" out.AppImage "$3" 2>&1)
	status=$?
	ok "$1 fails" [ "$status" -ne 0 ]
	ok "$1: no AppImage is left" [ ! -e "$tmp/out.AppImage" ]
}

fails 'linux/arm' linux/arm good.json
ok 'linux/arm: it says that there is none' grep -qF 'linux/arm gets no AppImage' <<<"$out"
ok 'linux/arm: the tool is not run' [ ! -e "$tmp/seen" ]

zero=0000000000000000000000000000000000000000000000000000000000000000
list tool-sum.json tool "$zero"
fails 'a tool with another sum' linux/amd64 tool-sum.json
ok 'a tool with another sum is not run' [ ! -e "$tmp/seen" ]
list runtime-sum.json tool '' "$zero"
fails 'a runtime with another sum' linux/amd64 runtime-sum.json
ok 'a runtime with another sum: the tool is not run' [ ! -e "$tmp/seen" ]
list arm-sum.json tool '' '' "$zero"
fails 'an aarch64 runtime with another sum' linux/arm64 arm-sum.json

list failing.json failing
fails 'a tool that fails' linux/amd64 failing.json
ok 'a tool that fails had begun its output' [ -e "$tmp/seen/arguments" ]
ok 'a tool that fails: its words are passed on' grep -qF 'the stand-in gives up' <<<"$out"
ok 'a tool that fails: the script says so' grep -qF 'appimagetool failed' <<<"$out"

out=$(cd "$tmp" && bash "$script" none linux/amd64 out.AppImage good.json 2>&1)
ok 'a missing AppDir fails' [ $? -ne 0 ]
ok 'and it is named' grep -qF 'no AppDir at none' <<<"$out"

exit "$failed"
