<p align="center">
  <img src="internal/web/static/patcc_logo.svg" alt="patcc" width="96">
</p>

<h1 align="center">patcc</h1>

<p align="center">
  <b>Pat command and control: a companion for <a href="https://github.com/la5nta/pat">Pat</a>, the Winlink client,<br>
  that sets up and runs Hamlib's <code>rigctld</code> for your radios.</b>
</p>

<p align="center">
  <a href="https://github.com/AC8L/patcc/actions/workflows/ci.yml"><img src="https://github.com/AC8L/patcc/actions/workflows/ci.yml/badge.svg" alt="Build patcc packages"></a>
  <a href="https://github.com/AC8L/patcc/releases"><img src="https://img.shields.io/github/v/release/AC8L/patcc?include_prereleases&label=release" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT License"></a>
  <img src="https://img.shields.io/badge/runs%20on-macOS%20%C2%B7%20Linux%20%C2%B7%20Raspberry%20Pi%20%C2%B7%20Windows-555" alt="Runs on macOS, Linux, Raspberry Pi and Windows">
</p>

<p align="center">
  <a href="docs/screenshots/page.png"><img src="docs/screenshots/page.png" width="720" alt="patcc's page in a build of 0.3.0-beta1 that carries XARA. Under the menu bar, with the green light, Open Pat and the Action menu, a box names what patcc carries: Hamlib 4.7.2, a second Hamlib for the Lab599 TX-500MP, XARA 1.3.0 with Link705's drive change, and Pat 1.1.0, which patcc started and which runs at 127.0.0.1:8085. The Radios list has two radios of Hamlib's Dummy model: Test at 127.0.0.1:4750 on 7.102 500 MHz and Test 2 at 127.0.0.1:4751 on 14.105 000 MHz, both switched on and in Pat, each with a button for its details; under Test 2 a line says to choose it under VARA HF on Pat's Configure page. Below the list is the button Add a radio. Then come Other rigs in Pat with none, and Modem to Radio Bindings: Pat's VARA HF uses XARA on Test, with the button Set in Pat and what Pat has now, 127.0.0.1:8410 and the rig Test; under it one binding, XARA for VARA HF on Test with the sound device VB-Cable, a drive of -5 dB, chosen for Pat's VARA HF and idle, with a button for its details; and the button Add a binding. Last come the closed sections Patcc Settings and Pat's output, and Patcc Log with the lines of adding the two radios, binding XARA, setting Pat's VARA HF, switching one radio off and on and restarting the other"></a>
  <br>
  <sub>The page with two radios of Hamlib's Dummy model, which need no real radio</sub>
</p>

---

