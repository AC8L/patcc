package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"

	"github.com/AC8L/patcc/internal/service"
)

// The commands of the modems: their bindings to radios, and which of those Pat
// uses.

// modemXara is the one modem there is.
const modemXara = "xara"

// modes are what the command line calls Pat's entries for VARA, and modeNames
// what Pat's page calls them.
var (
	modes     = map[string]string{"hf": "varahf", "fm": "varafm"}
	modeNames = map[string]string{"varahf": "VARA HF", "varafm": "VARA FM"}
)

// bindingName says which modem and mode a binding is of.
func bindingName(modem, mode string) string {
	return strings.ToUpper(modem) + " for " + modeNames[mode]
}

// quoted writes text so that it can be copied into a command as one argument.
func quoted(text string) string {
	if runtime.GOOS == "windows" {
		return `"` + text + `"`
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// word is quoted for a text that a shell would not take as it is.
func word(text string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:=,+@%", r)
	}
	if text != "" && strings.IndexFunc(text, func(r rune) bool { return !plain(r) }) < 0 {
		return text
	}
	return quoted(text)
}

// modeFlag is --mode of a command that works on one binding.
func (c *cmdline) modeFlag() *string {
	return c.flags.String("mode", "", "which of Pat's entries: hf for VARA HF, fm for VARA FM")
}

func runAudio(env *Env, args []string) int {
	c := clientCmdline(env, "audio")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	data, err := cl.do(http.MethodGet, "/api/audio", nil)
	type device struct{ ID, Name string }
	var found struct{ Capture, Playback []device }
	return c.show(cl, data, err, &found, func() {
		list := func(title string, devices []device) {
			fmt.Fprintln(env.Stdout, title)
			if len(devices) == 0 {
				fmt.Fprintln(env.Stdout, "  none")
				return
			}
			rows := make([][]string, len(devices))
			for i, d := range devices {
				rows[i] = []string{"  " + quoted(d.ID), d.Name}
			}
			table(env.Stdout, rows)
		}
		list("Devices to receive from (--capture):", found.Capture)
		fmt.Fprintln(env.Stdout)
		list("Devices to transmit to (--playback):", found.Playback)
	})
}

// bindFlags are the options of bind that are values of a binding, with the
// names that a request has for them.
var bindFlags = map[string]string{
	"capture": "capture", "playback": "playback", "drive": "drive", "fm-width": "fm_width",
	"extra": "extra", "registered": "registered",
}

func runBind(env *Env, args []string) int {
	c := askingCmdline(env, "bind")
	mode := c.modeFlag()
	c.flags.String("capture", "", `sound device to receive from, by its id in "patcc audio"`)
	c.flags.String("playback", "", "sound device to transmit to, by its id")
	c.flags.String("drive", "", `transmit drive in dB; "" is XARA's own`)
	c.flags.String("fm-width", "", "width of the FM channel: narrow or wide")
	registered := c.flags.Bool("registered", false, "XARA is registered")
	c.flags.String("extra", "", "more arguments for xara")
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	of := modes[*mode]
	if of == "" {
		return c.usage("--mode must be hf or fm")
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	name := rest[0]
	path, err := bindingPath(modemXara, of, name)
	if err != nil {
		return c.end(err)
	}

	// Whether this adds a binding or changes one.
	var state apiState
	if _, err := cl.get("/api/state", &state); err != nil {
		return c.end(err)
	}
	if !slices.ContainsFunc(state.Radios, func(r service.RadioView) bool { return r.Name == name }) {
		return c.end(noRadio(name))
	}
	exists := slices.ContainsFunc(state.Bindings, func(b service.BindingView) bool {
		return b.Modem == modemXara && b.Mode == of && b.Radio == name
	})

	// Only what was given is sent: the service keeps the rest.
	body := map[string]any{}
	for flag, field := range bindFlags {
		if c.flags.Changed(flag) {
			body[field] = c.flags.Lookup(flag).Value.String()
		}
	}
	if c.flags.Changed("registered") {
		body["registered"] = *registered
	}
	method := http.MethodPut
	if !exists {
		if body["capture"] == nil || body["capture"] == "" || body["playback"] == nil || body["playback"] == "" {
			return c.usage(`a new binding needs --capture and --playback; "patcc audio" lists the devices`)
		}
		method, path = http.MethodPost, "/api/bindings"
		body["modem"], body["mode"], body["radio"] = modemXara, of, name
	}

	what := bindingName(modemXara, of)
	data, err := c.confirmed(cl, method, path, "Change the binding of "+what+" of "+name+"?", body)
	var refused refusal
	if errors.As(err, &refused) {
		switch {
		case !exists && refused.code == "name_taken":
			err = fmt.Errorf("%s\nThe binding was added while this command ran, and nothing was changed. "+
				"Run the command again to change it.", refused.msg)
		case exists && refused.code == "not_found":
			err = fmt.Errorf("%s\nThe binding was removed while this command ran, and nothing was changed. "+
				"Run the command again to add it.", refused.msg)
		}
	}
	var v service.BindingView
	return c.show(cl, data, err, &v, func() {
		if exists {
			fmt.Fprintf(env.Stdout, "%s on %s: saved\n", what, v.Radio)
		} else {
			fmt.Fprintf(env.Stdout, "added %s on %s: receive %q, transmit %q\n",
				what, v.Radio, v.CaptureName, v.PlaybackName)
		}
		if v.State == "unusable" || v.State == "cannot start" {
			fmt.Fprintln(env.Stdout, stateLine(v))
		}
		if !exists {
			fmt.Fprintf(env.Stdout, "Choose it for Pat with: patcc use %s %s\n", *mode, word(v.Radio))
		}
	})
}

func runUnbind(env *Env, args []string) int {
	c := askingCmdline(env, "unbind")
	mode := c.modeFlag()
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	of := modes[*mode]
	if of == "" {
		return c.usage("--mode must be hf or fm")
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	name := rest[0]
	path, err := bindingPath(modemXara, of, name)
	if err != nil {
		return c.end(err)
	}
	// The service always wants a removal confirmed.
	what := bindingName(modemXara, of) + " of " + name
	data, err := c.confirmed(cl, http.MethodDelete, path, "Remove the binding of "+what+"?", nil)
	return c.show(cl, data, err, nil, func() {
		fmt.Fprintf(env.Stdout, "removed the binding of %s\n", what)
	})
}

// runs says whether a modem runs for the binding, or is being started or
// stopped. The other states say why none can.
func runs(b service.BindingView) bool {
	return b.State == "starting" || b.State == "running" || b.State == "stopping"
}

// stateLine is a binding's state, with the reason if one is given.
func stateLine(b service.BindingView) string {
	if b.Detail != "" {
		return b.State + ": " + b.Detail
	}
	return b.State
}

func runModem(env *Env, args []string) int {
	c := askingCmdline(env, "modem")
	rest, code, ok := c.parse(args, 1, 2)
	if !ok {
		return code
	}
	if len(rest) == 2 && rest[1] != "stop" {
		return c.usage("unknown subcommand %q", rest[1])
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	name := rest[0]
	var state apiState
	if _, err := cl.get("/api/state", &state); err != nil {
		return c.end(err)
	}
	if !slices.ContainsFunc(state.Radios, func(r service.RadioView) bool { return r.Name == name }) {
		return c.end(noRadio(name))
	}
	bindings := slices.DeleteFunc(state.Bindings, func(b service.BindingView) bool { return b.Radio != name })

	if len(rest) == 2 {
		i := slices.IndexFunc(bindings, runs)
		if i < 0 {
			if !c.json {
				fmt.Fprintf(env.Stdout, "no modem runs on %s\n", name)
			}
			return exitDone
		}
		b := bindings[i]
		path := "/api/modems/" + url.PathEscape(b.Modem) + "/" + url.PathEscape(b.Mode) + "/stop"
		data, err := c.confirmed(cl, http.MethodPost, path, "Stop "+strings.ToUpper(b.Modem)+" on "+name+"?", nil)
		return c.show(cl, data, err, nil, func() {
			fmt.Fprintf(env.Stdout, "stopped %s on %s\n", bindingName(b.Modem, b.Mode), name)
		})
	}

	// The state holds no command and output; each binding's own answer does.
	answers := []json.RawMessage{}
	views := make([]service.BindingView, len(bindings))
	for i, b := range bindings {
		path, err := bindingPath(b.Modem, b.Mode, b.Radio)
		if err != nil {
			return c.end(err)
		}
		data, err := cl.get(path, &views[i])
		if err != nil {
			return c.end(err)
		}
		answers = append(answers, data)
	}
	if c.json {
		data, err := json.Marshal(answers)
		if err != nil {
			return c.end(err)
		}
		c.printJSON(data)
		return exitDone
	}
	if len(views) == 0 {
		fmt.Fprintf(env.Stdout, "%s has no binding; \"patcc bind\" makes one\n", name)
	}
	for i, v := range views {
		if i > 0 {
			fmt.Fprintln(env.Stdout)
		}
		printModem(env, cl, v)
	}
	return exitDone
}

// printModem prints what there is to know of a binding's modem.
func printModem(env *Env, cl client, v service.BindingView) {
	line := func(format string, args ...any) {
		fmt.Fprintln(env.Stdout, printable(fmt.Sprintf(format, args...)))
	}
	line("%s on %s: %s", bindingName(v.Modem, v.Mode), v.Radio, stateLine(v))
	switch {
	case v.Session && v.Peer != "":
		line("  in a session with %s", v.Peer)
	case v.Session:
		line("  in a session")
	}
	if v.Page != "" {
		// The modem serves its page on the host of patcc's own.
		if base, err := url.Parse(cl.base); err == nil {
			line("  %s's page: http://%s", strings.ToUpper(v.Modem),
				net.JoinHostPort(base.Hostname(), strings.TrimPrefix(v.Page, ":")))
		}
	}
	if len(v.Command) > 0 {
		words := make([]string, len(v.Command))
		for i, arg := range v.Command {
			words[i] = word(arg)
		}
		line("  Command: %s", strings.Join(words, " "))
	}
	if len(v.Output) > 0 {
		line("  Output:")
		for _, out := range v.Output {
			line("    %s", out)
		}
	}
}

func runUse(env *Env, args []string) int {
	c := clientCmdline(env, "use")
	modem := c.flags.String("modem", modemXara, "the modem")
	rest, code, ok := c.parse(args, 2, 2)
	if !ok {
		return code
	}
	mode := modes[rest[0]]
	if mode == "" {
		return c.usage("the first argument must be hf or fm, not %q", rest[0])
	}
	radio := rest[1]
	if radio == "none" {
		radio = ""
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	data, err := cl.do(http.MethodPost, "/api/pat/use",
		map[string]string{"mode": mode, "modem": *modem, "radio": radio})
	var entries []service.PatEntryView
	return c.show(cl, data, err, &entries, func() {
		text := "no radio"
		if radio != "" {
			text = strings.ToUpper(*modem) + " on " + radio
		}
		if slices.ContainsFunc(entries, func(e service.PatEntryView) bool { return e.Mode == mode && e.Owed }) {
			text += owedText
		}
		fmt.Fprintf(env.Stdout, "Pat's %s is set to %s\n", modeNames[mode], text)
	})
}

// owedText is added where Pat has not read what patcc wrote.
const owedText = `; Pat not reloaded yet ("patcc pat apply")`

// entryText says what one of Pat's entries for VARA points at.
func entryText(e service.PatEntryView, reachable bool) string {
	var text string
	switch {
	case e.Radio != "":
		text = strings.ToUpper(e.Modem) + " on " + e.Radio
	case e.Addr == "" && e.Rig == "" && !reachable:
		text = "unknown, as Pat is not reachable"
	case e.Addr == "" && e.Rig == "":
		text = "no address and no rig"
	default:
		text = "no address"
		if e.Addr != "" {
			text = "address " + e.Addr
		}
		if e.Rig == "" {
			text += ", no rig"
		} else {
			text += fmt.Sprintf(", rig %q", e.Rig)
		}
	}
	// Pat's other entries that point where patcc listens for this one. patcc
	// refuses connections there while one does.
	if len(e.Conflict) > 0 {
		points := "points"
		if len(e.Conflict) > 1 {
			points = "point"
		}
		if e.Modem != "" { // this entry points there too
			points = "also " + points
		}
		text += fmt.Sprintf("; %s of Pat %s at %s's %s address, so connections there are refused",
			strings.Join(e.Conflict, " and "), points, strings.ToUpper(modemXara), modeNames[e.Mode])
	}
	if e.Owed {
		// The command that applies it is named in the line about Pat.
		text += "; Pat not reloaded yet"
	}
	return text
}
