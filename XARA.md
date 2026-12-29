# XARA

How to bind the XARA modem to a radio, how Pat comes to use it, and what patcc does with it while it runs. The
[README](README.md) has the rest about patcc.

## What XARA is

XARA is a software modem that speaks VARA's protocol. The program is XaraNext 1.3, which builds on xara by x0rro,
under the MIT License. It runs on macOS and Linux; it has no Windows version. It reads the radio's receive audio
from one sound device, writes its transmit audio to another, and keys the radio through the radio's `rigctld`.

patcc starts XARA when Pat connects, passes the traffic between the two unchanged, and stops XARA when Pat is
done. You do not start XARA yourself.

**Pat has no entry named XARA.** To Pat, XARA is a VARA modem, so it is set up in Pat under **VARA HF** or
**VARA FM**. Wherever this page says one of these two, it means Pat's entry of that name.

## Bindings

A binding is XARA set up for one radio, for VARA HF or for VARA FM: which radio, which sound devices, and a few
options. A radio can have one binding for each of the two.

On patcc's page, under **Modem to Radio Bindings**, press **Add a binding** and fill in the form:

| Field | What it is |
| --- | --- |
| Modem | "XARA, for VARA HF" or "XARA, for VARA FM" |
| Radio | One of patcc's radios that has no binding of that mode yet |
| Receive audio | The sound device that hears the radio |
| Transmit audio | The sound device that feeds the radio |
| TX drive | XARA's transmit level in dB; see [The drive, and the QMX](#the-drive-and-the-qmx) |
| FM width | For VARA FM only: narrow or wide, wide at first. Both stations of a link use the same width |
| I have a registered copy of VARA | See [Registered speeds](#registered-speeds) |
| Extra options | More arguments for `xara` |

On the command line the same is done with `patcc audio`, which lists the sound devices with their ids, and then:

```
patcc bind RADIO --mode hf|fm --capture ID --playback ID
```

`patcc help bind` names the other options. The same command changes a binding that the radio has already.
`patcc unbind RADIO --mode hf|fm` removes one; Pat's entry stays as it is. When that was the last binding of its
mode and the entry still points at patcc, the log says so: enter another modem's address there on Pat's Configure
page.

The callsign and the VARA HF bandwidth are Pat's, so they are not set in patcc. A Pat with no bandwidth gets
2300.

**Which radios.** Only radios that patcc runs itself. A radio with a **Default VFO** of A or B cannot be bound,
and a bound radio cannot be given one, because XARA cannot key through a `rigctld` in VFO mode. A binding takes
the address of the radio's `rigctld` at each start, so it needs no change when the radio moves to another port.
Renaming a radio keeps its bindings, and removing a radio removes them. A radio that is no longer in Pat as a rig
of patcc keeps its bindings, and their rows say why they cannot be used.

**The sound devices** are those that `xara` finds at that moment. A binding stores a device by its id. A stored
device that is not there now shows as "not present" in the form, and the binding stays as it is. On a Mac the id
of a USB sound card changes when the radio is plugged into another USB port: choose the device again with
**Edit**.

**Extra options** go to `xara` after patcc's own. Those that would change what patcc itself sets are refused: the
call, the mode and its width, the audio, the keying, the addresses and ports, XARA's page and its controls, the
state folder and config file, the waveform and the keying folders, the drive and `--registered`.

## Choosing a binding for Pat

A binding does nothing until Pat points at it. Each of Pat's two entries holds an address and a rig. The address
says which modem Pat gets, and the rig says which radio. There are two ways to set them.

**In patcc.** Above the list of bindings there is a line for Pat's VARA HF and one for Pat's VARA FM, each shown
once a binding of that mode exists. Choose "XARA on" and the radio, or "No radio", and press **Set in Pat**. On
the command line:

```
patcc use hf RADIO
patcc use fm RADIO
patcc use hf none
```

This writes the two values into that entry of Pat's config and nothing else: for XARA the address
`127.0.0.1:8400` for VARA HF or `127.0.0.1:8500` for VARA FM, and the radio's name as the rig. "No radio" writes
an empty rig and leaves the address. The radio has to be in Pat as a rig. While Pat has a Winlink session, Pat
reads the change only after **Apply to Pat**, or `patcc pat apply`.

**In Pat.** On Pat's Configure page, under **VARA HF**, enter `127.0.0.1:8400` as **Modem Address** and choose the
radio as **Rig**. Under **VARA FM** the address is `127.0.0.1:8500`. If you gave patcc other addresses, enter
those. Then restart Pat as that page offers. Until then Pat tunes the rig it had before, while patcc, which reads
Pat's saved config, would start XARA for the new one.

The line in patcc shows what Pat's saved config holds now, and says when that is not one of patcc's bindings. If
**PTT Control** is ticked for the entry, Pat keys the radio as well as XARA, which does no harm.

### Where patcc listens

| For | Address | Setting | Variable |
| --- | --- | --- | --- |
| Pat's VARA HF | `127.0.0.1:8400`, and 8401 for data | XARA's VARA HF address, `--xara-hf-addr` | `PATCC_XARA_HF_ADDR` |
| Pat's VARA FM | `127.0.0.1:8500`, and 8501 for data | XARA's VARA FM address, `--xara-fm-addr` | `PATCC_XARA_FM_ADDR` |

patcc listens at an address only while there is a binding of its mode. If another program has the port, the page
says so in red and patcc tries again every few seconds; it never takes another port by itself.

Neither address may use port 8300. A Pat with default settings points VARA HF, VARA FM and Pactor PTB all to
`localhost:8300`, so patcc could not tell which of them a connection is for. For the same reason, only one entry
of Pat may point at one of patcc's addresses.

A running XARA has ports of its own, for commands, data and its page: the first free ones from 8320 upward, the
setting "First port number for modems".

### When Pat connects

patcc reads Pat's config, finds the binding that belongs to the entry's rig, checks that the radio is on and that
its `rigctld` answers, starts XARA and passes the connection on to it. If one of these fails, the connect fails
in Pat, and the reason is in the log and in a row of the bindings.

**One radio serves one modem at a time.** A radio that is bound for both VARA HF and VARA FM serves whichever Pat
connects to first. A connect for the other is refused, with that reason, until the first has stopped. Two radios
can run their modems at once.

### When XARA stops

- 15 seconds after Pat's last connection closed.
- Pat may keep its connection after a session. So after 5 minutes without a session patcc closes it, and Pat
  connects again at its next connect. It does not do so during a session, or while Pat listens for calls.
- When you press **Stop** in the row, or run `patcc modem RADIO stop`. During a session it asks first.
- When you switch off, restart, edit, move or remove the radio, or change or remove the binding. patcc asks
  first while its XARA runs.
- When patcc stops.

After XARA has ended for any reason, patcc tells the radio to stop transmitting. If the radio cannot be reached at
that moment, patcc tells it as soon as it answers, also after patcc was started again. A radio that cannot be
reached cannot be unkeyed by software: its own time-out timer is the last guard. An XARA that ends by itself is
not started again until Pat's next connect; its row shows its last lines.

While XARA runs, its row links to XARA's own page, with the waterfall and the levels. That page is served like
patcc's own and can only be looked at. The arrow opens the row: there, as with `patcc modem RADIO`, are the exact
command of the last start and what XARA printed.

## The drive, and the QMX

**TX drive** is XARA's transmit level in dB. Blank gives XARA no drive option, and it uses its own, -5 dB. A
value is a number such as -10, 4 or 2.5, at most 0.

One family of radios may be driven above 0: the QRP Labs QMX and QMX+ (Hamlib model 2057), whose USB sound card
has no level control of its own. For them a new binding starts at 4 and may go up to 12. Above 0 the loudest
peaks are clipped, so patcc allows it for no other radio: a linear transmitter must not be overdriven.

A drive above 0 also needs a `xara` that knows `--drive-max-db`, which XARA as released does not. The option is a
change to XARA that comes from [Link705](https://github.com/AC8L/Link705). With a `xara` without it a new binding
starts with a blank drive, and a drive above 0 is refused.

## Registered speeds

XARA starts with its speeds for an unregistered copy. If you have a registered copy of VARA, tick **I have a
registered copy of VARA**, or give `patcc bind` `--registered`: patcc then starts XARA with `--registered`, for
the higher speeds. `--registered=false` takes it away again.

## The microphone on a Mac

XARA reads the radio's receive audio as a microphone. macOS asks once whether a program may use the microphone,
and until that is allowed XARA hears nothing, and a connect fails or times out. Which program the question names
depends on how patcc was started: from a terminal it is the terminal program. The answer can be changed in System
Settings, under Privacy & Security, Microphone.

## Linux: ALSA

On Linux patcc starts XARA with `--audio alsa`. The `xara` that you use has to be built with ALSA, and the system
needs the ALSA library, libasound (the package `libasound2` on Debian and Raspberry Pi OS, `libasound2t64` in
their newer releases). If XARA cannot start for want of it, the section or the row shows what the system said.

## Using another xara program

A patcc for Linux or macOS carries XARA; see [What patcc carries](#what-patcc-carries). One for Windows, or one
built with `--without-xara` or with `go build`, carries none. On macOS and Linux you can use a `xara` program of
your own, in place of the carried one or where there is none. Link705 keeps XARA's source and the drive change in
its folder [`third_party/xara`](https://github.com/AC8L/Link705/tree/main/third_party/xara) and builds them with its
[`scripts/build-xara.sh`](https://github.com/AC8L/Link705/blob/main/scripts/build-xara.sh); the README in that
folder names where XARA itself is maintained.

patcc takes the first of these that there is:

1. The program named by the variable `PATCC_XARA_BIN`.
2. The setting "The `xara` program", under **Patcc Settings**, or `patcc settings --xara-bin PATH`.
3. The `xara` that patcc carries.
4. The `xara` on the PATH.

patcc starts it with the options of XARA 1.3.0, and asks it for its version and whether it knows
`--drive-max-db`. It asks only while there is a binding, or when you open the form of one or list the sound
devices; before that the page shows where the program is, without a version. When it finds none that it can use,
the section says why in place of **Add a binding**. To go back, blank the setting, as with `--xara-bin ""`.

## What patcc carries

A patcc for Linux or macOS carries XARA: XaraNext 1.3.0, which builds on xara by x0rro, under the MIT License,
with one change. The change adds the option `--drive-max-db`, which a drive above 0 needs; see
[The drive, and the QMX](#the-drive-and-the-qmx).

XARA's source, the archive of the Rust crates that it needs and the change are the files of
[AC8L/Link705](https://github.com/AC8L/Link705) at commit `ff600e4fe8da1a9debefa78a020262657ab0570c`, each pinned by
its SHA-256.

It is carried for Linux on x86-64 and on 64-bit Arm, for the 32-bit Raspberry Pi down to the first Pi, and for
Macs with Apple silicon and with an Intel processor. There is none for Windows, as XARA has no Windows version. Only
the program `xara` is carried, not `xara-monitor` and `xara-keygen`.

On Linux it uses ALSA, and needs the system's library, libasound: the package `libasound2`, or `libasound2t64` on
newer systems such as Debian 13 and Ubuntu 24.04.

`patcc components` names XARA and what is inside it, the Rust crates and Rust's standard library, each with its
licence.

## How the carried XARA is built

It is built with Rust 1.99.1, the version that XARA names for itself. The build fetches that Rust, checks it
against a pinned SHA-256 and unpacks it in its work folder. It installs nothing, and uses no Rust that is on the
machine. The change is applied to the source, and the program is built without the network, from the crates in the
archive, with the features `alsa` and `registered` on Linux and `registered` on macOS.

- For the two 64-bit Linux systems it is built in Debian 11 and linked against that system's libasound.
- For the 32-bit Raspberry Pi it is built on 64-bit Arm, for the first Pi's processor (ARMv6), and linked against
  the libasound of Raspberry Pi OS 11.
- On all three it needs no glibc newer than 2.31, and loads only libasound, libgcc_s and glibc's own libraries.
- On macOS it is built for macOS 12 and later, for both processors on a Mac with Apple silicon.

The build service runs XARA's own tests when it builds XARA for Linux on x86-64, for the 64-bit Raspberry Pi and for
Macs with Apple silicon. It does not run them for the 32-bit Raspberry Pi and the Intel Mac, and `./make.bash` does
not run them at all: they open TCP ports and start XARA's programs. Some of them measure time, and on a busy build
machine one fails now and then. Tests that fail are therefore run once more; the build log keeps the first run and
names what failed, and the build stops when they fail a second time. One test is left out on Macs with Apple silicon,
`a_closed_or_silent_control_page_is_reported_gone`: it wants two keepalives of XARA's page within six seconds, and on
GitHub's machines of that kind it got one, in two runs of three. It runs on the two Linux machines.

A built patcc is checked with `patcc carried-check`, which asks the carried XARA for its version and its help. The
help has to name `--drive-max-db`, which shows that the change is in it. The check starts no modem and lists no sound
devices.

`./make.bash --without-xara` builds a patcc without XARA; see
[Hamlib and Pat](HAMLIB_AND_PAT.md#building-patcc-with-or-without-them).
