# patcc

**Pat command and control**: a companion for [Pat](https://github.com/la5nta/pat), the Winlink client, that sets up and runs Hamlib's `rigctld` for your radios.

> **Status: first version; not yet tried with a real radio.** The automated tests run it against Hamlib's
> Dummy radio, and the part that talks to Pat also against Pat's own program on macOS. Not tried so far: a
> real radio, Windows and Linux by hand, and starting at login on a real machine. Make the first tries with a
> dummy load; the [checklist](docs/checklist.md) goes through them step by step.

patcc is an independent project. It is not part of Pat and is not endorsed by the Pat project.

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
- You choose a radio model from the list of the installed Hamlib, a serial port, the speed and how the radio
  is keyed.
- It starts one `rigctld` per radio on its own local port, restarts it if it stops, and stops it when the
  radio is unplugged or patcc exits. The port is the next free one when the radio is set up and then stays
  the same.
- It adds each radio to Pat as a rig through Pat's own HTTP API, without touching anything else in Pat's
  config.
- It runs by itself next to a Pat that is already running, or starts Pat together with itself.
- It keeps a log of everything it does, and changes no setting by itself.
- It is one program, with nothing else to install but Hamlib, and is meant to be small enough for a
  Raspberry Pi Zero 2 W.

## Requirements

- macOS, Linux or Windows. Linux includes Raspberry Pi OS on a Raspberry Pi, down to the Pi Zero 2 W.
- [Hamlib](https://hamlib.github.io/), for `rigctl` and `rigctld`. patcc does not bundle it.
  - macOS: `brew install hamlib`
  - Debian, Raspberry Pi OS: `sudo apt install libhamlib-utils`
  - Windows: unpack the Windows build from the Hamlib project's releases, and give its `bin` folder in
    patcc's settings.
- Pat, for the rig to be added to.
- [Go](https://go.dev/) 1.26 or later, to build patcc.

## Build and start

```
git clone https://github.com/AC8L/patcc.git
cd patcc
go build
./patcc http
```

On Windows the program is `patcc.exe`. In the commands below, `patcc` stands for the program you built: type
`./patcc` in its folder, or copy it to a folder on your PATH.

Leave `patcc http` running and open <http://127.0.0.1:8090/>. Press **Add a radio**, choose the serial port
and the model, and press **Save and start**. When the radio answers, its frequency appears and the rig is
added to Pat. Then choose the rig for VARA HF, or for another transport, on Pat's Configure page. Ctrl-C stops
patcc and every `rigctld` it started.

To look around without a radio, tick **Show test models** in the form and choose Hamlib's Dummy, or run
`patcc add Test --model 1`. This also adds a rig named Test to Pat; removing the radio takes it out again.

`patcc install` makes patcc start when you log in, and `patcc uninstall` undoes that. On a Raspberry Pi
where nobody logs in, use `patcc install --boot`.

## Commands

| Command | What it does |
| --- | --- |
| `patcc http [-a ADDRESS] [--with-pat]` | Run the service: the web page and each radio's `rigctld` |
| `patcc status` | Show the radios, Hamlib and Pat |
| `patcc models [TEXT]` | List Hamlib's radio models, or those matching the text |
| `patcc ports` | List the serial ports |
| `patcc add NAME --port DEVICE --model MODEL` | Set up a radio and start it |
| `patcc edit NAME` | Change a radio |
| `patcc remove NAME` | Remove a radio, and its rig in Pat |
| `patcc on NAME`, `patcc off NAME` | Switch a radio on or off |
| `patcc restart NAME` | Start a radio's `rigctld` again |
| `patcc move NAME [--to PORT]` | Move a radio to another TCP port |
| `patcc output NAME` | Show what a radio's `rigctld` printed last |
| `patcc log [NAME] [-n N]` | Show what patcc did, and when |
| `patcc pat [start \| stop \| add NAME \| apply]` | Show Pat's state, start or stop Pat, give it a radio, or have it reload its config |
| `patcc install [--with-pat] [--boot] [-a ADDRESS]` | Start the service at login |
| `patcc uninstall` | No longer start the service at login |
| `patcc version` | Print the version |

`patcc help COMMAND` shows how to use a command, and `patcc COMMAND --help` its options too. All but `http`,
`install`, `uninstall`, `version` and `help` talk to the running service, but `models` and `ports` work
without it too. They take `--addr ADDRESS` if the service is not at the usual address, and `--json`. The exit
status is 0 for done, 1 for could not, and 2 for a wrong command line.

## Environment variables

For Pat's address and program, Hamlib's folder, the first port and starting Pat, the page has settings too. A
variable goes before the setting. A service started by `patcc install` does not see the variables of your
terminal.

| Variable | Meaning | If not set |
| --- | --- | --- |
| `PATCC_ADDR` | Address of patcc's page, for `patcc http` and for the commands that talk to it | `127.0.0.1:8090` |
| `PATCC_PAT_ADDR` | Pat's address | `http://localhost:8080` |
| `PATCC_PAT_BIN` | The `pat` program to start | the `pat` on the PATH |
| `PATCC_WITH_PAT` | `true` starts Pat together with patcc | `false` |
| `PATCC_HAMLIB_DIR` | The folder with `rigctl` and `rigctld` | wherever `rigctld` is found |
| `PATCC_FIRST_PORT` | Where the search for a free `rigctld` port begins | `4532` |
| `PATCC_CONFIG_DIR` | Folder of the stored radios and settings | `patcc` in the system's folder for settings |
| `PATCC_STATE_DIR` | Folder of the log and the list of running programs | `patcc` in the system's folder for such files |

## Good to know

- **The page has no password.** At first it can be opened only on the machine patcc runs on. With
  `patcc http -a 0.0.0.0:8090` anyone who can reach the machine can start programs and key radios, so do this
  only on a network you trust.
- The page answers only when it is opened by IP address, as `localhost`, or by the machine's own name, also
  with `.local`. By any other name it is refused.
- patcc starts Pat only when Pat's address is `localhost` or a loopback address such as `127.0.0.1`. Pat's own
  page can then be opened only on that machine. To open it from other devices, start Pat yourself.
- patcc never stops a Pat it did not start. The Pat it did start is stopped when patcc exits.
- While Pat has a Winlink session, patcc asks before it does anything that would disturb it, and Pat is not
  reloaded until you press **Apply to Pat** after the session.
- Pat does not answer for a moment while it reloads. A radio that becomes ready in that moment stays "not in
  Pat"; press **Add to Pat**.
- Rigs in Pat that patcc did not create are listed and never changed.
- Only one patcc can run with the same config or state folder. A second one ends with a message.
- If another program takes a radio's port, the page shows the conflict. patcc does not choose another port by
  itself: free the port, or give the radio a new one. A modem that keys through the old address needs the new
  one too.
- RTS and DTR are held off when `rigctld` starts, except a line you chose for keying, so that starting it
  should not key the radio. "Leave RTS and DTR as Hamlib sets them" turns that off.
- "Extra arguments" go to `rigctld` as they are, but may not set what patcc sets itself: the model, the serial
  port, the speed, the TCP port and the keying.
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
**Bootstrap 3** (`MIT`), and its Glyphicons font (`MIT`). Pat's notice is in
[`internal/web/static/PAT-LICENSE`](internal/web/static/PAT-LICENSE). The program also contains
**[pflag](https://github.com/spf13/pflag)** (`BSD-3-Clause`). **Hamlib** (`GPLv2+` / `LGPLv2.1+`) and **Pat**
itself are not included: you install them yourself, and patcc runs them as separate programs.

<p align="center"><br><b>73 de AC8L</b></p>
