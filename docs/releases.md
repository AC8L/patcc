# Releases

A release, once published, is on the repository's [Releases page](https://github.com/AC8L/patcc/releases). It
has an archive for each system, named `patcc-<version>-<system>-<processor>.tar.gz`, or `.zip` for Windows:

| Archive name ends in | For | Oldest system |
| --- | --- | --- |
| `linux-arm64.tar.gz` | Raspberry Pi with a 64-bit system | Raspberry Pi OS 11, or another Linux with glibc 2.31 |
| `linux-arm.tar.gz` | Raspberry Pi with a 32-bit system, also the first Pi and the Zero | Raspberry Pi OS 11, or another Linux with glibc 2.31 |
| `linux-amd64.tar.gz` | Linux on an x86-64 computer | Debian 11, or another Linux with glibc 2.31 |
| `darwin-arm64.tar.gz` | Mac with Apple silicon | macOS 12 |
| `darwin-amd64.tar.gz` | Mac with an Intel processor | macOS 12 |
| `windows-amd64.zip` | 64-bit Windows on an x86-64 computer | Windows 10 |
| `windows-386.zip` | 32-bit Windows | Windows 7 with Service Pack 1 |

An archive holds:

- the program, `patcc` or on Windows `patcc.exe`, with Hamlib and Pat inside it. You need no Go, no Hamlib and no
  Pat to run it;
- `LICENSE`, the licence of patcc itself;
- `THIRD-PARTY.md`, which names the parts of other projects inside patcc itself, then each program that patcc
  carries and what is inside it, with version, licence and source, and `licenses/`, the licence text of each;
- the manual pages `man/patcc.1` and `man/patcc-http.1`.

Beside the archives a release has five source archives, with `-source` in their names: those of the parts under the
GPL or the LGPL, and that of Pat, which has such a part linked in on Linux. You need them only to read, change or
build those programs.

**Oldest systems.** The build reads in the file of each carried program which system it asks for: on Linux the newest
version of glibc that it names, on macOS and Windows the oldest system that it gives for itself, and everywhere the
libraries that it loads. For 32-bit Windows it also compares each function that the program names with those of
Windows 7. Functions that a program looks up only while it runs are not seen, and for macOS and 64-bit Windows no
functions are compared. So this finds many faults, but it is no proof that a program starts there. The build also runs
them on Debian 11 for the two 64-bit Linux archives, on a pretend first Raspberry Pi (qemu) for the 32-bit one, on
macOS 26 (those for Intel under Rosetta) and on Windows Server 2022. They have not been run on a real Raspberry Pi,
macOS 12, Windows 10 or Windows 7.

**Windows 7** can be tried only by hand, as in part 13 of the [checklist](../CHECKLIST.md), and nobody has done that
yet. Neither the Go project nor the Pat project supports Windows 7. The 32-bit patcc and its Pat are built with
[go-legacy-win7](https://github.com/thongtech/go-legacy-win7), another project's changed Go. Any release may stop
working there.

**Not signed.** The programs are not signed with a developer's certificate for macOS or Windows, and not notarised
by Apple. The system, or an antivirus program, may refuse to run a downloaded one.

**WiNRADiO receivers.** The carried Hamlibs lack some models that Hamlib has. On Linux WR-1000, WR-1500, WR-1550,
WR-3100, WR-3150, WR-3500, WR-3700 and WR-G313 are left out, because the licence of a file for their Linux driver
does not go together with that of other parts of Hamlib. Hamlib itself has none of them on macOS, and only WR-G313
on Windows.

To check a download, put the release's file `SHA256SUMS` in the folder that holds the downloaded archive, and
run there:

- Linux: `sha256sum -c --ignore-missing SHA256SUMS`
- macOS: `shasum -a 256 -c --ignore-missing SHA256SUMS`
- Windows (PowerShell): `Get-FileHash <archive>`, and compare the hash with the archive's line in `SHA256SUMS`.
