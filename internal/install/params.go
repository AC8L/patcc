package install

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// The errors of reading a service file name what is wrong and never quote the
// file: a word of it may be the value of a variable.

// parseArguments reads the arguments of the program in a service file, which
// begin with "http". It gives what a running patcc says of itself: Addr is ""
// for the default address.
func parseArguments(args []string) (Params, error) {
	return startedWith(args, nil)
}

// startedWith are the Params of a patcc with these arguments and with this
// environment, "NAME=value" each. As in patcc itself, --env counts before the
// environment, and -a before PATCC_ADDR.
func startedWith(args, environment []string) (Params, error) {
	var p Params
	if len(args) == 0 || args[0] != "http" {
		return p, errors.New("the service runs something else than \"patcc http\"")
	}
	variables := map[string]string{}
	for _, v := range environment {
		name, value, ok := strings.Cut(v, "=")
		switch {
		case !ok:
			return p, errors.New("the service has a variable without a value")
		case name == "PATH":
			p.Path = value
		case strings.HasPrefix(name, "PATCC_"):
			variables[name] = value
		default:
			// It may be one that moves patcc's folders, such as XDG_CONFIG_HOME,
			// and Params have no place to say so.
			return p, fmt.Errorf("the service has the variable %s, which patcc does not set there", name)
		}
	}
	for i := 1; i < len(args); i++ {
		option := args[i]
		switch option {
		case "--with-pat":
			p.WithPat = true
			continue
		case "--no-window": // how it is started on Windows, not what is started
			continue
		case "-a", "--env":
		default:
			return p, errors.New("the service gives patcc an argument that patcc does not write there")
		}
		if i++; i == len(args) {
			return p, fmt.Errorf("the service gives patcc %s without its value", option)
		}
		if option == "-a" {
			p.Addr = args[i]
			continue
		}
		name, value, ok := strings.Cut(args[i], "=")
		if !ok || !strings.HasPrefix(name, "PATCC_") {
			return p, errors.New("the service gives patcc --env with something else than PATCC_NAME=VALUE")
		}
		variables[name] = value
	}
	p.Addr = cmp.Or(p.Addr, variables["PATCC_ADDR"])
	if p.Addr == DefaultAddr {
		p.Addr = ""
	}
	for name, value := range variables {
		if name != "PATCC_ADDR" && value != "" {
			p.Env = append(p.Env, name+"="+value)
		}
	}
	slices.Sort(p.Env)
	return p, nil
}

// page is the address of the page, the default one too.
func (p Params) page() string { return cmp.Or(p.Addr, DefaultAddr) }

// Differences says in what q, the patcc that runs, differs from p, the one that
// is set up. There are none when both start the same patcc. PATH does not
// count, since each terminal has its own. Of a variable only the name is said.
func (p Params) Differences(q Params) []string {
	var all []string
	if p.Exe != q.Exe {
		all = append(all, fmt.Sprintf("the program: %s is set up, %s runs", p.Exe, q.Exe))
	}
	if p.page() != q.page() {
		all = append(all, fmt.Sprintf("the page's address: %s is set up, %s runs", p.page(), q.page()))
	}
	// Only the option is known here: PATCC_WITH_PAT or the saved setting may
	// start Pat without it.
	if p.WithPat && !q.WithPat {
		all = append(all, "Pat is started: with --with-pat in what is set up, not in what runs")
	}
	if !p.WithPat && q.WithPat {
		all = append(all, "Pat is started: with --with-pat in what runs, not in what is set up")
	}
	// An entry that only one of them has is a variable that differs.
	var names []string
	for _, v := range p.Env {
		if !slices.Contains(q.Env, v) {
			names = append(names, variableName(v))
		}
	}
	for _, v := range q.Env {
		if !slices.Contains(p.Env, v) {
			names = append(names, variableName(v))
		}
	}
	slices.Sort(names)
	return append(all, slices.Compact(names)...)
}

// Words says in one line how patcc is started. Of a variable only the name is
// said, and nothing of Pat without the option, since PATCC_WITH_PAT or the saved
// setting may start it all the same.
func (p Params) Words() string {
	s := "page " + p.page()
	if p.WithPat {
		s += ", with Pat"
	}
	var names []string
	for _, v := range p.Env {
		names = append(names, variableName(v))
	}
	if n := len(names); n > 1 {
		names = []string{strings.Join(names[:n-1], ", ") + " and " + names[n-1]}
	}
	if len(names) > 0 {
		s += ", with " + names[0]
	}
	return s
}

func variableName(v string) string {
	name, _, _ := strings.Cut(v, "=")
	return name
}

// refusedVariables names the first variable that the system's service file
// cannot carry, or is nil. carries says whether it can hold a character.
func (p Params) refusedVariables(system string, carries func(rune) bool) error {
	for _, v := range p.Env {
		if !utf8.ValidString(v) || strings.ContainsFunc(v, func(r rune) bool { return !carries(r) }) {
			return fmt.Errorf("%s cannot take the variable %q: it holds a control character or a byte that is no text.\n"+
				"Give it another value and try again.", system, variableName(v))
		}
	}
	return nil
}
