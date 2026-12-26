# Notes for Claude Code sessions

patcc ("Pat command and control") is a companion for [Pat](https://github.com/la5nta/pat), the Winlink
client. It sets up and runs Hamlib's `rigctld` for each radio and adds it to Pat as a rig. Start with
`README.md`.

**Status (2026-12-25): design stage, no code.** Do not start building before the owner has approved the
design. Commit and push only when the owner asks.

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
- Platforms: macOS, and Linux including Raspberry Pi OS down to the Pi Zero 2 W. Windows is untested.
