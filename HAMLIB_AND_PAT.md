# Hamlib and Pat

Which Hamlib and which Pat patcc uses, how to use your own in place of the ones it carries, what it does with
the programs it carries, and how to build patcc with or without them. The [README](README.md) has the rest about
patcc.

## Which ones patcc uses

**Which Hamlib is in use.** The first of these that there is:

1. The folder named by the variable `PATCC_HAMLIB_DIR`, else by the setting "Hamlib's folder". That Hamlib is
   then used for every radio, and the carried ones are not used at all. If it cannot be used, patcc says so and
   does not fall back to another.
2. The Hamlibs that patcc carries.
3. The `rigctld` on the PATH.

So a blank "Hamlib's folder" means the carried Hamlib in a patcc that carries one, and in a patcc that carries
none, the `rigctld` on the PATH.

**Which Pat patcc starts.** The first of these that there is:

1. The program named by the variable `PATCC_PAT_BIN`.
2. The setting "The `pat` program".
3. The Pat that patcc carries.
4. The `pat` on the PATH.

If that program cannot be started, patcc does not try the next. So a blank "The `pat` program" means the carried
Pat in a patcc that carries one, and in a patcc that carries none, the `pat` on the PATH. This is about the Pat
that patcc starts; one that already answers at Pat's address is used as it is.

**To use another Hamlib or Pat instead of a carried one**, an installed one or one that you built yourself, name
it:

- Hamlib: under **Patcc Settings** on the page, enter the folder that holds `rigctl` and `rigctld` as "Hamlib's
  folder", press **Save settings**, then **Look for Hamlib again**. Or run `patcc settings --hamlib-dir DIR` and
  then `patcc hamlib rescan`. A radio whose `rigctld` is running stays on the Hamlib it started with until you
  press **Restart**, or run `patcc restart NAME`.
- Pat: enter the path of the `pat` program as "The `pat` program" and press **Save settings**, or run
  `patcc settings --pat-bin PATH`. It counts the next time patcc starts Pat. To change over now, choose **Stop
  Pat** and then **Start Pat** in the **Action** menu, or run `patcc pat stop` and `patcc pat start`.

To go back to the carried one, blank the setting the same way, as with `--hamlib-dir ""` or `--pat-bin ""`, and
for Hamlib look for it again. A value from `PATCC_HAMLIB_DIR` or `PATCC_PAT_BIN` goes before the setting for as
long as patcc runs with that variable.

**Your own Pat.** A patcc that carries Pat works with any other Pat as well, such as a build of your own. There are
two ways. Name its program as above, and patcc starts and stops that Pat in place of the carried one. Or start it
yourself: patcc uses the Pat that answers at Pat's address as it is, and starts none. `patcc status` and the box
under the bar say whether patcc started the Pat it works with, and whether that is the carried one.

**A second Hamlib.** The archives of a release carry a second Hamlib for the Lab599 TX-500MP, as model 2060:
Hamlib's releases have had no model for that radio, and their model 2050 cannot put it into DIG. It is carried
until a Hamlib release has the model. Each radio runs on the Hamlib that has its model: the second one serves
the models it is carried for and no other. The form says so when such a model is chosen, the row "Hamlib" of a
radio names the Hamlib that runs it, and `patcc status` names the models of the second one. patcc does not
change the model of a radio that is stored as 2050.

**A stored radio remembers its model's name**, as Hamlib may give a number to another model. If the Hamlib in
use lists another name under that number, the radio is not started and says so; edit the radio, choose the
model that is meant and save. A radio stored by an earlier patcc gets the name recorded at its first start,
which is logged.

**Unpacking.** patcc unpacks what it carries into `carried/` in its state folder, each carried set in a folder
of its own. Before it starts a carried program it checks the files against what it carries, puts back one that
differs, and logs that. At its start, a patcc that carries programs removes the folders of other sets, such as
an older patcc's, except one that a program still runs from. Commands that only ask the service something unpack
nothing. `patcc models` without a running service reads the carried Hamlib only if it is unpacked already, as
after one run of `patcc http`.

`patcc components` names what a patcc carries, and `patcc components --json` gives the same as JSON. It works
without the service. The page's **About patcc** lists the same components. An example of its shape only, with
words in capitals where your patcc prints its own:

