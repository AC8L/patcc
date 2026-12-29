## The files

This release has an archive for each system, named `patcc-<version>-<system>-<processor>.tar.gz`, or `.zip` for
Windows. For Linux on an Intel or AMD processor and on 64-bit Arm it also has an AppImage, one file named
`patcc-<version>-<processor>.AppImage`.

| File name ends in | Best for | Oldest system |
| --- | --- | --- |
| `x86_64.AppImage` | Linux with a desktop on a PC or laptop with an Intel or AMD processor. One file: make it executable and double-click it, and patcc starts with Pat and opens its page. For a computer with no screen, or a system that cannot mount it, take `linux-amd64.tar.gz` | Debian 11, or another Linux with glibc 2.31, and `fusermount3` or `fusermount` |
| `aarch64.AppImage` | Linux with a desktop on a 64-bit Arm computer, such as a Raspberry Pi with the 64-bit desktop. Used as the one above. For a Pi with no screen take `linux-arm64.tar.gz` | Raspberry Pi OS 11, Debian 11, or another Linux with glibc 2.31, and `fusermount3` or `fusermount` |
| `linux-arm64.tar.gz` | Linux on a 64-bit Arm computer: a Raspberry Pi with a 64-bit system, or a Linux virtual machine on a Mac with Apple silicon. The one for a computer with no screen. At a desktop the AppImage is less work | Raspberry Pi OS 11, Debian 11, or another Linux with glibc 2.31 |
| `linux-arm.tar.gz` | A Raspberry Pi with a 32-bit system. The only one for the first Pi and the Zero; on a Pi with a 64-bit system take `linux-arm64` | Raspberry Pi OS 11, or another Linux with glibc 2.31 |
| `linux-amd64.tar.gz` | Linux on a PC or laptop with an Intel or AMD processor (x86-64). The one for a computer with no screen. At a desktop the AppImage is less work | Debian 11, or another Linux with glibc 2.31 |
| `darwin-arm64.tar.gz` | A Mac with Apple silicon (M1 or later) | macOS 12 |
| `darwin-amd64.tar.gz` | A Mac with an Intel processor | macOS 12 |
| `windows-arm64.zip` | Windows 11 on a computer with an Arm processor: a laptop with a Snapdragon processor, or a Windows virtual machine on a Mac with Apple silicon | Windows 10 |
| `windows-amd64.zip` | Windows 10 or 11 on a PC or laptop with an Intel or AMD processor. The one to take unless the Windows is 32-bit or older than 10, or the computer has an Arm processor: there take `windows-arm64` | Windows 10 |
| `windows-386.zip` | A 32-bit Windows, or a Windows older than 10; see Windows 7 below | Windows 7 with Service Pack 1 |

**The AppImage.** Make the file executable: in its properties in the file manager, or with `chmod +x` and the
file's name. Then double-click it. patcc starts Pat and opens its page. Once the page is there, another
double-click opens it again; while patcc is still starting, a second one says that patcc is already running and opens
nothing. Closing the page ends nothing; "Stop patcc" in the page's **Action** menu does. With words after its name the
file is the `patcc` command. If nothing opens, run it in a terminal to read why. If the system cannot mount it, install
the package `fuse3`, or take the archive. It holds the same patcc as the archive of the same processor. It is not
signed and does not update itself. Before you switch on "Start patcc with the computer", keep the file in a folder
where it stays. Starting with nobody logged in can be set up from an AppImage too, and has not been tried on a real
machine. The build ran it unpacked in Debian 11 and has not tried a double-click.

