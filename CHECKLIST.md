# Checklist with a real radio

What the automated tests cannot show: that patcc works with a real radio, on a real machine, next to a real
Pat. Go through it on a Mac and on a Raspberry Pi Zero 2 W, and with a Windows machine if there is one. Each
step says what to do and, after **See:**, what should happen. Note the version (`patcc version`), the system,
the Hamlib version and the radio, and everything that differs.

**Before you start**

- Connect the radio to a dummy load and set it to its lowest power. Some steps key it.
- Have a power meter, or a clear view of the radio's TX light.
- Keep the power switch in reach. If the radio transmits when it should not, switch it off first and look for
  the reason afterwards.
- Make a copy of Pat's `config.json`.
- If other programs on the machine already use TCP ports near 4532, set another **First port number** under
  **Patcc Settings** on the page before you add a radio.

`patcc` below stands for the program you built. NAME is the name you give the radio.

## 1. Start

1. Build with `go build`, or copy a built program to the machine. For a Raspberry Pi, build on another machine
   with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build` for a 64-bit system, or with
   `CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build` for a 32-bit one.
   **See:** `patcc version` prints a version on the machine itself.
2. Start Pat as usual, then run `patcc http` in a terminal.
   **See:** it prints the address of its page. The page at <http://127.0.0.1:8090/> shows the Hamlib version and
   its folder, and "running (not started by patcc)" for Pat. The rigs already in Pat are listed under **Other
   rigs in Pat**.
3. Run `patcc http` a second time in another terminal.
   **See:** it ends at once and says that patcc is already running with the same folder. No second `rigctld` or Pat is started, and
   the first patcc goes on.

## 2. Add the radio

1. Press **Add a radio**. Choose the serial port and the model, give a name, choose the keying, and press
   **Save and start**.
   **See:** the row shows the radio's frequency within a few seconds, and "in Pat". The radio does not transmit.
2. With a radio whose model uses hardware handshake, as several Yaesu and Kenwood models do, step 1 ends
   differently.
   **See:** the row says "not answering", and that Hamlib refused to hold RTS and DTR off. Tick **Leave RTS and
   DTR as Hamlib sets them** with **Edit** and save, and watch the TX light: the radio starts, and the frequency
   appears.
3. Turn the radio's dial.
   **See:** the frequency on the page follows within a few seconds.
4. Follow the link in the row to Pat's Configure page and choose the rig for a transport, such as VARA HF. Save.
   **See:** the rig is in the list under the name you gave it.
5. In Pat's connect dialog choose that transport, enter a frequency and tune the radio.
   **See:** the radio changes to that frequency.
6. Give the modem the address shown in the row (`127.0.0.1` and the port) for keying, or tick **PTT control**
   for the transport in Pat. Key the radio from the modem, for example with its tune function.
   **See:** the radio transmits while the modem keys, and stops when the modem stops.
7. Add two of Hamlib's Dummy radios right after each other:
   `patcc add Test1 --model 1 && patcc add Test2 --model 1`.
   **See:** both are in Pat within a few seconds, without pressing anything. Remove both again, one directly after
   the other, with `patcc remove`, which asks first: both rigs are gone from Pat.

## 3. Starting and stopping does not key the radio

Watch the meter or the TX light all the time. Choose the keying with **Edit** and save, then use the switch in the
row to switch the radio off and on, and **Restart** to start `rigctld` again. Do this three times for each line
of the table. Skip a keying that your radio or interface does not have.

| Keying | Leave RTS and DTR as Hamlib sets them | See |
| --- | --- | --- |
| By CAT command | not ticked | The radio never transmits, not even for a moment |
| RTS line | not ticked | The same |
| DTR line | not ticked | The same |
| The one you use | ticked | Note what happens. Here Hamlib decides about the lines, and a radio keyed by RTS or DTR may transmit |

Leave the radio with the settings that you use, and with the box not ticked unless your interface needs it.

## 4. Unplugging, port conflicts, switching off

1. Unplug the radio's USB cable while it receives, and plug it in again.
   **See:** the row says "radio unplugged" within a few seconds. After plugging in, the frequency comes back by
   itself. If the serial port has another name now, the row stays at "radio unplugged" until you choose the new
   port with **Edit**.
2. Switch the radio off on the page.
   **See:** the row says "off", its `rigctld` is gone, and another program can open the serial port. Switch it
   on again: the frequency comes back.
3. Switch the radio off and hold its port with another program, with the radio's port number for 4532:
   `python3 -m http.server 4532 --bind 127.0.0.1`. Switch the radio on.
   **See:** the row shows in red that the port is in use. patcc does not choose another port.
4. End that program with Ctrl-C.
   **See:** `rigctld` starts within a few seconds, and the row shows the frequency.
5. Make the conflict again. This time press **Use the next free port**, or **Change port** and enter one.
   **See:** the radio starts on the new port, the rig in Pat has the new address, and the page reminds you to
   change the address in the modem. Change it there, and key the radio once more from the modem.

6. Set up a second radio of Hamlib's Dummy model for this step, named "Try". In Pat's Configure page, give
   the rig "Try" another port, or a VFO, and save.
   **See:** within a few seconds the row of "Try" says "not in Pat" with the reason in red, the rig "Try"
   is listed under "Other rigs in Pat", and the log has one line about it. The radio keeps its port and
   its frequency, and there is no **Add to Pat** button. Remove the radio "Try".
   **See:** the rig "Try" is still in Pat, unchanged. Remove it there.

## 5. The command line and the log

1. Run `patcc status`.
   **See:** the same radios, states and frequencies as on the page, and Pat's other rigs.
2. Run `patcc log`, and `patcc log NAME`.
   **See:** one line for each thing done so far, with the time: starts, stops, the conflict, the changes in Pat.
3. Run `patcc settings`, then `patcc settings --first-port 4600`, and `patcc settings --first-port 0` to go back
   to the usual number. If you had set another first port, give that one instead of 0.
   **See:** each prints the settings, and only the first port changes. The page shows the same under
   **Patcc Settings** when you open them again.
4. Run `patcc hamlib rescan`.
   **See:** it prints Hamlib's version and folder, as at the top of the page. The radio goes on running.

## 6. During a Winlink session

1. Start a real session over the radio from Pat. While Pat is dialing or connected, press **Restart**, change
   something with **Edit**, use the switch, and run `patcc move NAME`. Answer No each time.
   **See:** each asks first and says that Pat is in a Winlink session. After No nothing has changed, and the
   session goes on.
2. If patcc started Pat (step 8.2), choose **Stop Pat** in the **Action** menu during a session and answer No.
   **See:** it asks first, and Pat goes on.
3. During a session, add a Dummy radio (`patcc add Test --model 1`).
   **See:** the rig is written to Pat, but Pat is not reloaded. After the session, press **Apply to Pat**: the
   notice goes away. Remove the Dummy radio again.

## 7. Stopping while the radio transmits

Key the radio from the modem and press Ctrl-C in the terminal of `patcc http`.
**See:** the radio stops transmitting. patcc ends within half a minute, and no `rigctld` that it started is left
(`ps ax | grep rigctld`). Start patcc again for the next steps.

## 8. Removing the radio, and starting Pat

1. Remove the radio on the page.
   **See:** it asks first and names the transports that will have no rig. Afterwards the rig is gone from Pat,
   and Pat's other rigs are as before. Compare Pat's `config.json` with your copy: except for this rig, and
   what you changed in Pat yourself, the settings are the same. Pat may have added settings with their defaults.
   Add the radio again for the next steps.
2. Stop Pat and patcc. Run `patcc http --with-pat`.
   **See:** Pat runs, and the page says "running, started by patcc". Ctrl-C ends both.
3. Start Pat yourself, then run `patcc http --with-pat`.
   **See:** patcc uses the Pat that runs and starts no second one. Ctrl-C ends patcc, and Pat goes on.

## 9. Starting at login

Put the program in a lasting place first. Stop the patcc in the terminal before you install the service, and
keep the radio switched on.

**macOS**

1. Run `patcc install`, log out and log in again.
   **See:** the page answers and the radio shows its frequency. patcc's messages are in
   `~/Library/Logs/patcc.log`.
2. Run `patcc install` a second time while the radio runs.
   **See:** the old patcc stops before the new one starts, and the radio comes back with a single `rigctld`. If
   the command fails and says that patcc may still be stopping, run it again after a minute.
3. Key the radio from the modem and stop the service: `launchctl bootout gui/$(id -u)/io.github.ac8l.patcc`.
   **See:** the radio stops transmitting, and no `rigctld` that patcc started is left. `patcc install` starts the
   service again.
4. Run `patcc uninstall`.
   **See:** patcc and its `rigctld` are gone, also after the next login.
5. Switch patcc on on the page. Then switch it off under System Settings > General > Login Items, and open
   **Patcc Settings** again.
   **See:** note what the page says. It reads `launchctl print-disabled`, and whether a switch in Login Items
   shows there is not known. Switch it on again in Login Items afterwards.
6. With patcc started by its agent, after a login, turn the switch off and run `patcc install` in a terminal.
   **See:** the agent is replaced and patcc is started.
7. Restart the Mac and log in.
   **See:** patcc runs, and the page shows "Now: at login".
8. Look at the box **Also with nobody logged in**.
   **See:** it is greyed, with its reason.
9. Set macOS to the dark appearance and open **Patcc Settings**.
   **See:** the block with the switch is readable. It was looked at in light colours only.

**Linux**

1. Run `patcc install`, then `systemd-analyze --user verify ~/.config/systemd/user/patcc.service`.
   **See:** no complaint about the file. `systemctl --user status patcc` says that it runs.
2. Run `patcc install` again while the radio runs, and then the restart command that its message gives.
   **See:** the message says that the running patcc goes on as before. After the restart the radio comes back
   with a single `rigctld`.
3. Key the radio from the modem and stop the service: `systemctl --user stop patcc`.
   **See:** the radio stops transmitting, and no `rigctld` that patcc started is left. Start it again with
   `systemctl --user start patcc`.
4. Log out and in again, and later run `patcc uninstall`.
   **See:** it runs after the login, and is gone after the uninstall.
5. Start `patcc http --env 'PATCC_TRY=a "b" 100% $HOME'` in a terminal, switch on on the page, and run
   `systemctl --user show -p Environment patcc.service`.
   **See:** the value of `PATCC_TRY` is unchanged.
6. On a system where polkit does not let a user turn lingering on, tick **Also with nobody logged in**.
   **See:** the page shows a command with `sudo`. After running it the page shows "at boot" by itself.
7. As another user NAME run `./patcc install --no-start -a 127.0.0.1:8091`, log that user out, and run
   `sudo ./patcc install --boot --user NAME`.
   **See:** patcc starts at once for NAME. Take it back afterwards: `patcc uninstall` as NAME, and
   `sudo loginctl disable-linger NAME`.

**The switch on the page, on macOS, Linux and Windows**

Here patcc runs from a terminal, and nothing is set up to start it. The steps above leave it otherwise, so first
run `patcc uninstall`, and stop a patcc that still runs. On Linux turn lingering off too, with
`loginctl disable-linger`, or with `sudo loginctl disable-linger` and your user name if the system refuses that.
`patcc install --show` must then say "Start with the computer: off", and nothing of lingering. Run `patcc http` in a
terminal.

1. Open **Patcc Settings** and turn on **Start patcc with the computer**.
   **See:** "Now: at login", and that it counts from the next login. No second patcc runs, and the log has the
   line "start with the computer: now at login, by the page".
2. Log out and in.
   **See:** patcc runs, the page answers and the radio shows its frequency.
3. Turn the switch off.
   **See:** "Now: off.", and patcc goes on.
4. Choose **Stop patcc** in the **Action** menu, and wait a minute.
   **See:** patcc stays away.
5. Log out and in again.
   **See:** no patcc runs.
6. Start patcc again, and work the switch and the box with the keyboard alone.
   **See:** both can be reached and pressed, and the keyboard is not lost after a press.

## 10. On a Raspberry Pi with no screen

1. Install Hamlib with `sudo apt install libhamlib-utils`. The user who runs patcc must be allowed to use the
   serial port, on most systems by being in the group `dialout`.
2. Run `patcc http -a 0.0.0.0:8090`.
   **See:** a warning in the terminal, and on the page, that the page is open to the network and has no
   password.
3. Open the page from another device by the machine's IP address, and by its name with `.local`.
   **See:** both work, and the buttons do too.
4. Ask for the page under a name that is not the machine's:
   `curl -H "Host: radio.example.org" http://127.0.0.1:8090/`.
   **See:** it is refused, with a message that says by which names the page can be opened.
