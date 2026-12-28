package cli

import (
	"cmp"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/service"
)

// apiState is what of GET /api/state is printed.
type apiState struct {
	Hamlib        struct{ Dir, Version, Build, Error string }
	Hamlibs       []service.HamlibView
	Pat           service.PatView
	Radios        []service.RadioView
	Bindings      []service.BindingView
	PatEntries    []service.PatEntryView `json:"pat_entries"`
	OpenToNetwork bool                   `json:"open_to_network"`
	LogError      string                 `json:"log_error"`
}

// printable is text with a space for each character that would move the
// cursor, as a name in Pat's config or a line of a program could hold.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// table prints rows in columns, each cell printable.
func table(w io.Writer, rows [][]string) {
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		for i, cell := range row {
			row[i] = printable(cell)
		}
		fmt.Fprintln(t, strings.Join(row, "\t"))
	}
	t.Flush()
}

func (c *cmdline) printModels(models []apiModel) {
	rows := make([][]string, len(models))
	for i, m := range models {
		rows[i] = []string{strconv.Itoa(m.ID), m.Mfg, m.Name}
	}
	table(c.env.Stdout, rows)
}

// megahertz writes a frequency given in hertz as "7.074 000 MHz".
func megahertz(hz int64) string {
	return fmt.Sprintf("%d.%03d %03d MHz", hz/1_000_000, hz/1000%1000, hz%1000)
}

// stateText is a radio's state in words, with the reason if one is given.
func stateText(v service.RadioView) string {
	return cmp.Or(v.Detail, stateWord(v.State))
}

func stateWord(state string) string { return strings.ReplaceAll(state, "_", " ") }

// patText is what a radio's row says about its rig in Pat.
func patText(pat string) string {
	switch pat {
	case "in_pat":
		return "in Pat"
	case "not_in_pat":
		return "not in Pat"
	case "differs":
		return "other address in Pat"
	case "pending":
		return "Pat not reloaded"
	}
	return pat // "unknown"
}

// printPat prints Pat's state in one line.
func printPat(env *Env, pat service.PatView) {
	state := "not reachable"
	if pat.Reachable {
		state = "running, not started by patcc"
		if pat.Started {
			state = "running, started by patcc"
		}
		if pat.Session {
			state += ", in a Winlink session"
		}
		if pat.NeedsApply {
			state += `, not reloaded yet ("patcc pat apply")`
		}
	} else if pat.Started {
		state = "started by patcc, not reachable"
	}
	if pat.Carried {
		state += fmt.Sprintf(" (Pat %s, carried by patcc)", pat.Version)
	}
	fmt.Fprintf(env.Stdout, "Pat at %s: %s\n", pat.Addr, state)
}

func printOtherRigs(env *Env, rigs []patapi.Rig) {
	if len(rigs) == 0 {
		return
	}
	fmt.Fprint(env.Stdout, "\nOther rigs in Pat:\n")
	rows := make([][]string, len(rigs))
	for i, rig := range rigs {
		rows[i] = []string{"  " + rig.Name, rig.Address}
	}
	table(env.Stdout, rows)
}

// printHamlibs prints a line for each carried Hamlib, and otherwise one line for
// the Hamlib in use, with its folder.
func printHamlibs(env *Env, s apiState) {
	carried := func(h service.HamlibView) bool { return h.Origin == "carried" }
	switch {
	case slices.ContainsFunc(s.Hamlibs, carried):
		for _, h := range s.Hamlibs {
			line := h.Error
			if line == "" {
				line = hamlib.Name(h.Version, h.Build)
				if h.Note != "" {
					line += ", " + h.Note
				}
				line += ", carried by patcc"
			}
			if len(h.Only) > 0 {
				line = "For the " + strings.Join(h.OnlyNames, ", ") + ": " + line
			}
			fmt.Fprintln(env.Stdout, line)
		}
	case s.Hamlib.Error != "":
		fmt.Fprintln(env.Stdout, s.Hamlib.Error)
	default:
		fmt.Fprintf(env.Stdout, "%s in %s\n", hamlib.Name(s.Hamlib.Version, s.Hamlib.Build), s.Hamlib.Dir)
	}
}

