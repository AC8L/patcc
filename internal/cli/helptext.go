package cli

// more is what "patcc help COMMAND" tells of a command after its one line.
// Its lines fit a terminal of 80 columns.
var more = map[string]string{
	"help": `Without a command it lists the commands. With one, it tells what that
command does.`,

	"version": `Prints the version of this patcc program. It does not ask the service.`,

	"http": `Runs the service until it is stopped: with Ctrl-C in its terminal, with
"patcc stop", or with "Stop patcc" in the page's Action menu. The page and
every other command only talk to this one. When it stops, it stops every
rigctld that it started, the modems that it runs, and the Pat that it
started.

-a ADDRESS, or the variable PATCC_ADDR, is where the page is served:
127.0.0.1:8090 if neither is given. On 127.0.0.1 only this machine can open
the page. The page has no password, so give another address only on a network
that you trust.

--with-pat starts Pat too, for this run. Without it PATCC_WITH_PAT counts if
it is set, to true or false, and after that the setting "Start Pat with
patcc". A Pat that already answers is left as it is, and no second one is
started.

--env NAME=VALUE sets a PATCC_ variable for this run, and may be given more
than once. It is for where there is no other way to give one.

--no-window is for Windows, for a start at login: patcc starts itself again
without a console window, and the first one ends. What it then prints goes to
output.log in the state folder, which is written anew each time. Stop it with
"patcc stop" or on the page.

Only one patcc can run with the same config or state folder.`,

	"install": `Makes "patcc http" start by itself when you log in: with launchd on macOS,
with systemd on Linux, and with an entry in the registry on Windows. On macOS
and Linux it also starts the service now. --no-start leaves that out, and a
patcc that runs goes on as it is; on Windows it is always so.

On Linux, --boot starts it when the machine starts, before anyone logs in, as
on a Raspberry Pi with no screen: it turns lingering on for your user.
--boot=false turns lingering off again, for everything that runs as you.
Without either, lingering stays as it is. On macOS and Windows a start before
the login is not offered: there --boot says so, and sets up the start at
login. So it does in an AppImage, and one that runs unpacked cannot be set up
at all.

--with-pat and -a ADDRESS are for the service, as with "patcc http". The
service does not see the PATCC_ variables of this terminal: use the settings
instead, or give each one with --env NAME=VALUE, which takes PATH too, except
on Windows.

--user NAME is for an administrator who acts for another user. On Linux it
goes with --boot alone, and that user must have run "patcc install" before.
Lingering starts a user's services, so "sudo patcc install --boot --user NAME"
for a user who is not logged in starts patcc for that user at once. On Windows
that user has to be logged in. On macOS it is not offered.

--show says what is set up, and changes nothing.

Run --no-start, --boot=false and --show as yourself, without sudo: they are
for the user who runs them, and are refused to root.

Run it from where the program is to stay; a program in a temporary folder is
refused. "patcc uninstall" undoes it.`,

	"uninstall": `Undoes "patcc install": the service no longer starts by itself. On macOS and
Linux it is also stopped now. --no-stop leaves that out, and a patcc that runs
goes on until it is stopped; on Windows it is always so. Run it as yourself,
without sudo: root is refused --no-stop. The radios and the settings stay, and
on Linux so does lingering, if it is on.

--user NAME is for an administrator who acts for another user, on Windows. On
Linux that user runs "patcc uninstall"; on macOS it is not offered.`,

	"stop": `Stops the running service, as Ctrl-C in its terminal does: it stops every
rigctld that it started and the Pat that it started, and the page no longer
answers. It asks first; --yes answers in advance. A modem that patcc runs is
stopped too, and the question names it and the session it is in.

Before it stops, the service writes to its log how to start it again: the
program with its arguments and the PATCC_ variables it was started with. This
command prints the same line. A patcc that is set up to start with the
computer stays stopped until the next login, with a start at boot until the
computer starts again, or until it is started by hand.`,

	"status": `Shows which Hamlib is in use, or each carried one while those are in use,
where Pat is and whether it answers, and a line for each radio: its model, its
serial port, the address of its rigctld, whether it is ready, whether it is a
rig in Pat, and its frequency.

With a binding of a modem it shows after that what Pat's VARA HF and VARA FM
point at, and a line for each binding: the modem, the mode, the radio, the
sound devices, the drive and the modem's state.`,

	"models": `Lists the radio models of the Hamlib in use with their numbers; with TEXT,
those whose maker or name contains it. "patcc add --model" takes the number,
or text from the name. It works without the service too; a patcc that uses the
Hamlib it carries then needs it unpacked already, as after one run of
"patcc http".`,

	"components": `Names the third-party programs that are inside this patcc: the version of
each, what it was built from, its licence and where its source is, what is
part of it, and the folder they are unpacked into. It works without the
service and unpacks nothing. --json prints the list as JSON.

A patcc built with "go build" carries none.`,

	"ports": `Lists the serial ports of this machine by name. It opens none of them. It
works without the service too.`,

	"add": `Sets up a radio under NAME and starts a rigctld for it. When the radio
answers, patcc adds it to Pat as a rig of that name.

--model is Hamlib's number of the radio, or text from its name; "patcc
models" lists them. --port is the serial port; "patcc ports" lists them.
Hamlib's Dummy, model 1, needs no port and is good for a first look.

--speed is the serial speed; 0, the usual, is the model's own. --keying says
how the radio is keyed: by CAT command (cat), by the RTS or the DTR line, or
not at all (none). --tcp-port is the port of the radio's rigctld; without it
patcc takes the first free one from the first port upward. The radio then
keeps its port.

RTS and DTR are held off when rigctld starts, except a line chosen for
keying. --leave-lines leaves them as Hamlib sets them; a model with hardware
handshake needs this. --extra gives more arguments to rigctld; those that
would change what patcc itself sets are refused.

--vfo A or --vfo B is the VFO that Pat is to use, as "Default VFO" of a rig
in Pat; patcc writes it to the rig and starts rigctld in VFO mode, which Pat
needs for it. Without --vfo, Pat uses the VFO the radio is on. In "patcc
edit", --vfo "" goes back to that.

Example: patcc add IC7300 --model 3073 --port /dev/ttyUSB0`,

	"edit": `Changes what is given and leaves the rest as it is, with the options of
"patcc add". --rename gives the radio a new name, in Pat too. The radio's
rigctld is then started again.

It asks first while Pat has a Winlink session, or does not say whether it has
one; --yes answers in advance. It asks too while the radio's modem runs, and
stops that modem.`,

	"remove": `Stops the radio's rigctld, forgets the radio and takes its rig out of Pat.
It always asks first; --yes answers in advance. A modem that runs on the radio
is stopped, and the radio's bindings are removed with it.`,

	"on": `Starts the radio's rigctld again after "patcc off", and keeps it running.`,

	"off": `Stops the radio's rigctld and leaves it stopped, also when patcc starts the
next time. The radio stays set up, and its rig stays in Pat. "patcc on"
starts it again.

It asks first while Pat has a Winlink session, or does not say whether it has
one; --yes answers in advance. It asks too while the radio's modem runs, and
stops that modem.`,

	"restart": `Stops the radio's rigctld and starts it again with the same values, as after
a change at the radio itself.

It asks first while Pat has a Winlink session, or does not say whether it has
one; --yes answers in advance. It asks too while the radio's modem runs, and
stops that modem.`,

	"move": `Gives the radio's rigctld another TCP port, and its rig in Pat the new
address. --to PORT names the port; without it patcc takes the next free one.

patcc never moves a radio by itself. This is the way out when another program
has taken the radio's port and cannot give it up. A modem that you set up
yourself and that keys through the old address has to be given the new one too.

It asks first while Pat has a Winlink session, or does not say whether it has
one; --yes answers in advance. It asks too while the radio's modem runs, and
stops that modem.`,

	"output": `Shows the last lines that the radio's rigctld printed. Look here first when a
radio does not start or does not answer.`,

	"log": `Shows what patcc did since it started, the oldest line first; with NAME, only
what concerns that radio. -n N shows the newest N lines only.

Earlier runs are in the file patcc.log in patcc's state folder.`,

	"pat": `Without a word after it, it shows where Pat is, whether it answers, whether
patcc started it, and whether it has a Winlink session, then each radio as a
rig in Pat, and with a binding of a modem what Pat's VARA HF and VARA FM point
at.

  start     starts Pat, if none answers at Pat's address
  stop      stops the Pat that patcc started; patcc stops no other Pat. It
            asks first while Pat has a Winlink session; --yes answers
  add NAME  gives Pat the radio NAME as a rig, as when Pat was not running
            when the radio first answered
  apply     has Pat read its config again, for changes that waited for the
            end of a session`,

	"settings": `Without options it shows the settings as they are in force. A variable of
the running service, or its option --with-pat, goes before a setting: the
line then shows that value, says where it comes from, and gives the stored
setting after it.

--xara-bin is the program that patcc starts as XARA. --xara-hf-addr and
--xara-fm-addr are where patcc listens for Pat's VARA HF and VARA FM; each
takes its port and the next. --first-modem-port is where the search for the
ports of a running modem begins.

With options it changes those settings and leaves the others. A blank value,
as in --pat-bin "", --first-port 0 and --first-modem-port 0 go back to the
usual, and --with-pat=false no longer starts Pat. For the pat program,
Hamlib's folder and the xara program the usual is what patcc carries, and else
the pat on the PATH, wherever rigctld is found and the xara on the PATH.

While a Pat that patcc started is running, a new address or program for Pat
is used only when Pat is started the next time. A new folder for Hamlib is
used after "patcc hamlib rescan", and a new first port for the next radio
that is added.`,

	"hamlib": `"patcc hamlib rescan" looks for Hamlib's rigctl and rigctld again and reads
the list of radio models: in the folder of PATCC_HAMLIB_DIR, or of the
setting; without one, in the Hamlib that patcc carries, and else wherever
rigctld is found. Use it after installing Hamlib or changing its folder.

A rigctld that runs goes on running. Radios that waited for Hamlib are
started.`,

	"audio": `Lists the sound devices that xara finds: those to receive from and those to
transmit to, each with its id and its name. The id is what "patcc bind" takes
as --capture and --playback; it is shown quoted, to be copied as it is.`,

	"bind": `Binds XARA to a radio for Pat's VARA HF (--mode hf) or VARA FM (--mode fm).
patcc then starts XARA when Pat connects and stops it when Pat is done. When
the radio has that binding already, what is given is changed and the rest
stays.

A new binding needs --capture and --playback, the ids from "patcc audio". In a
change, --drive "" and --extra "" clear the value. --drive is the transmit
drive in dB; --fm-width is for --mode fm only. --extra gives more arguments to
xara; those that would change what patcc itself sets are refused. A radio with
a Default VFO cannot be bound.

Binding does not set Pat: "patcc use" does. It asks first before it changes
the binding of a modem that runs, which it stops; --yes answers in advance.

Example: patcc bind IC7300 --mode hf --capture ID --playback ID`,

	"unbind": `Removes the radio's binding of XARA for VARA HF (--mode hf) or VARA FM
(--mode fm), and stops XARA if it runs for it. It always asks first; --yes
answers in advance. The radio stays set up, and Pat's entry stays as it is.`,

	"modem": `Shows each binding of the radio: the mode, the modem's state, a session and
who it is with, the address of XARA's page while XARA runs, the command line
and the last lines that XARA printed. Look here first when XARA does not
start.

"patcc modem RADIO stop" stops the modem that runs for the radio and closes
Pat's connections to it. It asks first during a session; --yes answers in
advance.`,

	"use": `Chooses the radio that Pat uses for VARA HF (hf) or VARA FM (fm).

Pat has no entry named XARA: XARA speaks VARA's protocol, so in Pat the radio
is chosen under VARA HF or VARA FM, and this command sets exactly that: the
address of the entry to where patcc listens for XARA, and its rig to the
radio. The radio needs a binding of that mode, from "patcc bind".

With none in place of a radio, the entry gets no rig and keeps its address.
While Pat has a Winlink session it is reloaded later, with "patcc pat
apply".`,
}