5. Run Pat so that it listens on the network too, by starting it yourself with `pat http -a 0.0.0.0:8080`. Pat
   has no password then either. On the other device, follow **Open Pat**, Pat's address in the box under the
   bar, and the link to Pat's Configure page on patcc's page.
   **See:** all three open Pat's pages on the Pi.
6. Now let patcc start Pat like that. Run `patcc settings --pat-addr 0.0.0.0:8080`, and stop Pat and patcc. Run
   `patcc install --boot --with-pat -a 0.0.0.0:8090` and restart the Pi. Do not log in.
   **See:** after the start the page answers from the other device, and the radio shows its frequency. The page
   says "running, started by patcc" for Pat, its log says that Pat listens on every network interface, and the
   three links open Pat's pages from the other device.
7. Leave it running for a day with the radio on.
   **See:** the page still answers quickly, and `patcc log` shows no restarts that you cannot explain.
8. Start again with nothing set up: `patcc uninstall` and `loginctl disable-linger`. Run
   `patcc http -a 0.0.0.0:8090`, open the page from the other device, turn on **Start patcc with the computer**
   and tick **Also with nobody logged in**.
   **See:** "Now: at boot, with nobody logged in", or a command with `sudo`. Run that on the Pi: the page shows
   "at boot" by itself.
