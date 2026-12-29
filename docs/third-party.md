# Third-party components

patcc itself is under the [MIT License](../LICENSE). This page names the work of other projects that is inside
patcc, inside the archives of a release and inside an AppImage, with the licence of each and where its notices and
its source are.

The exact version of each is in [`third_party/components.json`](../third_party/components.json). On your own
computer the command `patcc components`, **About patcc** on the page and the file `THIRD-PARTY.md` of an archive
name each component of the patcc that you have, with its version, what it was built from, its licence and where
its source is.

## Inside patcc itself

The page uses a copy of the stylesheet of **[Pat](https://github.com/la5nta/pat)** (`MIT`), which contains
**Bootstrap 3** (`MIT`), **bootstrap-select** (`MIT`) and **bootstrap-tokenfield** (`MIT`), and Bootstrap's
Glyphicons font (`MIT`). Pat's notice is in
[`internal/web/static/PAT-LICENSE`](../internal/web/static/PAT-LICENSE), and those of the libraries are in
[`internal/web/static/PAT-WEB-LICENSES.md`](../internal/web/static/PAT-WEB-LICENSES.md), Pat's file for its whole
web page.

The program also contains the standard library of **[Go](https://go.dev/)** (`BSD-3-Clause`),
**[pflag](https://github.com/spf13/pflag)** (`BSD-3-Clause`), and on Windows
**[golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys)** (`BSD-3-Clause`). In the 32-bit program for Windows of a
release the library is that of **[go-legacy-win7](https://github.com/thongtech/go-legacy-win7)** (`BSD-3-Clause`).

An archive of a release holds all these notices, in `licenses/patcc/`.

## The programs patcc runs

The programs that patcc runs, **Hamlib** (`GPLv2+` / `LGPLv2.1+`), **Pat** (`MIT`), **XARA** (`MIT`) and what they
use, are other projects' work under their own licences, and patcc runs them as separate programs. A patcc that
carries none, as one built with `go build`, uses those you install. patcc has no button that updates them, and
downloads nothing while it runs.

## In the archives of a release

The archives of a release carry these programs, built by patcc's build service and not by those projects.
[`third_party/components.json`](../third_party/components.json) lists the sources they are built from, each with its
exact version, and the scripts in [`scripts/carried/`](../scripts/carried) build them.

| Component | Licence | In which archives | Changed |
| --- | --- | --- | --- |
| **Hamlib** 4.7.2, with **libusb** (`LGPL-2.1-or-later`) inside | `GPLv2+` / `LGPLv2.1+`; as a whole under the GPL version 3 | all | For Windows on Arm, one line of Hamlib's own later commit 2b5608a0a038, which is the file in [`third_party/patches/`](../third_party/patches). Otherwise as it is |
| A second **Hamlib**, for the Lab599 TX-500MP, with **libusb** inside | as the first | all | AC8L's build, from [AC8L/Hamlib](https://github.com/AC8L/Hamlib), which has the model for that radio; see [Hamlib and Pat](../HAMLIB_AND_PAT.md#which-ones-patcc-uses) |
| **Pat**, on Linux with **libax25** (`LGPL-2.1-or-later`) inside | `MIT` | all | As it is |
| **XARA**, which is XaraNext 1.3.0 | `MIT` | Linux and macOS; those for Windows have none | One change, Link705's, which adds the option `--drive-max-db`; see [XARA](../XARA.md#what-patcc-carries) |

A part of Hamlib is under the GPL version 3 or later, so the carried Hamlib programs as a whole go out under the GPL
version 3. The Rust crates in XARA and Rust's standard library are named in the archive's `THIRD-PARTY.md`.

## In an AppImage

The AppImage of a release holds what the archive of the same processor holds, and one more program at the front of
the file: the [AppImage runtime](https://github.com/AppImage/type2-runtime) 20251108, which mounts the file and
starts patcc. The AppImage project built it, not patcc's build. Its source is at
<https://github.com/AppImage/type2-runtime/tree/20251108>.

The runtime holds **libfuse** 3.15.0 (`LGPL-2.1-only`), **squashfuse** (`BSD-2-Clause`), **zstd** (`BSD-3-Clause`),
**zlib** (`Zlib`), **musl** (`MIT`) and **mimalloc** (`MIT`). libfuse is a component of its own in
[`third_party/components.json`](../third_party/components.json), with its source archive, and its licence text is
[`third_party/licenses/libfuse.txt`](../third_party/licenses/libfuse.txt).

## Where the notices and the sources are

- **In an archive:** `THIRD-PARTY.md` names each component with its version, what it was built from, its licence and
  where its source is. The licence texts are in `licenses/`, and those of what is inside patcc itself in
  `licenses/patcc/`.
- **In an AppImage:** run it with `--appimage-extract`. The notices and licence texts are then in
  `squashfs-root/usr/share/doc/patcc`, with those of the runtime and of libfuse too.
- **In this repository:** the licence texts are in [`third_party/licenses/`](../third_party/licenses).
- **Sources:** a release holds no copies of the sources of these components. `THIRD-PARTY.md` gives, for each, the
  address of exactly the source that it was built from.
