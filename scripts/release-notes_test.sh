#!/usr/bin/env bash
# Tests release-notes.sh in a throwaway repository with three commits and
# a tag on the first.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/release-notes.sh
n=0
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

# The repository must not depend on, or reach, anything outside it.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

git init -q "$tmp/work" && cd "$tmp/work" || exit 1
for subject in 'First change' 'Second change' 'Third change'; do
	git -c user.name=test -c user.email=test@example.invalid commit -q --allow-empty -m "$subject" || exit 1
	if [ "$subject" = 'First change' ]; then git tag v0.1.0; fi
done

# ok WHAT COMMAND... passes when COMMAND succeeds.
ok() {
	what=$1
	shift
	n=$((n + 1))
	if "$@"; then
		echo "ok $n - $what"
	else
		echo "not ok $n - $what (notes: $out)"
		failed=1
	fi
}

holds() { [[ $out == *"$1"* ]]; }
lacks() { holds 'Third change' && [[ $out != *"$1"* ]]; }
# says is holds for a phrase that the text may wrap onto two lines.
says() { [[ ${out//$'\n'/ } == *"$1"* ]]; }

out=$(bash "$script" 0.2.0 v0.1.0 2>&1)
ok 'since a tag: the script succeeds' [ $? -eq 0 ]
ok 'the first line names the version' [ "${out%%$'\n'*}" = 'patcc 0.2.0' ]
ok 'the second commit is there' holds 'Second change'
ok 'the third commit is there' holds 'Third change'
ok 'the tagged commit is not' lacks 'First change'
ok 'how to check a download' holds 'sha256sum -c --ignore-missing SHA256SUMS'
ok 'the archive of each system' holds '| `windows-386.zip` | A 32-bit Windows, or a Windows older than 10; see Windows 7 below | Windows 7 with Service Pack 1 |'
ok 'what each file is best for' holds '| File name ends in | Best for | Oldest system |'
ok 'the AppImage for x86-64' holds '| `x86_64.AppImage` | Linux with a desktop on a PC or laptop with an Intel or AMD processor. One file: make it executable and double-click it, and patcc starts with Pat and opens its page. For a computer with no screen, or a system that cannot mount it, take `linux-amd64.tar.gz` | Debian 11, or another Linux with glibc 2.31, and `fusermount3` or `fusermount` |'
ok 'the AppImage for 64-bit Arm' holds '| `aarch64.AppImage` | Linux with a desktop on a 64-bit Arm computer, such as a Raspberry Pi with the 64-bit desktop. Used as the one above. For a Pi with no screen take `linux-arm64.tar.gz` | Raspberry Pi OS 11, Debian 11, or another Linux with glibc 2.31, and `fusermount3` or `fusermount` |'
ok 'how to get the licence texts out of the AppImage' holds '--appimage-extract'
ok 'whose program is at the front of the AppImage' says 'the AppImage runtime, a small program that the AppImage project built, not patcc'\''s build'
ok 'the package for a system that cannot mount it' holds 'fuse3'
ok 'the row for Windows on Arm' holds '| `windows-arm64.zip` | Windows 11 on a computer with an Arm processor: a laptop with a Snapdragon processor, or a Windows virtual machine on a Mac with Apple silicon | Windows 10 |'
ok 'the row for x86-64 Windows sends Arm computers to the other' holds '| `windows-amd64.zip` | Windows 10 or 11 on a PC or laptop with an Intel or AMD processor. The one to take unless the Windows is 32-bit or older than 10, or the computer has an Arm processor: there take `windows-arm64` | Windows 10 |'
ok 'what an archive holds' holds 'THIRD-PARTY.md'
ok 'what was changed in Hamlib for Windows on Arm' holds 'The Hamlib 4.7.2 of the Windows on Arm archive has one line of Hamlib'\''s later commit 2b5608a0a038 added to that source.'
ok 'what was not tried' holds 'nobody has done that'
ok 'where the Arm programs were run' says 'those for Windows on Arm on Windows 11 on Arm'
ok 'what was not run on Arm' says 'Windows 10, Windows 10 on Arm or Windows 7'
ok 'no link that only works inside the repository' lacks '](../'
ok 'the checklist by its full address' holds '](https://github.com/AC8L/patcc/blob/main/CHECKLIST.md)'
ok 'the text says how to check only once' [ "$(grep -c 'Get-FileHash' <<<"$out")" -eq 1 ]
ok 'which archives have XARA' holds 'also have XARA inside'
ok 'the Windows archives have none' holds 'the three for Windows have none'
ok 'the library that XARA needs on Linux' holds 'libasound2'
ok 'XARA'\''s document by its full address' holds '](https://github.com/AC8L/patcc/blob/main/XARA.md)'

out=$(bash "$script" 0.2.0 '' 2>&1)
ok 'no previous tag: the script succeeds' [ $? -eq 0 ]
ok 'the first commit is there' holds 'First change'
ok 'the second commit is there' holds 'Second change'
ok 'the third commit is there' holds 'Third change'

# A pull request merged on GitHub leaves a merge commit behind.
g() { git -c user.name=test -c user.email=test@example.invalid "$@"; }
git checkout -q -b topic &&
	g commit -q --allow-empty -m 'Third change on a branch' &&
	git checkout -q - &&
	g merge -q --no-ff -m 'Merge pull request #7 from x/topic' topic || exit 1

out=$(bash "$script" 0.2.0 v0.1.0 2>&1)
ok 'after a merge: the script succeeds' [ $? -eq 0 ]
ok 'the merged commit is there' holds 'Third change on a branch'
ok 'the merge commit is not' lacks 'Merge pull request'

out=$(bash "$script" 0.2.0 v9.9.9 2>&1)
ok 'a previous tag that does not exist fails' [ $? -ne 0 ]

exit "$failed"