9. If the page showed a command, press **Copy** beside it. The page was opened over plain http from another
   computer.
   **See:** "Copied.", or the command is left selected with "Selected; copy it with the keyboard." Where no
   command was shown, do this at step 11.
10. Restart the Pi and do not log in. Open the page from the other device, and connect from Pat over a modem.
    **See:** the page answers, the radio shows its frequency, and the modem finds its sound device.
11. Untick **Also with nobody logged in**.
    **See:** nothing is changed yet, and the page shows a command with `--boot=false`. Run it in a terminal on
    the Pi: the page shows "Now: at login".
12. Turn the switch off and restart the Pi.
    **See:** "Now: off." before the restart, with the command that turns lingering off if it is still on. After
    the restart no patcc runs.

## 11. On Windows, if a machine is at hand

This part serves for Windows on Arm too: a laptop with a Snapdragon processor, or a Windows virtual machine on a Mac
with Apple silicon. There unpack `patcc-VERSION-windows-arm64.zip` instead of building, and first run
`patcc.exe carried-check` in its folder.
**See:** it names the version of each Hamlib and of Pat, and ends with "The carried programs are as their manifest
says." Note which Windows it is (`winver`). The build runs this archive on Windows 11 on Arm only, so a try on
Windows 10 on Arm shows something new. A radio needs a driver for its USB serial chip that is made for Arm64. Without
one its COM port is not in the list, and that is not a fault of patcc: note the chip, and do the steps with Hamlib's
Dummy model.

