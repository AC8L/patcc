package cli

import (
	"cmp"
	"fmt"
	"net/http"
	"strconv"

	"github.com/AC8L/patcc/internal/store"
)

func runSettings(env *Env, args []string) int {
	c := clientCmdline(env, "settings")
	var given store.Settings
	c.flags.StringVar(&given.PatAddr, "pat-addr", "", "Pat's address; blank is its usual address on this machine")
	c.flags.StringVar(&given.PatBin, "pat-bin", "", "the pat program; blank is the pat on the PATH")
	c.flags.StringVar(&given.HamlibDir, "hamlib-dir", "", "Hamlib's folder, used after \"patcc hamlib rescan\"; blank is wherever rigctld is found")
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
	var s store.Settings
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
		data, err = cl.do(http.MethodPut, path, s)
		s = store.Settings{} // the answer tells them all
	}
	return c.show(cl, data, err, &s, func() { printSettings(env, s) })
}

func printSettings(env *Env, s store.Settings) {
	port := "not set (4532)"
	if s.FirstPort != 0 {
		port = strconv.Itoa(s.FirstPort)
	}
	withPat := "no"
	if s.WithPat {
		withPat = "yes"
	}
	table(env.Stdout, [][]string{
		{"Pat's address", cmp.Or(s.PatAddr, "not set (its usual address on this machine)")},
		{"Pat program", cmp.Or(s.PatBin, "not set (the pat on the PATH)")},
		{"Hamlib's folder", cmp.Or(s.HamlibDir, "not set (wherever rigctld is found)")},
		{"First port", port},
		{"Start Pat with patcc", withPat},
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
	var found struct{ Dir, Version string }
	return c.show(cl, data, err, &found, func() {
		fmt.Fprintf(env.Stdout, "using Hamlib %s in %s\n", found.Version, found.Dir)
	})
}
