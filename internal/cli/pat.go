package cli

import (
	"fmt"
	"net/http"

	"github.com/AC8L/patcc/internal/service"
)

func runPat(env *Env, args []string) int {
	c := askingCmdline(env, "pat")
	rest, code, ok := c.parse(args, 0, 2)
	if !ok {
		return code
	}
	var sub, name string
	if len(rest) > 0 {
		sub = rest[0]
	}
	switch {
	case sub == "add" && len(rest) == 2 && rest[1] != "":
		name = rest[1]
	case sub == "add":
		return c.usage("add needs the NAME of a radio")
	case len(rest) > 1:
		return c.usage("unexpected argument %q", rest[1])
	case len(rest) == 1 && sub != "start" && sub != "stop" && sub != "apply":
		return c.usage("unknown subcommand %q", sub)
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}

	var pat service.PatView
	switch sub {
	case "":
		var state apiState
		data, err := cl.get("/api/state", &state)
		return c.show(cl, data, err, nil, func() { printPatState(env, state) })

	case "start":
		data, err := cl.do(http.MethodPost, "/api/pat/start", nil)
		return c.show(cl, data, err, &pat, func() { printPat(env, pat) })

	case "stop":
		data, err := c.confirmed(cl, http.MethodPost, "/api/pat/stop", "Stop Pat?", nil)
		return c.show(cl, data, err, &pat, func() { fmt.Fprintln(env.Stdout, "Pat stopped") })

	case "apply":
		data, err := cl.do(http.MethodPost, "/api/pat/apply", nil)
		return c.show(cl, data, err, &pat, func() { fmt.Fprintln(env.Stdout, "Pat reloaded") })
	}

	path, err := radioPath(name, "/pat")
	if err != nil {
		return c.end(err)
	}
	data, err := cl.do(http.MethodPost, path, nil)
	var v service.RadioView
	return c.show(cl, data, err, &v, func() {
		fmt.Fprintf(env.Stdout, "%s: %s\n", v.Name, patText(v.Pat))
	})
}