1. Build with `go build` and run `patcc.exe http`. Give Hamlib's `bin` folder on the page if it is not found.
   Add the radio.
   **See:** the serial ports are listed as COM ports, and the frequency appears.
2. Press Ctrl-C.
   **See:** patcc ends, and no `rigctld.exe` that it started is left in the Task Manager.
3. Start it again, and close the console window instead.
   **See:** note whether a `rigctld.exe` is left.
4. Start it once more.
   **See:** patcc stops a `rigctld.exe` left from before, `patcc log` says so, and the radio works.
5. Run `patcc.exe install`, then `patcc.exe install --show`.
   **See:** the first says that patcc starts when you log in next, the second "at login". Log out and in: patcc
   runs. After `patcc.exe uninstall` it goes on, and no longer starts at the next login.
6. Stop patcc and run `patcc.exe http --no-window`. Then press **Stop patcc** in the page's **Action** menu.
   **See:** the command ends at once and no window stays open, the page answers, and the radio shows its frequency.
   `output.log` in the state folder has the line with the page's address. After the stop no `patcc.exe` and no
   `rigctld.exe` is left in the Task Manager.

Nothing of the Windows code for a start at login has run on a real Windows: these are first runs.

7. Run `patcc.exe http`, turn on **Start patcc with the computer** on the page, stop patcc, and log out and in.
   **See:** patcc runs, and note whether a window stays open. Then choose **Stop patcc**: no `rigctld.exe` is left
   in the Task Manager.
