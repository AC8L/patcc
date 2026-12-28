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
	c.flags.StringVar(&given.XaraBin, "xara-bin", "", "the xara program; blank is the xara that patcc carries, else the xara on the PATH")
	c.flags.StringVar(&given.XaraHFAddr, "xara-hf-addr", "", "where patcc listens for Pat's VARA HF; blank is 127.0.0.1:8400")
	c.flags.StringVar(&given.XaraFMAddr, "xara-fm-addr", "", "where patcc listens for Pat's VARA FM; blank is 127.0.0.1:8500")
	c.flags.IntVar(&given.FirstModemPort, "first-modem-port", 0, "first port number for modems; 0 is the usual one")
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

		"xara-bin":         func() { s.XaraBin = given.XaraBin },
		"xara-hf-addr":     func() { s.XaraHFAddr = given.XaraHFAddr },
		"xara-fm-addr":     func() { s.XaraFMAddr = given.XaraFMAddr },
		"first-modem-port": func() { s.FirstModemPort = given.FirstModemPort },
	} {
		if c.flags.Changed(flag) {
			set()
			change = true
		}
	}
	if change {
		data, err = cl.do(http.MethodPut, path, settingsSent(s.Settings, c.flags.Changed))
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

// settingsSent is the settings as a request holds them. A setting of the modems
// that is not sent stays as it is, so one is sent only when its flag was given,
// and then also when it is blank. The fields here go before those of the same
// names inside Settings, which are therefore never sent.
func settingsSent(s store.Settings, given func(flag string) bool) any {
	text := func(flag string, value *string) *string {
		if given(flag) {
			return value
		}
		return nil
	}
	body := struct {
		store.Settings
		XaraBin        *string `json:"xara_bin,omitempty"`
		XaraHFAddr     *string `json:"xara_hf_addr,omitempty"`
		XaraFMAddr     *string `json:"xara_fm_addr,omitempty"`
		FirstModemPort *int    `json:"first_modem_port,omitempty"`
	}{
		Settings:   s,
		XaraBin:    text("xara-bin", &s.XaraBin),
		XaraHFAddr: text("xara-hf-addr", &s.XaraHFAddr),
		XaraFMAddr: text("xara-fm-addr", &s.XaraFMAddr),
	}
	if given("first-modem-port") {
		body.FirstModemPort = &s.FirstModemPort
	}
	return body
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
	number := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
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
		row("First port", "PATCC_FIRST_PORT", number(s.FirstPort), "not set (4532)"),
		startPat,
		row("The xara program", "PATCC_XARA_BIN", s.XaraBin, "not set (the xara patcc carries, else the xara on the PATH)"),
		row("XARA's VARA HF address", "PATCC_XARA_HF_ADDR", s.XaraHFAddr, "not set (127.0.0.1:8400)"),
		row("XARA's VARA FM address", "PATCC_XARA_FM_ADDR", s.XaraFMAddr, "not set (127.0.0.1:8500)"),
		row("First modem port", "PATCC_FIRST_MODEM_PORT", number(s.FirstModemPort), "not set (8320)"),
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
