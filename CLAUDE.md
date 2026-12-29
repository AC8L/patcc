# Notes for Claude Code sessions

patcc ("Pat command and control") is a companion for [Pat](https://github.com/la5nta/pat), the Winlink
client. It sets up and runs Hamlib's `rigctld` for each radio and adds it to Pat as a rig, and it starts the XARA
modem when Pat connects. Start with `README.md`. `HAMLIB_AND_PAT.md` is the part of it on which Hamlib and which
Pat patcc uses, and on what it does with the ones it carries, and `XARA.md` the part on XARA; the README has a few
lines on each and a link. `docs/third-party.md` names the work of other projects in patcc, in a release's archives
and in an AppImage, with licences; the README has one paragraph on it, under "License", and a link.

**Status (2026-12-28): first version, a beta; tried with a real radio (a QRP Labs QMX) on macOS with Pat, not yet
by hand on Windows or Linux, nor starting at login. The first modem, XARA, is in and has not been tried with a
radio through patcc.** `CHECKLIST.md` is the list of checks to do by hand. Commit and push only when the owner
asks.

The manual for operators is the two pages in `man/`, `patcc.1` and `patcc-http.1`. When the page, a command or a
setting changes, change them, the README, `HAMLIB_AND_PAT.md`, `XARA.md` and the texts of `patcc help`
(`internal/cli/helptext.go`) with it. `mandoc -T lint man/*.1` must print nothing.

`scripts/release-notes.md` is the text that every release shows above its files: what the files are, the oldest
system of each file, what was not tried, and how to check a download. Its table has a row for every file of a
release, and the column "Best for" says which computer and system that file is the right one for, and which file
to take instead where two could serve. `scripts/release-notes.sh` puts it after the list of changes. Change it
when a platform, a file, an oldest system or the contents of an archive change. Links in it need full addresses.

Documents are placed as in Pat's repo: manual pages in `man/`, and the other documents at the top. `docs/` holds
the README's pictures, in `docs/screenshots/`, and one document, `docs/third-party.md`. It is there and not at the
top because everything under `docs/` is documentation for the build; see "Documentation only" below. Its links to
other files of the repository begin with `../`.

The picture at the top of the README, `docs/screenshots/page.png`, shows a release's own program, started with
`http --with-pat` in folders of its own, with two radios of Hamlib's Dummy model. It is a full-page picture of a
window 1040 wide, with the log scrolled to its end so that no line with a folder of the machine shows. Take it again
when the page changes, and bring its `alt` text in the README up to date.

The page follows Pat's own pages: Pat's menu bar with the status light and the Action menu, Pat's stylesheet for
colours and fonts, and notes under fields as on Pat's Configure page. Look at Pat's `web/src` before adding to it.

The logo is the drawing `internal/web/static/patcc_logo.svg`. The README shows it at its top, from that path. The
PNG files beside it are made from it and must be made again when it changes: `rsvg-convert -w 512 -h 512` gives
`patcc_logo.png`, the same with 192 gives `patcc_logo_192.png`, and the drawing without its `clip-path` attribute
gives `patcc_icon.png` at 512, the square one for systems that cut an app's icon themselves. `manifest.json` names
them for a browser that keeps the page as an app.

## Commands

```
gofmt -l .            # must print nothing
go vet ./...
go test ./...
scripts/dev-run.sh    # a trial run with a pretend Pat, its own folders and its own ports; Ctrl-C ends it
scripts/dev-run.sh --carried    # the same with a patcc that carries stand-ins for two Hamlibs and a Pat
./make.bash           # builds ./patcc with the real Hamlibs, Pat and XARA inside; minutes the first time
go run ./internal/testkit/cmd/startuppage    # the page over a pretend system, for starting with the computer
```

Run the first three before every commit. The tests use the installed Hamlib if there is one.

`TestRealPat` in `internal/service` runs only if `PATCC_TEST_PAT_BIN` names a `pat` program. Build that one
from Pat's source for the test. It gets its own config, folders, log and port.

## Carried programs

patcc can carry third-party programs inside itself. `internal/carried` embeds the folder
`internal/carried/payload/`, which holds only `.keep` in the repository, so a plain `go build`
carries nothing and needs no build option. A build that carries programs places them there before `go build`:
`manifest.json`, which names the components and lists each file with its SHA-256 and size, and for each file
`files/COMPONENT/NAME.gz`. Git ignores them. The pack command writes that payload:

```
go run ./internal/carried/cmd/pack -manifest FILE -from DIR -out internal/carried/payload
```

`-manifest` is the manifest without its `files`; `-from` holds the built files as `COMPONENT/NAME` for the
manifest's components, and what is in those folders is carried; `-out` receives the payload. Do not leave a
payload in the working tree: every build from it would carry it. `scripts/dev-run.sh --carried` and `make.bash` pack in a copy.

`patcc carried-check` is for the build, and `patcc help` does not list it. It unpacks what the program carries
into a temporary folder, which it removes again, runs the programs there, and fails if they are not as the
manifest says: each program has its files; `rigctld --version`, `pat version` and `xara --version` hold the
manifest's version; each Hamlib lists the models it is carried for, and the Hamlib for all other models lists none
of those; `xara --help` names `--drive-max-db`, which shows that the drive change is in it. It starts no modem and
lists no sound devices. Run it on a built patcc on the system it was built for.

**What a full build carries** is in `third_party/components.json`: each source with its exact version, its licence
and its address, pinned by SHA-256 (an archive) or by commit (git). `third_party/licenses/ID.txt` is the licence text
of each. Hamlib and Pat are built as they are, but for one line of Hamlib's own later commit in Hamlib 4.7.2 for
Windows on Arm, from `third_party/patches/`. XARA, which comes with two more files, its vendor archive of crates and
a patch, is built with that patch. `scripts/carried/rust.json` pins the Rust that builds it. The scripts are in
`scripts/carried/`, and the comment at the top of each says how it is used and how it fails:

| Script | What it does |
| --- | --- |
| `prepare.sh`, `build.sh` | Set up the build system, and build all programs for one platform there. They call `target.sh`, `fetch.sh`, `kept.sh`, `build-hamlib.sh`, `build-pat.sh`, `build-xara.sh`, `modules.sh`, `crates.sh`, `licence.sh` and `raspbian.sh` |
| `kept.sh` | Fails if a text of `third_party/licenses/` is not the one in the source |
| `modules.sh` | Names what Go put into a built program, for Pat and for patcc itself, with the licence texts |
| `crates.sh` | Names the crates that cargo put into XARA, with the licence texts |
| `needs.sh` | Fails if a program needs more than the oldest system it is for has, or if one for Windows lacks a protection |
| `check-armv6.sh` | Shows that the 32-bit Raspberry Pi programs ran on the first Pi's processor |
| `notices.sh` | Writes `THIRD-PARTY.md` and `licenses/` of an archive, from the manifest and what `modules.sh` found in patcc |
| `check-release.sh` | Fails if a release lacks a platform of `third_party/platforms.txt` or an archive's licence texts, or if a manifest lacks a program that the list has for its platform or has one that it does not. It fails too if an AppImage of `third_party/appimages.txt` is missing, cannot be read, holds another patcc than its archive, or lacks a licence text, and if there is one that the list does not ask for. It looks into an AppImage with `unsquashfs`, of squashfs-tools, and does not run it |

**WiNRADiO receivers.** The carried Hamlibs lack some models that Hamlib has. On Linux WR-1000, WR-1500, WR-1550,
WR-3100, WR-3150, WR-3500, WR-3700 and WR-G313 are left out, because the licence of a file for their Linux driver
does not go together with that of other parts of Hamlib: `build-hamlib.sh` builds without them there, and fails if
they get in. Hamlib itself has none of them on macOS, and only WR-G313 on Windows. This is said here only: the owner
took it out of the releases' text.

**`make.bash`**, at the top as in Pat's repo, is the build for a person: it builds the programs for the computer
it runs on with `build.sh` (on Linux in a container of the workflow's Debian, on a Mac after `prepare.sh --check`,
which installs nothing), keeps them in `.build/`, packs them in a copy of the folder and builds `./patcc` there.
`--without-hamlib`, `--without-pat` and `--without-xara` go on to `build.sh`; with all three it is `go build`. A
person who builds gets Hamlib, Pat and XARA inside unless they ask otherwise: keep it so. The README shows the
short way only, and `HAMLIB_AND_PAT.md` has the options and what the build needs. The workflow's job `make`
proves it on Linux and macOS. `scripts/make_test.sh` tests it with stand-ins and compares its Debian with the
workflow's.

**What the build trusts**, besides the sums and commits in the list:

- GitHub's runners, with the tools on them, and GitHub's own actions, which the workflow names by tag
- the archive keys of Debian and of Raspbian, with which apt checks each package
- go.dev, for the sums in `scripts/carried/go.json`, and for the Go that `actions/setup-go` fetches for patcc
- the release page of go-legacy-win7, for the sum of that toolchain, which has no signature
- the release page of llvm-mingw, for the sum of that compiler, which has no signature: parts of it are in the
  Hamlibs for Windows on Arm
- rust-lang.org, for the sums in `scripts/carried/rust.json`: the Rust that builds XARA, whose standard library
  becomes a part of it
- the release pages of `AppImage/appimagetool` and `AppImage/type2-runtime`, for the three sums of the tool that
  makes the AppImages and of the runtime for each processor. patcc's build did not build the runtime either: it is
  the program at the front of each AppImage

**To raise a version in the list:**

1. Change the source's entry: `version` with `archive` and `sha256`, or with `ref` and `commit`. Compare the SHA-256
   with the one that the project publishes. For a Hamlib, for Pat and for XARA, `version` must be in what the program
   prints as its version, or `patcc carried-check` fails. For XARA `build-xara.sh` wants exactly `xara VERSION`.
2. Look at the licences of the new version. Bring `licence` and `third_party/licenses/ID.txt` up to date. A Go module
   of Pat with a licence that `licence.sh` does not know stops the build, and so does a text in
   `third_party/licenses/` that the new source does not have. A new notice inside Hamlib's files stops nothing. What
   `licence.sh` lists by hand is for one version of a module only: read the licence of a new one, then change the
   script.
3. A new commit for the TX-500MP Hamlib needs a new lasting tag in AC8L/Hamlib, `patcc-tx500mp-` and the next
   number, so that the commit can still be fetched when its branch is rebased. The owner decides on the commit and
   makes the tag. Never move a tag that is there.
4. When a Hamlib release has model 2060 itself, `patcc carried-check` fails, because the second Hamlib is then no
   longer needed. Take it out on purpose, from the list and from the scripts.
   When a Hamlib release has the commit of a file in `third_party/patches/`, remove the source's `patches` entry
   from `third_party/components.json`, that file, and `hamlib` from the sources that `TestEveryPatchIsHere` in
   `third_party/components_test.go` expects to have patches. Then take the patch out of the sentences that name it,
   in this file, `README.md`, `docs/third-party.md` and `scripts/release-notes.md`, whose test looks for it.
5. Go is named in three places that must agree: the workflow, `scripts/carried/go.json` and `go-legacy-win7` in the
   list. `go test ./third_party` compares them.
6. For XARA, the three SHA-256 sums and the one commit of Link705 in its addresses change together. The patch is for
   one version of XARA, and Link705's `third_party/xara/README.md` says how to make it again. The version in XARA's
   `.rust-version` must be that of `rust.json`. The table in `crates.sh` is for these versions of the crates, so read
   the licence of a new one and then change the table. `xara --help` must still name `--drive-max-db`, or
   `carried-check` fails. Some texts name these by hand and nothing compares them, so change them too: `XARA.md` has
   XARA's version, Rust's version and the commit of Link705, `docs/third-party.md` and `scripts/release-notes.md`
   have XARA's version, and the `note` of XARA's entry in the list has its version and the commit.
7. The build reads the version of Rust from `rust.json` alone. Take each sum from `xz_hash` in the Rust project's
   `channel-rust-VERSION.toml`, and compare it with the `.sha256` file beside the archive and with the sum of the
   downloaded archive: all three must agree.
8. A push to a working branch builds none of this. Run the workflow by hand on the branch before it is merged, with
   `trial_release` ticked to see the release's files too.
9. For llvm-mingw, `version`, `archive` and `sha256` change together. The release has no file of sums: take the
   SHA-256 that GitHub shows for the file, and compare it with that of the downloaded archive. Keep to the `ucrt`
   archive for x86-64 Linux. `build.sh` compares the licence text with the archive; read what is new in it. The
   Debian that the workflow names for Windows on Arm must be new enough for the compiler's own programs.
10. appimagetool and the AppImage runtime have the entries `appimagetool` and `appimage-runtime` in the list; the
    runtime for 64-bit Arm is under its `with`. Change `version`, `archive` and `sha256`, for the runtime both
    processors' at once. Bring `third_party/licenses/appimagetool.txt` and `appimage-runtime.txt` up to date by
    hand: nothing compares them with the sources. libfuse, which is linked into the runtime, has the entry `libfuse`
    with `"inside": ["appimage-runtime"]`, so it is in no archive's manifest and `scripts/appdir.sh` writes its part
    of the AppImage's notices from the list. Its `version`, `archive` and `sha256` are those that
    `scripts/common/install-dependencies.sh` of the runtime's source names at the runtime's version: read that file
    when the runtime is raised, and bring `third_party/licenses/libfuse.txt` up to date from that archive. Nothing in
    the build fetches it. `scripts/appdir.sh` names by hand what else is linked into the runtime, with the version of
    squashfuse; change that too. `docs/third-party.md` and `scripts/release-notes.md` name these by hand as well,
    with the runtime's version and libfuse's, and `scripts/appdir_test.sh` has both versions.
    The file pinned as appimagetool 1.9.1 calls itself a continuous build. If its project replaces it, the sum no
    longer fits and the build stops: raise the pin then, as said here.

## Builds and releases

The workflow `.github/workflows/ci.yml` builds on GitHub. `scripts/ci-mode.sh` chooses the build of each run.

| What runs it | Build |
| --- | --- |
| Push to a working branch (any but `v1` and `main`) | Quick check, on Linux: the script tests, `gofmt`, `go vet`, `go test`; nothing if the branch differs from `main` in documentation only |
| Push to `v1` | Full draft build; nothing if what `v1` adds to `main` is documentation only |
| Push to `main`, as by a merge | Release if the push changes a `VERSION` that was there before it; otherwise nothing |
| Pull request to `main` from `v1` | Nothing: the push to `v1` has decided about the commit |
| Pull request to `main` from another branch, or from a fork | Full draft build; nothing if it is documentation only |
| Run by hand (`workflow_dispatch`) | Full draft build |

The full build has these jobs. `carried`, `build` and `check` run once for each of eight systems:

- `test`: the tests on macOS, Linux, Windows and Windows on Arm, there with the Hamlib project's x86-64 Hamlib
  under Windows' emulation
- `carried`: builds the third-party programs, or takes them from the cache while the list, the licence texts, the
  patches and `scripts/carried/` are unchanged. It builds for Windows on Arm in a Debian 13 with llvm-mingw, and for
  Linux and the rest of Windows in Debian 11. When it builds XARA it runs XARA's own tests, on the systems whose
  build machine can run the program: Linux x86-64, Raspberry Pi 64-bit and macOS on Apple silicon. Tests that fail
  are run once more (`tests` in `build-xara.sh`), since some measure time; the log names what failed the first time.
  One test is left out on Apple silicon (`left_out` in that script) until XARA's source no longer counts its
  keepalives by the turns of a loop: take the line out with the XARA that mends it.
- `build`: places the carried programs inside patcc, and packs the archive with `THIRD-PARTY.md` and `licenses/`.
  For a platform of `third_party/appimages.txt` it then makes the AppImage from the same folder
- `check`: runs the carried programs from the packed archive with `patcc carried-check`, and `needs.sh` on each. On
  Linux the system has libasound2, which XARA needs, and nothing else: it is a Debian 11, and for the 32-bit
  Raspberry Pi a Raspberry Pi OS 11, which has libgcc-s1 too. It runs each AppImage there too, unpacked and without
  network, and compares what it says it carries with what the archive's patcc said; a double-click is not tried
- `release-check`: installs squashfs-tools and runs `check-release.sh` on all files, as `release` does
- `make`: runs `./make.bash` on Linux and on macOS, as a person who builds from source does, and on Linux with
  each option (`--without-pat`, `--without-hamlib`, `--without-xara`) and with all three too

A draft build's archives stay with the run for 7 days. Its program says `<VERSION>-draft.<run number>`, a release's
says `<VERSION>`, and one built with `go build` on your own computer says `<VERSION>-dev`.

**Documentation only** is this list and nothing else: `README.md`, `HAMLIB_AND_PAT.md`, `XARA.md`, `CHECKLIST.md`,
`CLAUDE.md` and `.gitignore` at the top of the repository, and everything under `docs/`. These files reach no
build and no archive. Anything that ends up in the program or in the archives is never on the list, such as the
pages in `man/`, `LICENSE` and the page's files under `internal/web/static/`. When the answer is not clear, the build
runs.

**A release** is made only by a push to `main`, as by a merge, that changes `VERSION`, so raise it. Adding the file is
not a change: the first release is the first change of `VERSION` after the file exists on `main`. The build does not
check that the new number is higher. The tag is `v<VERSION>` and must not exist yet; if it does, the release fails and
the tag is not moved. A version that holds `alpha`, `beta` or `rc` is marked as a pre-release. A release holds
the archives of the platforms of `third_party/platforms.txt`, the AppImages of `third_party/appimages.txt`, and
`SHA256SUMS`, which lists them; `check-release.sh` must pass before it is made.
It holds only patcc's own files, by the owner's word: no source archives of Hamlib, Pat, XARA or the libraries in them.
`THIRD-PARTY.md` in each archive gives the address of each source instead. To try the release step, run the
workflow by hand with `trial_release` ticked: it makes a draft release with the tag `trial-<run number>`.

**When a release run fails.** If a job of the full build fails on that push to `main`, the `release` job is
skipped and the run is red. "Re-run failed jobs" on that run makes the release once they pass; the run keeps its
archives for 7 days, and after that use "Re-run all jobs". A run by hand never makes a release, only the draft
of a trial. If the failure needs a change to the code, the pull request that fixes it must change `VERSION`
again. When the commit `main` was at before a push is not known (as after a forced push, or when the branch is
new), no release is made and `VERSION` must be changed again.

**`gate` is the one check that `main` requires.** It passes when `changes`, the job that chooses the build,
succeeded and so did the jobs of that build: `quick`, or `test`, `carried`, `build`, `check`, `release-check` and
`make`. When there is nothing to build it needs `changes` alone. The job carries the name `gate` only
in the run that decides about the commit for `main`: the push to `v1`, or a pull request to `main` from any
other branch, a fork's `v1` included. Elsewhere it is named `gate (not for main)`. `scripts/ci-mode.sh` decides
the name; if `changes` fails before it has, the name is `gate (not for main)`. On the pull request from `v1`,
the check `gate` comes from the push to `v1` and not from a run by hand, which is named `gate (not for main)`,
so if it is missing, push a new commit to `v1`.

These rules rely on two settings on GitHub that are the owner's: the branch `v1` exists, and the protection of
`main` requires the check `gate`. Without them the rules run but nothing enforces them.

The scripts of these rules, each with its test (those of `scripts/carried/` are above):

| Script | What it does | Test |
| --- | --- | --- |
| `scripts/ci-mode.sh` | Chooses the build and names the gate | `scripts/ci-mode_test.sh` |
| `scripts/docs-only.sh` | Says whether changed paths are documentation only | `scripts/docs-only_test.sh` |
| `scripts/release-tag.sh` | Gives a release's tag, and fails if it exists | `scripts/release-tag_test.sh` |
| `scripts/release-notes.sh` | Writes a release's notes | `scripts/release-notes_test.sh` |

**The AppImages** are made by two scripts, of which the comment at the top says how each is used and how it fails.
They are not in `scripts/carried/`, as a change there builds all carried programs anew. `third_party/appimages.txt`
says which platforms get an AppImage, and what the processor is called in its file name.

| Script | What it does | Test |
| --- | --- | --- |
| `scripts/appdir.sh` | Lays out the folder that an AppImage is made of, from the folder that the archive is packed from, and adds the AppImage runtime to its `THIRD-PARTY.md` | `scripts/appdir_test.sh` |
| `scripts/appimage.sh` | Fetches appimagetool and the runtime as pinned in the list, and makes the AppImage | `scripts/appimage_test.sh` |

Run a test with `bash`, as `bash scripts/ci-mode_test.sh`. The quick check and the Linux and macOS tests of the
full build run all of them, those in `scripts/carried/` too.

## Layout

`main.go` only calls `internal/cli`. `patcc http` runs the service; the commands that work with radios and Pat
are HTTP clients of it. Under `internal/`:

- `cli`: the commands and their options; the client of the service; the start without words in an AppImage
- `service`: the rules: radios, port conflicts, rigs in Pat, starting and stopping Pat
- `httpapi`: the JSON API over the service, and which host names it answers to
- `web`: the page, embedded in the program: plain HTML and JavaScript, and a copy of Pat's stylesheet
- `store`: `radios.json`, the stored radios and settings
- `dirs`: where the config and state folders are
- `lockfile`: keeps a second patcc off the same folders
- `eventlog`: the log of what patcc did
- `hamlib`: finds Hamlib, reads its model list, builds the arguments of `rigctld`
- `rigctl`: asks a running `rigctld` for frequency and transmit state
- `serialports`: lists and compares names of serial ports; opens none
- `carried`: the third-party programs placed inside patcc: the manifest, packing, unpacking and checking them
- `netport`: finds free TCP ports
- `proc`: runs, interrupts and stops one child process
- `modem`: listens for Pat, starts a modem program when Pat connects, passes the bytes through and stops it
- `vara`: follows VARA's command lines, to tell a session, listening and the last activity
- `xara`: what is XARA's own: its command line, the drive rules, its device list and what a program file can do
- `patapi`: the client of Pat's HTTP API, and changes to Pat's config
- `install`: starting at login or at boot, with launchd, systemd or the registry of Windows: reads what is set
  up, and arms or disarms the next start
- `fakepat`: a pretend Pat for tests and trial runs
- `fakesystem`: a pretend system (`systemctl`, `loginctl`, `launchctl` and the Windows login entries) for tests
  and trial runs
- `testkit`: stand-ins shared by the tests of several packages
- `testport`: the TCP ports that tests use by number. A test never asks the system for a free port to use a moment
  later, and never picks a number of its own: the system may give such a port to any outgoing connection.

`scripts/refresh-pat-css.sh` copies Pat's stylesheet and fonts, with their notices, from a build of Pat. Do not edit
the copies.

## Safety when building and testing

- **A real Pat may be running on the machine**, at `127.0.0.1:8080`, which is Pat's default address and
  patcc's default address for Pat. Tests and trial runs must name another Pat address and use an isolated
  Pat (its own `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME` and port).
- **Never run a bare `pat` command.** Every Pat command empties Pat's log file unless given its own with
  `--log`.
- **Never open or probe a serial port.** Some USB devices carry a GPS on a second serial port, and writing
  to it can upset it. For `rigctld` tests use Hamlib model 1 (Dummy), which needs no port.
- **Do not connect to radio control programs** already listening on the machine. They may drive a real
  transmitter.
- **Trial runs name their own VARA addresses**, and never use port 8300, where a default Pat looks for its
  modems, 8400 or 8500, patcc's usual addresses, where a station's own programs may be at work, or 8320, the
  first port of a running modem.
- **Tests and trial runs never reach the real launchd, systemd, registry or Task Scheduler**: they go through
  stand-ins and temporary folders. To look at the page's switch use `startuppage`, not a patcc that can set up a
  real service.

## Checking web UI changes

After any web UI change, open the page with both playwright-chrome and playwright-safari, take a
screenshot in each, and fix any differences in layout, fonts, or spacing before calling the work done.

## Working with the Pat project

- Read Pat's `develop` branch for reference.
- Pat's maintainer does not want Pat to start or supervise other programs (la5nta/pat#544, closed
  2026-12-09). Do not propose that. A separate service is welcome (la5nta/pat#388).
- Anything posted to the Pat project is written and posted by the owner, under Pat's AI policy
  (`AI_POLICY.md` in Pat's repository).

## Conventions decided so far

- The service starts with `patcc http`, as Pat starts with `pat http`; `--with-pat` also starts Pat.
- Settings from the environment use the prefix `PATCC_`.
- Platforms: macOS, and Linux including Raspberry Pi OS down to the Pi Zero 2 W. Windows builds for x86-64, 32-bit
  and Arm, and the automated tests are set up to run there, but it has not been tried by hand.