8. Restart the computer and log in.
   **See:** patcc runs, and the page shows "Now: at login".
9. Look at what patcc has when started at login, with no `--env`: add a radio, or restart one, and start Pat.
   **See:** Pat and Hamlib are still found, though the entry holds no `PATH`.
10. Put patcc in a folder with a `%` in its name, such as `a%TEMP%b`, keep a value with a `%NAME%` with
    `--env PATCC_TRY=%TEMP%`, switch on, and log out and in.
    **See:** the program starts, and the value is what was given. Note whether Windows expands `%NAME%` in the
    entry. In `cmd.exe` write the value so that the shell does not expand it itself.
11. Make the command of the entry just under 260 characters, with a long folder name, and then longer.
    **See:** the first works after a login. The second patcc refuses, with words that say why.
12. With an account whose name has an accent, switch on, and log out and in.
    **See:** patcc runs, and the page says "at login".
13. Under **Startup apps** in Windows switch patcc off, and open **Patcc Settings**.
    **See:** "Now: off. Switched off in Windows, under Startup apps." Turning the switch on makes it "at login",
    and Startup apps shows it on again.
14. As an administrator run `patcc.exe install --user NAME` for another account, once while NAME is logged in and
    once while not.
    **See:** note what happens each time, and what the page then says in that account.
15. Open **Patcc Settings** several times, also right after a login.
    **See:** the block with the switch fills at once and the page goes on answering. The 20 seconds that patcc
    gives a system program do not cover its calls to the registry, so note anything slow.
16. Look at the box **Also with nobody logged in**.
    **See:** it is greyed, with its reason.

## 12. A patcc that carries Hamlib, Pat and XARA

For a patcc that carries them, from a release or from `./make.bash`: `patcc components` names them. The one for
Windows carries no XARA. Start on a clean machine, with no Hamlib, no Pat and no XARA installed, and leave the dummy
load connected. On Linux install the package `libasound2`, or `libasound2t64` on newer systems, which XARA needs.

1. Run `patcc components`, then `patcc http --with-pat`, and add the radio.
   **See:** `patcc components` names each program it carries, with version, licence and source, and so does
   **About patcc**. The box under the bar and `patcc status` say "carried by patcc" for Hamlib and for Pat, and on
   macOS and Linux the box says so for XARA too. The radio shows its frequency and is in Pat.
2. With a Lab599 TX-500MP: set it up as model 2050, stop patcc and start it again.
   **See:** the radio is still model 2050 and runs. The row "Hamlib" in its details names the released Hamlib,
   not the one for the TX-500MP.
3. Install a Hamlib. Enter its folder as **Hamlib's folder**, press **Save settings** and **Look for Hamlib
   again**, then **Restart** on the radio.
   **See:** the box has one Hamlib line, with that folder, and nothing about carried Hamlibs. The radio's command
   uses `rigctld` from that folder.