At the front of the file is the AppImage runtime, a small program that the AppImage project built, not patcc's build.
It mounts the file and starts patcc. It holds libfuse 3.15.0, which is under the LGPL 2.1, and squashfuse, zstd, zlib,
musl and mimalloc under licences of their own. Its source is at
<https://github.com/AppImage/type2-runtime/tree/20251108>, and libfuse's is
<https://github.com/libfuse/libfuse/releases/download/fuse-3.15.0/fuse-3.15.0.tar.xz>. Run the file with
`--appimage-extract` to unpack it: the folder `squashfs-root/usr/share/doc/patcc/` then holds `LICENSE`,
`THIRD-PARTY.md` and `licenses/`, with the notices and licence texts of the runtime, of libfuse, of patcc and of the
programs inside it. The archive of the same processor has those too, but not the runtime's and libfuse's.

An archive holds:

- the program, `patcc` or on Windows `patcc.exe`, with Hamlib and Pat inside it. The five archives for Linux and
  macOS also have XARA inside, a modem for VARA HF and VARA FM; the three for Windows have none, because XARA has no
  Windows version. You need no Go, no Hamlib, no Pat and no XARA to run it;
- `LICENSE`, the licence of patcc itself;
- `THIRD-PARTY.md`, which names the parts of other projects inside patcc itself, then each program that patcc
  carries and what is inside it, with version, licence and source, and `licenses/`, the licence text of each;
- the manual pages `man/patcc.1` and `man/patcc-http.1`.

The release holds no copies of the sources of Hamlib, Pat, XARA and the libraries in them. `THIRD-PARTY.md` gives,
for each, the address of exactly the source that it was built from.
The Hamlib 4.7.2 of the Windows on Arm archive has one line of Hamlib's later commit 2b5608a0a038 added to that source.

**Oldest systems.** The build reads in the file of each carried program which system it asks for: on Linux the newest
version of glibc that it names, on macOS and Windows the oldest system that it gives for itself, and everywhere the
libraries that it loads. For 32-bit Windows it also compares each function that the program names with those of
Windows 7. Functions that a program looks up only while it runs are not seen, and for macOS and 64-bit Windows no
functions are compared. So this finds many faults, but it is no proof that a program starts there. The build also runs
them on Debian 11 for the two 64-bit Linux archives, on a pretend first Raspberry Pi (qemu) for the 32-bit one,
on macOS 26 (those for Intel under Rosetta), on Windows Server 2022, and those for Windows on Arm on Windows 11 on
Arm. They have not been run on a real Raspberry Pi, macOS 12, Windows 10, Windows 10 on Arm or Windows 7. That the
Arm programs start on Windows 10 on Arm rests on what the Go project says and on what the build reads in the files.

**XARA** is XaraNext 1.3.0 with one change, which lets a radio such as the QRP Labs QMX+ be driven to full power.
On Linux it uses the system's sound library, libasound: the package `libasound2`, or `libasound2t64` on newer
systems such as Debian 13 and Ubuntu 24.04. The build asks the carried XARA only for its version and its help. It
runs XARA's own tests for the two 64-bit Linux archives and for the Mac with Apple silicon, not for the 32-bit
Raspberry Pi and the Intel Mac. [XARA.md](https://github.com/AC8L/patcc/blob/main/XARA.md) has the rest.

**Windows 7** can be tried only by hand, as in part 13 of the [checklist](https://github.com/AC8L/patcc/blob/main/CHECKLIST.md), and nobody has done that
yet. Neither the Go project nor the Pat project supports Windows 7. The 32-bit patcc and its Pat are built with
[go-legacy-win7](https://github.com/thongtech/go-legacy-win7), another project's changed Go. Any release may stop
working there.

**Not signed.** The programs are not signed with a developer's certificate for macOS or Windows, and not notarised
by Apple. The system, or an antivirus program, may refuse to run a downloaded one.

## Check a download

Put the release's file `SHA256SUMS` in the folder that holds the downloaded file, and run there:

- Linux: `sha256sum -c --ignore-missing SHA256SUMS`
- macOS: `shasum -a 256 -c --ignore-missing SHA256SUMS`
- Windows (PowerShell): `Get-FileHash <archive>`, and compare the hash with the file's line in `SHA256SUMS`.