```
Third-party components

PROGRAM VERSION
  built from: WHAT IT WAS BUILT FROM
  built by: WHO BUILT IT
  licence: LICENCE
  source: WHERE THE SOURCE IS
  PART VERSION
    built from: WHAT IT WAS BUILT FROM
    built by: WHO BUILT IT
    licence: LICENCE
    source: WHERE THE SOURCE IS

Unpacked into FOLDER
```

With carried Hamlibs in use, `patcc status` begins with a line for each, and says after Pat's state when the Pat
that patcc started is the carried one. For example:

```
Hamlib 4.7.2 2026-06-21T13:07:37Z SHA=40f63488f 64-bit, carried by patcc
For the Lab599 TX-500MP: Hamlib 5.0.0~git 2026-12-27T07:26:21Z SHA=7fb4b5791 64-bit, AC8L's build, carried by patcc
Pat at http://localhost:8080: running, started by patcc (Pat 1.1.0, carried by patcc)
```

## Building patcc with or without them

`./make.bash`, in the folder of the source, builds a patcc for the computer it runs on with Hamlib, Pat and the
[XARA](XARA.md) modem inside: the released Hamlib, the Hamlib for the Lab599 TX-500MP, Pat and XARA, in the same
versions and built by the same scripts as in an archive of a release. The result is `./patcc`. Options leave
programs out:

| Command | The patcc that it builds |
| --- | --- |
| `./make.bash` | carries Hamlib, Pat and XARA |
| `./make.bash --without-hamlib` | carries Pat and XARA, and uses the Hamlib that is installed |
| `./make.bash --without-pat` | carries Hamlib and XARA, and uses the Pat that is installed |
| `./make.bash --without-xara` | carries Hamlib and Pat, and uses the XARA that is installed |
| `./make.bash --without-hamlib --without-pat --without-xara` | carries nothing, and uses the Hamlib, the Pat and the XARA that are installed |

`--without-hamlib` leaves out both Hamlibs, so a Lab599 TX-500MP then needs an installed Hamlib that has its
model. `go build` builds the same patcc as the last line, on Windows too.

**What it needs.** [Go](https://go.dev/) 1.26 or later, and the network for the sources. To build the programs
that patcc carries, it needs more:

- macOS with Apple silicon: Xcode's command line tools, and `autoconf`, `automake`, `libtool`, `jq` and
  `pkgconf` from Homebrew. `make.bash` names those that are missing and installs nothing.
- Linux on x86-64 or 64-bit Arm, a Raspberry Pi with a 64-bit system included: Docker. The programs are built in
  a container of Debian 11, so that they run on older systems too.
- Elsewhere they cannot be built this way: on Windows, whatever its processor, on a Mac with an Intel processor
  and on a 32-bit Raspberry Pi OS. Take the archive of a release there, or build a patcc that carries nothing.

No Rust has to be installed for XARA: the build fetches its own, about 200 MB, into a folder that it removes. On
Linux the built patcc needs the system's ALSA library, libasound, to pass its check: the package `libasound2`, or
`libasound2t64` on newer systems.

The first build takes several minutes: it fetches and builds libusb, two Hamlibs, Pat and XARA. They are kept in
`.build/` and are built again only when their sources, the build scripts or the options change, so a later build
is quick. At its end `make.bash` has the new patcc run what it carries, and fails if a program does not start or
is not the version it should be.

`make.bash` makes the program only, and no AppImage. The file of notices and the licence texts that an archive of
a release has beside the program are not made; `patcc components` names each part with its licence and its source.

**A patcc that carries no Hamlib or no Pat** needs that one installed:

- [Hamlib](https://hamlib.github.io/), for `rigctl` and `rigctld`.
  - macOS: `brew install hamlib`
  - Debian, Raspberry Pi OS: `sudo apt install libhamlib-utils`
  - Windows: unpack the Windows build from the Hamlib project's releases, and give its `bin` folder in
    patcc's settings.
- [Pat](https://github.com/la5nta/pat), for the rig to be added to.

**A patcc that carries no XARA** needs a `xara` program of your own for the XARA modem, on macOS or Linux; see
[XARA](XARA.md#using-another-xara-program).