4. Empty **Hamlib's folder**, save, press **Look for Hamlib again**, and **Restart** the radio.
   **See:** the box has a line for each carried Hamlib again, and the radio's command uses a carried `rigctld`.
5. With a Lab599 TX-500MP set up as model 2060, **Default VFO** left at "Default" and its `rigctld` running:
   put the radio into USB, then run `rigctl -m 2 -r ADDRESS M PKTUSB 0` and `rigctl -m 2 -r ADDRESS m`, with the
   address in the radio's row. Any `rigctl` serves, such as a carried one, in a Hamlib's folder below the one
   that `patcc components` names. Nothing is keyed.
   **See:** the radio goes into DIG, and the second command answers `PKTUSB`.
6. Change the radio to model 2050 with **Edit**, put it into USB, and run the same two commands.
   **See:** the radio's mode stays as it was. This is the fault that the second Hamlib is carried for.

## 13. On Windows 7

The 32-bit patcc for Windows, and the Hamlib and Pat in it, are made to start on Windows 7 with Service Pack 1.
Nothing on the build service runs Windows 7: it runs them on Windows Server 2022 and reads in the files what they
need. So this is proven only when someone has done these steps there. Use a machine with no Hamlib and no Pat
installed. No radio is needed. Note whether that Windows is the 32-bit or the 64-bit one, and whether its updates are
installed. If `patcc.exe` or `pat.exe` disappears, or an antivirus program blocks it, note the name of that program,
the file and what it says, and try again with that file allowed: that is not a fault of Windows 7.

1. Unpack `patcc-VERSION-windows-386.zip`. In a console window in that folder run `patcc.exe version`, then
   `patcc.exe carried-check`.
   **See:** the first prints the version. The second names the version of each Hamlib and of Pat, and ends with
   "The carried programs are as their manifest says." No window says that something is missing or that a program
   has stopped working.
2. Run `patcc.exe http` and open <http://127.0.0.1:8090/> in a browser. Note which browser it is.
   **See:** the page shows, and the box under the bar says "carried by patcc" for each Hamlib.
3. Press **Add a radio**, tick **Show test models**, choose Hamlib's Dummy, give a name, and press **Save and
   start**.
   **See:** the row shows a frequency within a few seconds.
4. Choose **Start Pat** in the **Action** menu.
   **See:** the box says that Pat is running, started by patcc and carried by patcc, and **Open Pat** opens Pat's
   page. The radio is in Pat within a few seconds.
5. Press Ctrl-C in the console window.
   **See:** patcc ends, and the Task Manager shows no `rigctld.exe` and no `pat.exe`.

## 14. Modems

For XARA on macOS or Linux, with the XARA that patcc carries: leave **The xara program** under **Patcc Settings**
blank, and the line for XARA in the box under the bar says "carried by patcc"; see [XARA](XARA.md). Steps 2 and 3,
and step 13 where it repeats them, drive a QMX above 0 dB and need a `xara` that knows `--drive-max-db`. The carried
one does. With a patcc that carries none, name a `xara` program under **Patcc Settings** or have one on the PATH. The
option comes with Link705's change, and XARA as released does not have it: run that program with `--help`, which names
`--drive-max-db` if it does. The steps with another station transmit over the air: check the drive and the power on
the dummy load first. Below, NAME is a radio that is in Pat.

1. Run `patcc audio`, and on the page press **Add a binding**.
   **See:** both name the same sound devices, the radio's among them.
2. With a QMX or QMX+, bind it for VARA HF with its sound card, leave the drive at 4, and choose it in the line
   "Pat's VARA HF uses" with **Set in Pat**. Connect from Pat over VARA HF, with the dummy load connected.
   **See:** the row goes from "starting" to "running", the radio transmits, and the power meter shows full power.
3. Connect the antenna and run a session through a gateway from Pat.
   **See:** the row says "in a session since" with the time, messages go through, and after the session the radio
   receives.