> **Status: first version, a beta.** It was tried with a real radio, a QRP Labs QMX, on macOS with Pat. The
> automated tests run it against Hamlib's Dummy radio, and the part that talks to Pat also against Pat's own
> program on macOS. Not tried so far: Windows and Linux by hand, and starting at login on a real machine. Make
> the first tries with a dummy load; the [checklist](CHECKLIST.md) goes through them step by step.
>
> The first modem, [XARA](XARA.md), is new, and has not been tried with a radio through patcc.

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
- On macOS and Linux it binds the XARA modem to a radio, and starts XARA when Pat connects; see
  [Modems](#modems).
- It is one program, and is meant to be small enough for a Raspberry Pi Zero 2 W. A patcc that carries Hamlib
  and Pat, and on Linux and macOS XARA, needs nothing else installed for them; see [Requirements](#requirements).

## Requirements

- macOS, Linux or Windows. Linux includes Raspberry Pi OS on a Raspberry Pi, down to the first Pi and the
  Zero, which the 32-bit archive is for. Windows includes Windows on a computer with an Arm processor, which has an
  archive of its own. The text of each [release](https://github.com/AC8L/patcc/releases) says which archive is for
  which system, and the oldest system it is made for.
- Nothing else for radios and Pat: patcc carries Hamlib and Pat inside, and for Linux and macOS XARA too.
- For the AppImage: Linux on x86-64 or 64-bit Arm with a desktop, glibc 2.31 or later, and `fusermount3` or
  `fusermount` to mount it.
- For the XARA modem only: macOS or Linux. On Linux the carried [XARA](XARA.md#what-patcc-carries) uses the system's
  ALSA library, libasound.
- [Go](https://go.dev/) 1.26 or later, only to build patcc from source.

## Install and start

All in one: the archive of a release holds patcc with Hamlib and Pat inside it, and for Linux and macOS XARA too.
Nothing else needs to be installed for them, except that XARA on Linux uses the system's libasound.

On a Linux desktop the AppImage is less work. It is one file that holds the same patcc as the archive:

1. Download `patcc-VERSION-x86_64.AppImage`, or `patcc-VERSION-aarch64.AppImage` for a 64-bit Arm computer, from
   the [releases](https://github.com/AC8L/patcc/releases).
2. Make it executable, in its properties in the file manager or with `chmod +x`, and double-click it. patcc
   starts Pat too, unless one already runs, and opens its page. No window stays open. Once the page is there, another
   double-click opens it again. While patcc is still starting, a second one opens nothing: it ends with the message
   that patcc is already running.

With words after its name the AppImage is the `patcc` command, as in `./patcc-VERSION-x86_64.AppImage status`. If
a double-click does nothing, run the file in a terminal to read why. If the system cannot mount it, install the
package `fuse3`, or take the archive. The release build runs the AppImage unpacked; a double-click has not been
tried.

With the archive, for a computer with no screen and for macOS and Windows:

1. Download the archive for your system from the [releases](https://github.com/AC8L/patcc/releases) and unpack
   it.
2. In its folder run `./patcc http`, on Windows `patcc.exe http`.

Or build the same from source, on macOS or Linux:

```
git clone https://github.com/AC8L/patcc.git
cd patcc
./make.bash
./patcc http
```

`./make.bash` builds patcc with the released Hamlib, the Hamlib for the Lab599 TX-500MP, Pat and the XARA modem
inside. It takes several minutes the first time.
[Hamlib and Pat](HAMLIB_AND_PAT.md#building-patcc-with-or-without-them) says what it needs, and which options
leave programs out; without all three it is a plain `go build`.

In the commands below, `patcc` stands for the program: type `./patcc` in its folder, or copy it to a folder on
your PATH. With the AppImage, type the file's name in its place.

Leave `patcc http` running and open <http://127.0.0.1:8090/>. Press **Add a radio**, choose the serial port
and the model, and press **Save and start**. When the radio answers, its frequency appears and the rig is
added to Pat. Then choose the rig for a transport on Pat's Configure page; for XARA as the modem of VARA HF or
VARA FM, see [Modems](#modems). Ctrl-C stops patcc, every `rigctld` it started and a modem it runs; so do
`patcc stop` and **Stop patcc** in the **Action** menu at the top of the page, which first write to the log how to
start patcc again. Starting and stopping Pat, and **About**, are in that menu too.

To look around without a radio, tick **Show test models** in the form and choose Hamlib's Dummy, or run
`patcc add Test --model 1`. This also adds a rig named Test to Pat; removing the radio takes it out again.

To have patcc start by itself when you log in, turn on **Start patcc with the computer** under **Patcc
Settings** on the page, or run `patcc install`; `patcc uninstall` undoes that. On a Raspberry Pi where nobody
logs in, also tick **Also with nobody logged in** there, or run `patcc install --boot`.

An AppImage has two limits here. It can be set up to start at login only, not with nobody logged in; take the
archive for that. And one that runs unpacked, because the system cannot mount it, cannot be set up at all. Keep the
file in a lasting folder before you switch this on: what is set up names the file.

## Hamlib and Pat

patcc carries Hamlib and Pat, and uses them unless you name others: "Hamlib's folder" and "The `pat` program"
under **Patcc Settings**. A Pat that already runs is used as it is. A patcc that was built to carry none uses
those on the PATH. `patcc components` names what yours carries.

[Hamlib and Pat](HAMLIB_AND_PAT.md) has the rest: the order in which they are chosen, how to use your own, the
second Hamlib for the Lab599 TX-500MP, where the carried programs are unpacked, and how to build patcc with or
without them.

## Modems

patcc's first modem is XARA, which speaks VARA's protocol. You bind it to one of patcc's radios, for VARA HF or
VARA FM: under **Modem to Radio Bindings** press **Add a binding**, or run `patcc audio` and `patcc bind`. patcc
then starts XARA when Pat connects, and stops it when Pat is done.

Pat has no entry named XARA, so Pat is pointed at it under **VARA HF** or **VARA FM**, in one of two ways:

- On patcc's page, choose the radio in the line "Pat's VARA HF uses" (or VARA FM) and press **Set in Pat**, or run
  `patcc use hf RADIO` (or `fm`).
- Or on Pat's Configure page, under **VARA HF**, enter `127.0.0.1:8400` as the modem's address and choose the radio
  as the rig; under **VARA FM** the address is `127.0.0.1:8500`. Then restart Pat as that page offers.

[XARA](XARA.md) has the rest: the fields of a binding, the drive and the QMX, registered speeds, the microphone on
a Mac, ALSA on Linux, and which `xara` program patcc uses.

## Commands

| Command | What it does |
| --- | --- |
| `patcc http [-a ADDRESS] [--with-pat] [--env NAME=VALUE] [--no-window]` | Run the service: the web page and each radio's `rigctld` |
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
| `patcc settings [--pat-addr URL] [--pat-bin PATH] [--hamlib-dir DIR] [--first-port N] [--with-pat[=false]] [--xara-bin PATH] [--xara-hf-addr HOST:PORT] [--xara-fm-addr HOST:PORT] [--first-modem-port N]` | Show patcc's settings, or change those that are given |
| `patcc audio` | List the sound devices that a modem can use |
| `patcc bind RADIO --mode hf\|fm --capture ID --playback ID` | Bind the XARA modem to a radio, or change the binding |
| `patcc unbind RADIO --mode hf\|fm` | Remove a radio's binding of XARA |
| `patcc modem RADIO [stop]` | Show a radio's modem, or stop it |
| `patcc use hf\|fm RADIO\|none` | Choose the radio for Pat's VARA HF or VARA FM; Pat has no entry named XARA |
| `patcc hamlib rescan` | Look for Hamlib again, as after installing it or changing its folder |
| `patcc install [--with-pat] [--boot[=false]] [-a ADDRESS] [--env NAME=VALUE] [--no-start] [--user NAME]` | Start the service at login, or with `--boot` on Linux when the computer starts |
| `patcc install --show` | Show what is set up to start |
| `patcc uninstall [--no-stop] [--user NAME]` | No longer start the service by itself |
| `patcc stop [--yes]` | Stop the service, with its radios, the modems that it runs and the Pat it started; the log then says how to start it again |
| `patcc version` | Print the version |

`patcc help COMMAND` tells what a command does, and `patcc COMMAND --help` lists its options too. All but `http`,
`install`, `uninstall`, `components`, `version` and `help` talk to the running service, but `models` and `ports`
work without it too. Those that talk to it take `--addr ADDRESS` if the service is not at the usual address, and
`--json`. The exit status is 0 for done, 1 for could not, and 2 for a wrong command line.

`remove` and `unbind` always ask first. `edit`, `off`, `restart`, `move` and `pat stop` ask while Pat has a
Winlink session or does not say whether it has one; all of these but `pat stop` also ask while the radio's modem
runs. `bind` asks when it changes the binding of a modem that runs, and `modem RADIO stop` during a session.
`--yes` answers yes in advance. Without a terminal to ask at, and without `--yes`, they fail and change nothing.

## Environment variables

For Pat's address and program, Hamlib's folder, the first port, starting Pat and the four values of XARA, the
page and `patcc settings` have settings too. A variable goes before the setting; `patcc settings` then shows the
variable's value and names the variable. The variables that count are those of the running service: one started by
`patcc install` does not see the variables of your terminal, only those given with `--env NAME=VALUE`. The switch
on the page keeps the variables of the patcc that runs.

| Variable | Meaning | If not set |
| --- | --- | --- |
| `PATCC_ADDR` | Address of patcc's page, for `patcc http` and for the commands that talk to it | `127.0.0.1:8090` |
| `PATCC_PAT_ADDR` | Pat's address | `http://localhost:8080` |
| `PATCC_PAT_BIN` | The `pat` program to start | the setting, else the carried Pat, else the `pat` on the PATH |
| `PATCC_WITH_PAT` | `true` starts Pat together with patcc | `false` |
| `PATCC_HAMLIB_DIR` | The folder with `rigctl` and `rigctld` | the setting, else the carried Hamlib, else wherever `rigctld` is found |
| `PATCC_FIRST_PORT` | Where the search for a free `rigctld` port begins | `4532` |
| `PATCC_XARA_BIN` | The `xara` program to start | the setting, else the carried one, else the `xara` on the PATH |
| `PATCC_XARA_HF_ADDR` | Where patcc listens for Pat's VARA HF, on this port and the next | the setting, else `127.0.0.1:8400` |
| `PATCC_XARA_FM_ADDR` | Where patcc listens for Pat's VARA FM, on this port and the next | the setting, else `127.0.0.1:8500` |
| `PATCC_FIRST_MODEM_PORT` | Where the search for the ports of a running modem begins | the setting, else `8320` |
| `PATCC_CONFIG_DIR` | Folder of the stored radios and settings | `patcc` in the system's folder for settings |
| `PATCC_STATE_DIR` | Folder of the log, the list of running programs and the unpacked carried programs | `patcc` in the system's folder for such files |

## Good to know

- patcc started by a double-click on the AppImage has no window. Closing the browser's tab ends nothing:
  **Stop patcc** in the page's **Action** menu does, and so does `patcc stop`.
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
  itself: free the port, or give the radio a new one. A modem that you set up yourself and that keys through the
  old address needs the new one too; XARA as patcc starts it gets it by itself.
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
- On Windows, `patcc install` sets up the start at the next login and starts nothing now.
  `patcc.exe http --no-window` runs patcc without a console window; what it prints is then in `output.log` in the
  state folder.

## Not in the first version

- Modems other than XARA, such as VARA and ARDOP, and radios behind a TCI server. Both are planned; see below.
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
3. **Modems.** XARA is in, for patcc's own radios; see [Modems](#modems). ARDOP, VARA on Windows and VARA through
   Wine or CrossOver are to follow.

A later part of the modem step is to let a modem be bound to a rig that patcc does not run. From then on every
radio, local or remote, is to be added in patcc, because patcc will then set up the modems as well as Pat.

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

patcc itself is under the MIT License. The programs it runs, **Hamlib** (`GPLv2+` / `LGPLv2.1+`), **Pat**,
**XARA** (`MIT`) and what they use, are other projects' work under their own licences, and patcc runs them as separate
programs. One that carries none, as one built with `go build`, uses those you install. patcc has no button that
updates them, and downloads nothing while it runs.

The archives of a release carry them, those for Windows without XARA, built by patcc's build service and not by those
projects. Hamlib and Pat are built as they are, except that the Hamlib 4.7.2 of the archive for Windows on Arm has one
line of Hamlib's own later commit 2b5608a0a038, which is the file in [`third_party/patches/`](third_party/patches).
XARA, which is XaraNext 1.3.0, has one change, Link705's, which adds the option `--drive-max-db`; see
[XARA](XARA.md#what-patcc-carries). The Rust crates in it and Rust's standard library are named in the archive's
`THIRD-PARTY.md`. [`third_party/components.json`](third_party/components.json) lists the sources they are built from,
each with its exact version, and the scripts in [`scripts/carried/`](scripts/carried) build them. The command `patcc
components`, **About patcc** and the archive's `THIRD-PARTY.md` name each component with its version, what it was
built from, its licence and where its source is. The licence texts are in the archive's `licenses/`, and the source
archives of both Hamlibs, libusb, libax25 and Pat are files of the release. A part of Hamlib is under the GPL version
3 or later, so the carried Hamlib programs as a whole go out under the GPL version 3.

The AppImage of a release holds one more program, at the front of the file: the
[AppImage runtime](https://github.com/AppImage/type2-runtime) 20251108, which mounts the file and starts patcc. The
AppImage project built it, not patcc's build. It holds **libfuse** 3.15.0 (`LGPL-2.1-only`), **squashfuse**
(`BSD-2-Clause`), **zstd** (`BSD-3-Clause`), **zlib** (`Zlib`), **musl** (`MIT`) and **mimalloc** (`MIT`). libfuse is
a component of its own in [`third_party/components.json`](third_party/components.json), with its source archive, and
its licence text is [`third_party/licenses/libfuse.txt`](third_party/licenses/libfuse.txt). The runtime's source is at
<https://github.com/AppImage/type2-runtime/tree/20251108>. To read the notices and licence texts, run the AppImage
with `--appimage-extract`: they are then in `squashfs-root/usr/share/doc/patcc`.

<p align="center"><br><b>73 de AC8L</b></p>
