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
- Start one `rigctld` per radio on its own local port, taking the next free port when one is busy, restart
  it if it stops, and stop it when the radio is unplugged or patcc exits.
- Add each radio to Pat as a rig through Pat's own HTTP API, without touching anything else in Pat's
  config.
- Run by itself next to a Pat that is already running, or start Pat together with itself.
- Stay small enough for a Raspberry Pi Zero 2 W: one program with nothing else to install but Hamlib.

Planned commands include `patcc http` (run the service, as `pat http` runs Pat), `patcc status`,
`patcc models`, `patcc ports`, `patcc add`, `patcc remove`, `patcc on`, `patcc off` and `patcc pat`.

## Not in the first version

- Modems (VARA, XARA, ARDOP) and their sound cards.
- Radios behind a TCI server.
- A menu entry inside Pat, which would need a change in Pat.
- Passwords or encryption. patcc and every `rigctld` it starts listen on this machine only by default. On a
  Raspberry Pi with no screen the page can be opened to the local network, as Pat's can, on a network you trust.

## Requirements (planned)

- macOS, or Linux. Linux includes Raspberry Pi OS on a Raspberry Pi, down to the Pi Zero 2 W. Windows builds are
  planned but untested.
- [Hamlib](https://hamlib.github.io/) installed, for `rigctl` and `rigctld`. patcc does not bundle it.
- Pat, for the rig to be added to.

## Licence

MIT. See [LICENSE](LICENSE).