4. With another radio, bind it and leave the drive blank, choose it for Pat's VARA HF and run a session.
   **See:** the row says "drive -5 dB", the command shown when the arrow opens the row has no `--drive-db`, and
   the session goes through.
5. With two radios bound for VARA HF, choose one, then the other, then "No radio", each with **Set in Pat**, and
   connect from Pat after each.
   **See:** the line says "now in Pat" with the address and that rig, the radio chosen is the one that transmits,
   and with "No radio" the connect fails and no XARA starts.
6. Make the same three choices on Pat's Configure page under VARA HF, with `127.0.0.1:8400` as the modem's
   address, and restart Pat each time.
   **See:** patcc's line shows each choice, and the connects do as in step 5.
7. In Pat choose, under VARA HF, a rig of a radio that has no binding, and connect.
   **See:** the connect fails, the rows of the bindings and the log give the reason, and no radio transmits.
8. During a session press **Stop** in the row and answer No, then press it again and answer Yes.
   **See:** it asks first. After No the session goes on. After Yes XARA is gone, the connect ends in Pat and the
   radio receives.
9. While XARA runs, stop patcc with Ctrl-C.
   **See:** patcc ends, no `xara` that it started is left (`ps ax | grep xara`), and the radio receives.
10. While XARA runs, unplug the radio's USB cable, with the power switch at hand, and plug it in again.
    **See:** the radio's row says "radio unplugged". Note whether XARA ends and what its row and the radio do. Once
    the radio is back, it receives.
11. Connect from Pat, disconnect, and connect again within a second.
    **See:** the second connect is served by the XARA that still runs: the log has no "XARA stopped" and no second
    "XARA started" between the two. If Pat closed its modem connection in between, the log says that XARA "still
    runs and is used".
12. On a Mac where the program has not used the microphone before, connect from Pat.
    **See:** macOS asks about the microphone. Note which program it names. After Allow a connect works. Note
    whether it asks again after an upgrade, and what it names when patcc was started at login.
13. Run steps 2 to 4 and 9 on a Raspberry Pi.
    **See:** the same.
14. With a radio of patcc's that does FM, bind it for VARA FM, choose it for Pat's VARA FM and run a link with
    another station that uses the same FM width.
    **See:** the line for VARA FM shows `127.0.0.1:8500`, the command shown when the arrow opens the row has
    `--fm` with that width, and the link works.

## 15. The carried XARA where the build could not try it

The build service asks the carried XARA for its version and its help, and nothing more. For the 32-bit Raspberry Pi it
does so on a pretend first Pi (qemu), and for the Intel Mac on a Mac with Apple silicon, under Rosetta. XARA's own tests
run for neither. So these are proven only when someone has done these steps on such a machine. Use the archive of a
release or of a draft build, on a machine with no `xara` installed. Note the machine and its system.

1. On a first Raspberry Pi or a Pi Zero, with a 32-bit Raspberry Pi OS 11 or later and its libasound installed (the
   package `libasound2`, or `libasound2t64` on newer systems), unpack `patcc-VERSION-linux-arm.tar.gz` and run
   `./patcc carried-check` in its folder.
   **See:** it names the version of XARA, says that its help names `--drive-max-db`, and ends with "The carried
   programs are as their manifest says." Nothing says "Illegal instruction".
2. On the same Pi, with a radio and its sound card, do steps 1 to 4 and 9 of part 14.
   **See:** the same as there. Note whether that Pi is fast enough: whether a session goes through, and how busy
   `top` shows `xara` to be.
3. On a Mac with an Intel processor, unpack `patcc-VERSION-darwin-amd64.tar.gz` and run `./patcc carried-check`, then
   do steps 1 to 4, 9 and 12 of part 14.
   **See:** the check ends as in step 1, and the rest is as in part 14.
4. On a Linux without libasound (`ldconfig -p | grep libasound` prints nothing), run `./patcc carried-check`.
   **See:** it fails, and its lines for `xara` name `libasound.so.2`. No line is about Hamlib or Pat.