func printStatus(env *Env, s apiState) {
	printHamlibs(env, s)
	printPat(env, s.Pat)
	if s.OpenToNetwork {
		fmt.Fprintln(env.Stdout, "The page is open to the network and has no password.")
	}
	if s.LogError != "" {
		fmt.Fprintf(env.Stdout, "The log cannot be written: %s\n", s.LogError)
	}
	fmt.Fprintln(env.Stdout)

	if len(s.Radios) == 0 {
		fmt.Fprintln(env.Stdout, `No radios yet; "patcc add" sets one up.`)
	} else {
		rows := [][]string{{"NAME", "MODEL", "SERIAL PORT", "ADDRESS", "STATE", "PAT", "FREQUENCY"}}
		for _, v := range s.Radios {
			// Without a frequency, the last column says why.
			freq := stateText(v)
			if v.Freq != 0 {
				freq = megahertz(v.Freq)
			}
			rows = append(rows, []string{v.Name, v.ModelName, cmp.Or(v.Port, "-"), v.Address,
				stateWord(v.State), patText(v.Pat), freq})
		}
		table(env.Stdout, rows)
	}
	printOtherRigs(env, s.Pat.OtherRigs)
	printModems(env, s)
}

// printPatEntries prints a line for each of Pat's entries for VARA that a
// binding is for.
func printPatEntries(env *Env, s apiState) {
	if len(s.PatEntries) == 0 {
		return
	}
	fmt.Fprintln(env.Stdout)
	for _, e := range s.PatEntries {
		fmt.Fprintln(env.Stdout, printable("Pat's "+modeNames[e.Mode]+": "+entryText(e, s.Pat.Reachable)))
	}
}

// printModems prints Pat's entries and the bindings; without a binding,
// nothing.
func printModems(env *Env, s apiState) {
	printPatEntries(env, s)
	if len(s.Bindings) == 0 {
		return
	}
	fmt.Fprintln(env.Stdout)
	rows := [][]string{{"MODEM", "MODE", "RADIO", "RECEIVE", "TRANSMIT", "DRIVE", "STATE"}}
	for _, b := range s.Bindings {
		rows = append(rows, []string{strings.ToUpper(b.Modem), modeNames[b.Mode], b.Radio,
			b.CaptureName, b.PlaybackName, cmp.Or(b.Drive, "-"), stateLine(b)})
	}
	table(env.Stdout, rows)
}

// printPatState prints Pat and what it has of each radio.
func printPatState(env *Env, s apiState) {
	printPat(env, s.Pat)
	if len(s.Radios) > 0 {
		fmt.Fprintln(env.Stdout)
		rows := [][]string{{"NAME", "ADDRESS", "PAT", ""}}
		for _, v := range s.Radios {
			rows = append(rows, []string{v.Name, v.Address, patText(v.Pat), v.Detail})
		}
		table(env.Stdout, rows)
	}
	printOtherRigs(env, s.Pat.OtherRigs)
	printPatEntries(env, s)
}

func runStatus(env *Env, args []string) int {
	c := clientCmdline(env, "status")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	var state apiState
	data, err := cl.get("/api/state", &state)
	return c.show(cl, data, err, nil, func() { printStatus(env, state) })
}

func runLog(env *Env, args []string) int {
	c := clientCmdline(env, "log")
	n := c.flags.IntP("lines", "n", 0, "how many of the newest lines")
	rest, code, ok := c.parse(args, 0, 1)
	if !ok {
		return code
	}
	query := url.Values{}
	if len(rest) == 1 {
		query.Set("radio", rest[0])
	}
	if c.flags.Changed("lines") {
		if *n < 1 {
			return c.usage("-n needs a number from 1")
		}
		query.Set("n", strconv.Itoa(*n))
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	var events []eventlog.Event
	data, err := cl.get("/api/log?"+query.Encode(), &events)
	return c.show(cl, data, err, nil, func() {
		for _, e := range events {
			fmt.Fprintln(env.Stdout, eventlog.Line(e))
		}
	})
}
