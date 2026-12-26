# patcc

**Pat command and control**: a companion for [Pat](https://github.com/la5nta/pat), the Winlink client, that sets up and runs Hamlib's `rigctld` for your radios.

> **Status: design stage.** There is nothing to install or run yet. What follows is what is planned.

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

## What the first version is planned to do

- A web page in Pat's look, and a command line that can do everything the page can.
- Choose a radio model from the list of the installed Hamlib, a serial port, the speed and how the radio
  is keyed.
- Start one `rigctld` per radio on its own local port, restart it if it stops, and stop it when the radio
  is unplugged or patcc exits. The port is the next free one when the radio is set up and then stays the
  same. If something else takes it, the page shows the conflict and lets you choose another port.
- Add each radio to Pat as a rig through Pat's own HTTP API, without touching anything else in Pat's
  config.
- Run by itself next to a Pat that is already running, or start Pat together with itself.
- Keep a log of everything it does. patcc changes no setting by itself.
- Stay small enough for a Raspberry Pi Zero 2 W: one program with nothing else to install but Hamlib.

Planned commands include `patcc http` (run the service, as `pat http` runs Pat), `patcc status`,
`patcc models`, `patcc ports`, `patcc add`, `patcc remove`, `patcc on`, `patcc off` and `patcc pat`.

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

## Requirements (planned)

- macOS, Linux or Windows. Linux includes Raspberry Pi OS on a Raspberry Pi, down to the Pi Zero 2 W.
- On Windows the automated tests are planned to run as they do on macOS and Linux, but patcc has not yet
  been tried there with a real radio, and starting it at login is set up by hand in the first version.
- [Hamlib](https://hamlib.github.io/) installed, for `rigctl` and `rigctld`. patcc does not bundle it.
- Pat, for the rig to be added to.

## License

Copyright © 2026 Sardar Azari. Licensed under the [MIT License](LICENSE).

### Third-Party Components

Nothing is bundled yet. The page of the first version is planned to use a copy of the stylesheet of
**[Pat](https://github.com/la5nta/pat)** (`MIT`), which contains **Bootstrap 3** (`MIT`) and its Glyphicons
font. **Hamlib** (`GPLv2+` / `LGPLv2.1+`) and **Pat** itself are not included: you install them yourself,
and patcc runs them as separate programs.

<p align="center"><br><b>73 de AC8L</b></p>
