package cli

import (
	"cmp"
	"fmt"
	"net/http"
	"strconv"

	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/store"
)

func runSettings(env *Env, args []string) int {
	c := clientCmdline(env, "settings")
	var given store.Settings
	c.flags.StringVar(&given.PatAddr, "pat-addr", "", "Pat's address; blank is its usual address on this machine")
	c.flags.StringVar(&given.PatBin, "pat-bin", "", "the pat program; blank is the Pat that patcc carries, else the pat on the PATH")
	c.flags.StringVar(&given.HamlibDir, "hamlib-dir", "", "Hamlib's folder, used after \"patcc hamlib rescan\"; blank is the Hamlib that patcc carries, else wherever rigctld is found")
	c.flags.IntVar(&given.FirstPort, "first-port", 0, "first port number for rigctld; 0 is the usual one")
	c.flags.BoolVar(&given.WithPat, "with-pat", false, "start Pat with patcc, the next time patcc starts")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}

	const path = "/api/settings"
	var s shownSettings
	data, err := cl.get(path, &s)
	if err != nil {
		return c.end(err)
	}
	// The service takes all settings: those not given stay as they are.
	change := false
	for flag, set := range map[string]func(){
		"pat-addr":   func() { s.PatAddr = given.PatAddr },
		"pat-bin":    func() { s.PatBin = given.PatBin },
		"hamlib-dir": func() { s.HamlibDir = given.HamlibDir },
		"first-port": func() { s.FirstPort = given.FirstPort },
		"with-pat":   func() { s.WithPat = given.WithPat },
	} {
		if c.flags.Changed(flag) {
			set()
			change = true
		}
	}
	if change {
		data, err = cl.do(http.MethodPut, path, s.Settings)
		s = shownSettings{} // the answer tells them all
	}
	return c.show(cl, data, err, &s, func() { printSettings(env, s) })
}

// shownSettings is what the service tells of its settings: those stored, and
// what goes before them: the variables it runs with, and its option to start
// Pat.
type shownSettings struct {
	store.Settings
	Env           map[string]string `json:"env"`
	WithPatOption bool              `json:"with_pat_option"`
}

// printSettings prints each setting as it is in force. A setting that a
// variable or an option of the service goes before shows that one's value, and
// says so.
func printSettings(env *Env, s shownSettings) {
	row := func(name, variable, setting, unset string) []string {
		if value := s.Env[variable]; value != "" {
			const from = "%s (from %s in the service's environment; setting: %s)"
			return []string{name, fmt.Sprintf(from, value, variable, cmp.Or(setting, "not set"))}
		}
		return []string{name, cmp.Or(setting, unset)}
	}
	port := ""
	if s.FirstPort != 0 {
		port = strconv.Itoa(s.FirstPort)
	}
	withPat := "no"
	if s.WithPat {
		withPat = "yes"
	}
	startPat := row("Start Pat with patcc", "PATCC_WITH_PAT", withPat, "")
	if s.WithPatOption {
		startPat[1] = fmt.Sprintf(`yes (from the --with-pat option of "patcc http"; setting: %s)`, withPat)
	}
	table(env.Stdout, [][]string{
		row("Pat's address", "PATCC_PAT_ADDR", s.PatAddr, "not set (its usual address on this machine)"),
		row("Pat program", "PATCC_PAT_BIN", s.PatBin, "not set (the Pat patcc carries, else the pat on the PATH)"),
		row("Hamlib's folder", "PATCC_HAMLIB_DIR", s.HamlibDir, "not set (the Hamlib patcc carries, else wherever rigctld is found)"),
		row("First port", "PATCC_FIRST_PORT", port, "not set (4532)"),
		startPat,
	})
}

func runHamlib(env *Env, args []string) int {
	c := clientCmdline(env, "hamlib")
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	if rest[0] != "rescan" {
		return c.usage("unknown subcommand %q", rest[0])
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	data, err := cl.do(http.MethodPost, "/api/hamlib/rescan", nil)
	var found struct{ Dir, Version, Build string }
	return c.show(cl, data, err, &found, func() {
		fmt.Fprintf(env.Stdout, "using %s in %s\n", hamlib.Name(found.Version, found.Build), found.Dir)
	})
}