5. On the same Linux run `./patcc http`, add a radio, and press **Add a binding** on the page.
   **See:** Hamlib and Pat work as ever. The form says that the sound devices cannot be listed, that the xara that
   patcc carries cannot be used, and why, with `libasound.so.2` in it. No binding can be added.
6. Install the package, and press **Add a binding** again.
   **See:** the form lists the sound devices, and the line for XARA in the box under the bar gives its version.

## 16. The AppImage

The release build runs the AppImage only unpacked, in a container without a desktop, so a double-click has not been
tried there. These steps need a person at a real Linux machine with a desktop. Use the AppImage of a release or of a
draft build. `./APPIMAGE` below stands for that file. Note the system, the desktop and the processor.

1. Download the file into your home folder or a folder in it, make it executable in its properties in the file
   manager, and double-click it. Do this on GNOME, on KDE and on the Raspberry Pi desktop.
   **See:** the page opens in the browser, with Pat running, and no terminal appears. If nothing happens, note what
   the file manager did, and what `./APPIMAGE` says in a terminal.
2. Double-click it again.
   **See:** the page opens again, and no second patcc runs. Then choose **Stop patcc** in the **Action** menu: the
   page no longer answers, and no patcc, `rigctld` or Pat that it started is left.
3. On Raspberry Pi OS (desktop and Lite), Ubuntu, Debian and Fedora, as installed, run
   `command -v fusermount3 fusermount`. Where it prints nothing, run `./APPIMAGE` in a terminal.
   **See:** note which systems have `fusermount3`, and what a system without it says.
4. Double-click the file in your home folder, open **Patcc Settings** and turn on **Start patcc with the computer**.
   **See:** "Now: at login", and the box **Also with nobody logged in** can be ticked.
5. Restart the computer and log in.
   **See:** patcc runs: the systemd user unit mounted the AppImage and started it, `systemctl --user status patcc`
   says so, and the page answers and shows "Now: at login".
6. Tick **Also with nobody logged in**.
   **See:** "Now: at boot, with nobody logged in", or a command with `sudo`. Run that in a terminal: the page shows
   "at boot" by itself.
7. Restart the computer and do not log in. After a few minutes log in over SSH from another computer, or at the
   screen, and look at `systemctl --user status patcc` and at the times in `patcc.log`.
   **See:** `systemctl --user status patcc` says that patcc started before the login, and the page answers. If the
   AppImage could not be mounted, note what `journalctl --user -u patcc` says.
8. Untick **Also with nobody logged in**.
   **See:** nothing is changed yet, and the page shows the command that turns lingering off. Type it in a
   terminal: the page shows "Now: at login".
9. Choose **Stop patcc** in the **Action** menu. Then run `systemctl --user start patcc`, and run
   `./APPIMAGE stop`.
   **See:** each way ends patcc, it stays stopped, and no `rigctld`, Pat or `/tmp/.mount_*` of it is left.
10. Put a newer AppImage beside the old one, make it executable, double-click it while patcc is stopped, and open
    **Patcc Settings**.
    **See:** the page lists the difference in the program, and **Set it up as it runs now** takes it away.
11. Turn **Start patcc with the computer** off if it is on, and stop patcc: systemd starts a patcc of its own again
    when it is killed, which would hide what this step is to show. Double-click the file, and kill patcc with
    `kill -9` and its process number while Pat runs.
    **See:** note whether Pat goes on, and whether `ls -d /tmp/.mount_*` shows a folder that is left. Double-click
    again and note what patcc then does with that Pat.
12. If AppImageLauncher, Gear Lever or `appimaged` is installed, download the file and double-click it.
    **See:** note whether it moves or renames the file or asks a question, and whether patcc still starts, also
    after a restart where it was set up to start with the computer.
13. With **Start patcc with the computer** off, double-click the file, and log out of the desktop while patcc and Pat
    run. Log in again.
    **See:** note whether patcc and Pat went on (`ps ax | grep -E 'patcc|pat http'`), whether the page answers, and
    whether `ls -d /tmp/.mount_*` shows a folder that is left.
