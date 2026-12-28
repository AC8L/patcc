# patcc

**Pat command and control**: a companion for [Pat](https://github.com/la5nta/pat), the Winlink client, that sets up and runs Hamlib's `rigctld` for your radios.

> **Status: first version; not yet tried with a real radio.** The automated tests run it against Hamlib's
> Dummy radio, and the part that talks to Pat also against Pat's own program on macOS. Not tried so far: a
> real radio, Windows and Linux by hand, and starting at login on a real machine. Make the first tries with a
> dummy load; the [checklist](CHECKLIST.md) goes through them step by step.

patcc is an independent project. It is not part of Pat and is not endorsed by the Pat project.

The manual is two pages in [`man/`](man), as in Pat's own repo: `man ./man/patcc.1` shows the commands, the
variables and the files, and `man ./man/patcc-http.1` the service and its page, and what to do when something is
wrong.

## Why

Pat does not speak any radio's CAT protocol. To tune or key a radio it sends a few generic requests to a
`rigctld`, and `rigctld` translates them for the one radio model it was started with. Pat's config page
expects that `rigctld` to be running already. Choosing the right model number, starting `rigctld` with the
right serial port, keeping it running and entering its address in Pat is left to the operator.

patcc does that part: pick the radio from a list, and it runs `rigctld` and adds it to Pat as a rig.

Pat's maintainer has said that Pat should stay a client and that an external service should own such
processes (see [la5nta/pat#388](https://github.com/la5nta/pat/issues/388) and the review that closed
[la5nta/pat#544](https://github.com/la5nta/pat/pull/544)). patcc is meant as a proof of concept of such a
service.

## What it does

- It has a web page in Pat's look, and a command line that can do everything with radios that the page can.
- You choose a radio model from Hamlib's list, a serial port, the speed and how the radio is keyed.
- It starts one `rigctld` per radio on its own local port, restarts it if it stops, and stops it when the
  radio is unplugged or patcc exits. The port is the next free one when the radio is set up and then stays
  the same.
- It adds each radio to Pat as a rig through Pat's own HTTP API, without touching anything else in Pat's
  config.
- It runs by itself next to a Pat that is already running, or starts Pat together with itself.
- It keeps a log of everything it does, and changes no setting by itself.
- It is one program, and is meant to be small enough for a Raspberry Pi Zero 2 W. A patcc that carries Hamlib
  and Pat needs nothing else installed; see [Requirements](#requirements).

## Requirements

- macOS, Linux or Windows. Linux includes Raspberry Pi OS on a Raspberry Pi, down to the first Pi and the
  Zero, which the 32-bit archive is for. For the oldest system that each archive is made for, see
  [Releases](#releases).
- Nothing else for a patcc from a [release](#releases): it carries Hamlib and Pat inside.
- [Go](https://go.dev/) 1.26 or later, only to build patcc from source; see [Build and start](#build-and-start)
  for what such a patcc needs besides.

## Build and start

```
git clone https://github.com/AC8L/patcc.git
cd patcc
go build
./patcc http
```

On Windows the program is `patcc.exe`. In the commands below, `patcc` stands for the program you built: type
`./patcc` in its folder, or copy it to a folder on your PATH.

A patcc that you build this way carries nothing, so it needs Hamlib and Pat installed. `patcc components` says
what yours carries.

- [Hamlib](https://hamlib.github.io/), for `rigctl` and `rigctld`.
  - macOS: `brew install hamlib`
  - Debian, Raspberry Pi OS: `sudo apt install libhamlib-utils`
  - Windows: unpack the Windows build from the Hamlib project's releases, and give its `bin` folder in
    patcc's settings.
- Pat, for the rig to be added to.

Leave `patcc http` running and open <http://127.0.0.1:8090/>. Press **Add a radio**, choose the serial port
and the model, and press **Save and start**. When the radio answers, its frequency appears and the rig is
added to Pat. Then choose the rig for VARA HF, or for another transport, on Pat's Configure page. Ctrl-C stops
patcc and every `rigctld` it started; so do `patcc stop` and **Stop patcc** in the **Action** menu at the top of
the page, which first write to the log how to start patcc again. Starting and stopping Pat, and **About**, are in
that menu too.

To look around without a radio, tick **Show test models** in the form and choose Hamlib's Dummy, or run
`patcc add Test --model 1`. This also adds a rig named Test to Pat; removing the radio takes it out again.

`patcc install` makes patcc start when you log in, and `patcc uninstall` undoes that. On a Raspberry Pi
where nobody logs in, use `patcc install --boot`.

## Hamlib and Pat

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

## Releases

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

**Windows 7** can be tried only by hand, as in part 13 of the [checklist](CHECKLIST.md), and nobody has done that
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

## Commands

| Command | What it does |
| --- | --- |
| `patcc http [-a ADDRESS] [--with-pat]` | Run the service: the web page and each radio's `rigctld` |
| `patcc status` | Show the radios, Hamlib and Pat |
| `patcc models [TEXT]` | List Hamlib's radio models, or those matching the text |
| `patcc ports` | List the serial ports |
| `patcc components [--json]` | Name the third-party programs that patcc carries |
| `patcc add NAME --port DEVICE --model MODEL` | Set up a radio and start it |
| `patcc edit NAME` | Change a radio |
| `patcc remove NAME` | Remove a radio, and its rig in Pat |
| `patcc on NAME`, `patcc off NAME` | Switch a radio on or off |
| `patcc restart NAME` | Start a radio's `rigctld` again |
| `patcc move NAME [--to PORT]` | Move a radio to another TCP port |
| `patcc output NAME` | Show what a radio's `rigctld` printed last |
| `patcc log [NAME] [-n N]` | Show what patcc did, and when |
| `patcc pat [start \| stop \| add NAME \| apply]` | Show Pat's state, start or stop Pat, give it a radio, or have it reload its config |
| `patcc settings [--pat-addr URL] [--pat-bin PATH] [--hamlib-dir DIR] [--first-port N] [--with-pat[=false]]` | Show patcc's settings, or change those that are given |
| `patcc hamlib rescan` | Look for Hamlib again, as after installing it or changing its folder |
| `patcc install [--with-pat] [--boot] [-a ADDRESS]` | Start the service at login |
| `patcc uninstall` | No longer start the service at login |
| `patcc stop [--yes]` | Stop the service, with its radios and the Pat it started; the log then says how to start it again |
| `patcc version` | Print the version |

`patcc help COMMAND` tells what a command does, and `patcc COMMAND --help` lists its options too. All but `http`,
`install`, `uninstall`, `components`, `version` and `help` talk to the running service, but `models` and `ports`
work without it too. Those that talk to it take `--addr ADDRESS` if the service is not at the usual address, and
`--json`. The exit status is 0 for done, 1 for could not, and 2 for a wrong command line.

`remove` always asks first. `edit`, `off`, `restart`, `move` and `pat stop` ask while Pat has a Winlink session
or does not say whether it has one. `--yes` answers yes in advance. Without a terminal to ask at, and without
`--yes`, they fail and change nothing.

## Environment variables

For Pat's address and program, Hamlib's folder, the first port and starting Pat, the page and `patcc settings`
have settings too. A variable goes before the setting; `patcc settings` then shows the variable's value and
names the variable. The variables that count are those of the running service: one started by `patcc install`
does not see the variables of your terminal.

| Variable | Meaning | If not set |
| --- | --- | --- |
| `PATCC_ADDR` | Address of patcc's page, for `patcc http` and for the commands that talk to it | `127.0.0.1:8090` |
| `PATCC_PAT_ADDR` | Pat's address | `http://localhost:8080` |
| `PATCC_PAT_BIN` | The `pat` program to start | the setting, else the carried Pat, else the `pat` on the PATH |
| `PATCC_WITH_PAT` | `true` starts Pat together with patcc | `false` |
| `PATCC_HAMLIB_DIR` | The folder with `rigctl` and `rigctld` | the setting, else the carried Hamlib, else wherever `rigctld` is found |
| `PATCC_FIRST_PORT` | Where the search for a free `rigctld` port begins | `4532` |
| `PATCC_CONFIG_DIR` | Folder of the stored radios and settings | `patcc` in the system's folder for settings |
| `PATCC_STATE_DIR` | Folder of the log, the list of running programs and the unpacked carried programs | `patcc` in the system's folder for such files |

## Good to know

- **The page has no password.** At its usual address, on `127.0.0.1`, any user and any program on the same
  machine can use it, and through the setting for the `pat` program it can start a program. With
  `patcc http -a 0.0.0.0:8090` anyone who can reach the machine can do that and key radios, so do this only on
  a network you trust.
- The page answers only when it is opened by IP address, as `localhost`, or by the machine's own name, also
  with `.local`. By any other name it is refused.
- patcc starts Pat only on its own machine: when Pat's address is `localhost`, a loopback address such as
  `127.0.0.1`, or `0.0.0.0`. With `localhost` or a loopback address, a Pat that patcc starts can be opened only
  on that machine.
- Pat's address `0.0.0.0`, as in `patcc settings --pat-addr 0.0.0.0:8080`, means every network interface of
  the machine (`[::]` does too, for IPv6). A Pat that patcc starts then **answers the whole network without a
  password**, so do this only on a network you trust. patcc itself talks to it at `127.0.0.1`.
- patcc never stops a Pat it did not start. The Pat it did start is stopped when patcc exits.
- While Pat has a Winlink session, patcc asks before it does anything that would disturb it, and Pat is not
  reloaded until you press **Apply to Pat** after the session.
- If Pat is not running when a new radio answers for the first time, the radio stays "not in Pat". Start Pat and
  press **Add to Pat**. The same can happen when Pat needs more than 10 seconds to return after a reload; the
  log says so, and **Add to Pat** repairs it.
- Rigs in Pat that patcc did not create are listed and never changed.
- A radio in patcc is always a serial port of this machine behind `127.0.0.1` and a port number. Only the
  port number can be changed. A rig in Pat can be much else, such as a radio on the network that runs its
  own `rigctld`.
- "Default VFO" of a radio (`--vfo A` or `--vfo B`) is the field of that name of a rig in Pat, and patcc
  writes it there. Left at "Default", Pat uses the VFO the radio is on. For VFO A or B patcc starts `rigctld`
  in VFO mode, which Pat needs for them. Set it in patcc, not in Pat.
- Pat connects to a rig with a VFO when it reads its rigs, at its start and at each reload, and is without
  the rig if `rigctld` does not take connections then. So patcc waits for a `rigctld` that is starting, up to
  10 seconds, before it has Pat reload or starts Pat. If the `rigctld` is still not there, for instance
  because the radio is unplugged, the log says so and the change stays waiting: press **Apply to Pat** once
  the radio is ready.
- So a rig that patcc created and that you then edit in Pat (another address or port, a serial device, a
  VFO) is Pat's from then on. patcc logs that, lists the rig under "Other rigs in Pat" and never changes it
  again. The radio keeps running in patcc and says "not in Pat". To have it in Pat again, give the radio
  another name in patcc, or remove that rig in Pat, and press **Add to Pat**.
- A rig that you rename or remove in Pat leaves its radio "not in Pat" as well. The renamed rig is listed
  under "Other rigs in Pat". **Add to Pat again** adds a rig for the radio anew.
- A change you made in patcc that Pat did not take, for example because Pat was not running, is not an edit
  in Pat: the row says "other address in Pat", and **Add to Pat again** gives Pat the new address.
- A radio cannot get the name of a rig that Pat already has, whoever set it up, nor the name of another
  radio. Upper and lower case make no difference.
- Only one patcc can run with the same config or state folder. A second one ends with a message.
- If another program takes a radio's port, the page shows the conflict. patcc does not choose another port by
  itself: free the port, or give the radio a new one. A modem that keys through the old address needs the new
  one too.
- RTS and DTR are held off when `rigctld` starts, except a line you chose for keying, so that starting it
  should not key the radio. "Leave RTS and DTR as Hamlib sets them" (`--leave-lines`) turns that off.
- A radio whose model uses hardware handshake, as several Yaesu and Kenwood models do, does not start until
  "Leave RTS and DTR as Hamlib sets them" is ticked. Its row says so.
- If `rigctld`'s output says that the speed is not supported, choose a speed instead of "Model's default". The
  default of some models is one that the operating system refuses.
- "Extra arguments" go to `rigctld` as they are, but these are refused:
  - the model, the device and the speed;
  - the listening address and port, and `--bind-all`;
  - `--vfo`, which patcc gives when the radio has a "Default VFO";
  - the devices and types for keying and carrier detect;
  - the RTS and DTR state and the handshake, unless "Leave RTS and DTR as Hamlib sets them" is ticked;
  - the multicast settings, and the program that controls a tuner;
  - a bare `--`, and settings for `--set-conf` that are not written as name=value.

  Write an option letter and its value as separate words, as in `-C timeout=500`. In `-Ctimeout=500` patcc takes
  every letter for an option, and refuses it.
- The log file is `patcc.log` in the state folder: `~/Library/Application Support/patcc` on macOS,
  `~/.local/state/patcc` on Linux and `%LocalAppData%\patcc` on Windows, unless `PATCC_STATE_DIR` or
  `XDG_STATE_HOME` says otherwise. `patcc log` and the page show only what happened since patcc started.
- On Linux the user who runs patcc needs permission to use the serial port. On Raspberry Pi OS and Debian, that
  is being in the group `dialout`.
- On Windows, starting at login is set up by hand. `patcc install` installs nothing there and tells you how.

## Not in the first version

- Modems (VARA, XARA, ARDOP) and their sound cards, and radios behind a TCI server. Both are planned; see
  below.
- Setting up radios reached over the network. Add such a radio in Pat itself; patcc lists it and leaves it
  as it is.
- A menu entry inside Pat, which would need a change in Pat.
- Passwords or encryption. patcc and every `rigctld` it starts listen on this machine only by default. On a
  Raspberry Pi with no screen the page can be opened to the local network, as Pat's can, on a network you trust.

## After the first version

Planned, in this order:

1. **Radios behind a TCI server.** patcc runs [tciadapter](https://github.com/ftl/tciadapter) for such a
   radio, as it runs `rigctld` for a serial one, so that Pat can tune it.
2. **Audio for TCI radios.** Moving a TCI radio's receive and transmit audio to and from local sound
   devices, on macOS, Windows and Linux, so that a modem can use that radio.
3. **Modems.** Setting up VARA, ARDOP and other modems, and starting them when a connection needs them.

From the modem step on, every radio, local or remote, is to be added in patcc, because patcc will then set
up the modems as well as Pat.

## License

Copyright © 2026 Sardar Azari. Licensed under the [MIT License](LICENSE).

### Third-Party Components

The page uses a copy of the stylesheet of **[Pat](https://github.com/la5nta/pat)** (`MIT`), which contains
**Bootstrap 3** (`MIT`), **bootstrap-select** (`MIT`) and **bootstrap-tokenfield** (`MIT`), and Bootstrap's
Glyphicons font (`MIT`). Pat's notice is in
[`internal/web/static/PAT-LICENSE`](internal/web/static/PAT-LICENSE), and those of the libraries are in
[`internal/web/static/PAT-WEB-LICENSES.md`](internal/web/static/PAT-WEB-LICENSES.md), Pat's file for its whole web
page. The program also contains the standard library of **[Go](https://go.dev/)** (`BSD-3-Clause`),
**[pflag](https://github.com/spf13/pflag)** (`BSD-3-Clause`), and on Windows
**[golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys)** (`BSD-3-Clause`). In the 32-bit program for Windows of a
release the library is that of **[go-legacy-win7](https://github.com/thongtech/go-legacy-win7)** (`BSD-3-Clause`).
An archive of a release holds all these notices, in `licenses/patcc/`.

patcc itself is under the MIT License. The programs it runs, **Hamlib** (`GPLv2+` / `LGPLv2.1+`), **Pat** and
what they use, are other projects' work under their own licences, and patcc runs them as separate programs. One
that carries none, as one built from source, uses those you install. patcc has no button that updates them, and
downloads nothing while it runs.

The archives of a release carry them, built by patcc's build service and not by those projects. Neither Hamlib nor Pat
is changed for it. [`third_party/components.json`](third_party/components.json) lists the sources they are built from,
each with its exact version, and the scripts in [`scripts/carried/`](scripts/carried) build them. The command `patcc
components`, **About patcc** and the archive's `THIRD-PARTY.md` name each component with its version, what it was
built from, its licence and where its source is. The licence texts are in the archive's `licenses/`, and the source
archives of both Hamlibs, libusb, libax25 and Pat are files of the release. A part of Hamlib is under the GPL version
3 or later, so the carried Hamlib programs as a whole go out under the GPL version 3.

<p align="center"><br><b>73 de AC8L</b></p>
