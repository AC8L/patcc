package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/AC8L/patcc/internal/install"
	"github.com/spf13/pflag"
)

const (
	defaultAddr = install.DefaultAddr

	dialTimeout = 10 * time.Second

	// answerTimeout leaves room for an action. To stop a program can take half a
	// minute, Pat may be away for 10 seconds after a reload, and another action
	// may have to end first.
	answerTimeout = 60 * time.Second

	// maxAnswer bounds what is read of an answer, in bytes: what answers may be
	// another program. The longest answers of patcc are a list of some 300
	// models, 500 events of the log, or 200 lines of a program's output of at
	// most 4096 bytes each, and stay far below it.
	maxAnswer = 16 << 20
)

// address is where the service is, or is to be: the flag, else PATCC_ADDR, else
// the default.
func address(flag string, getenv func(string) string) string {
	return cmp.Or(flag, getenv("PATCC_ADDR"), defaultAddr)
}

// baseURL is the URL of the service at addr. Without a host, as in ":8090", it
// is looked for on this machine.
func baseURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("the address %q is not HOST:PORT", addr)
	}
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(cmp.Or(host, "127.0.0.1"), port)}
	if _, err := url.Parse(u.String()); err != nil {
		return "", fmt.Errorf("the address %q is not HOST:PORT", addr)
	}
	return u.String(), nil
}

// cmdline is the command line of one command.
type cmdline struct {
	env   *Env
	name  string
	flags *pflag.FlagSet

	addr      string
	json, yes bool
}

func newCmdline(env *Env, name string) *cmdline {
	c := &cmdline{env: env, name: name, flags: pflag.NewFlagSet(name, pflag.ContinueOnError)}
	c.flags.SetOutput(io.Discard)
	return c
}

// clientCmdline is newCmdline for a command that talks to the service.
func clientCmdline(env *Env, name string) *cmdline {
	c := newCmdline(env, name)
	c.flags.StringVar(&c.addr, "addr", "", "where the service is")
	c.flags.BoolVar(&c.json, "json", false, "print the service's answer as it is")
	return c
}

// askingCmdline is clientCmdline for a command that may ask before it acts.
func askingCmdline(env *Env, name string) *cmdline {
	c := clientCmdline(env, name)
	c.flags.BoolVar(&c.yes, "yes", false, "answer yes in advance")
	return c
}

// parse reads the flags and returns the other arguments, of which there must be
// from least to most. When it returns false the command ends with code.
func (c *cmdline) parse(args []string, least, most int) (rest []string, code int, ok bool) {
	err := c.flags.Parse(args)
	switch {
	case errors.Is(err, pflag.ErrHelp):
		printHelp(c.env, c.name)
		if flags := c.flags.FlagUsages(); flags != "" {
			fmt.Fprintf(c.env.Stdout, "\n%s", flags)
		}
		return nil, exitDone, false
	case err != nil:
		return nil, c.usage("%v", err), false
	}
	rest = c.flags.Args()
	switch {
	case len(rest) < least:
		return nil, c.usage("an argument is missing"), false
	case len(rest) > most:
		return nil, c.usage("unexpected argument %q", rest[most]), false
	}
	for _, arg := range rest[:least] {
		if arg == "" {
			return nil, c.usage("an argument is empty"), false
		}
	}
	return rest, exitDone, true
}

// usage says what is wrong with the command line.
func (c *cmdline) usage(format string, args ...any) int {
	fmt.Fprintf(c.env.Stderr, "patcc %s: %s\n", c.name, fmt.Sprintf(format, args...))
	return wrongUsage(c.env, c.name)
}

// client talks to a running patcc.
type client struct {
	addr, base string
	http       *http.Client
}

// connect makes the client for this command line; nothing is sent yet.
func (c *cmdline) connect() (client, int, bool) {
	addr := address(c.addr, c.env.Getenv)
	base, err := baseURL(addr)
	if err != nil {
		return client{}, c.usage("%v", err), false
	}
	return newClient(addr, base, answerTimeout), exitDone, true
}

// newClient makes the client for the service at addr, which has the URL base. An
// answer may take as long as limit.
func newClient(addr, base string, limit time.Duration) client {
	return client{addr: addr, base: base, http: &http.Client{
		Timeout: limit,
		// No proxy: patcc is on this machine or its network.
		Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: dialTimeout}).DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // patcc sends none
		},
	}}
}

// errNotRunning means that no connection to the service can be made.
type errNotRunning struct{ addr string }

func (e errNotRunning) Error() string {
	return fmt.Sprintf("patcc is not running at %s. Start it with: patcc http", e.addr)
}

// refusal is an error answer of the service.
type refusal struct{ code, msg string }

func (e refusal) Error() string { return e.msg }

// do sends one request, with body as JSON unless it is nil, and returns the
// body of the answer.
func (c client) do(method, path string, body any) ([]byte, error) {
	var send io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		send = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.base+path, send)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	var network *net.OpError
	switch {
	case errors.As(err, &network) && network.Op == "dial":
		return nil, errNotRunning{c.addr}
	case err != nil:
		return nil, fmt.Errorf("no answer from patcc at %s: %w", c.addr, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, fmt.Errorf("the answer of patcc at %s broke off: %w", c.addr, err)
	}
	if len(data) > maxAnswer {
		return nil, fmt.Errorf("the answer of %s is longer than any of patcc's; is that patcc?", c.addr)
	}
	if resp.StatusCode/100 == 2 {
		return data, nil
	}
	var answer struct {
		Error struct{ Code, Msg string }
	}
	if json.Unmarshal(data, &answer) != nil || answer.Error.Msg == "" {
		return nil, fmt.Errorf("%s answered %q; is that patcc?", c.addr, resp.Status)
	}
	return nil, refusal{answer.Error.Code, answer.Error.Msg}
}

// get reads an answer of the service into what into points to, and returns the
// body as it came.
func (c client) get(path string, into any) ([]byte, error) {
	data, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return data, c.decode(data, into)
}

func (c client) decode(data []byte, into any) error {
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("the answer of %s cannot be read; is that patcc? %w", c.addr, err)
	}
	return nil
}

// radioPath is the path of an action on a radio. A path cannot hold the names
// "." and "..", which no radio has.
func radioPath(name, action string) (string, error) {
	if name == "." || name == ".." {
		return "", noRadio(name)
	}
	return "/api/radios/" + url.PathEscape(name) + action, nil
}

// bindingPath is the path of the binding of a modem and mode to a radio.
func bindingPath(modem, mode, radio string) (string, error) {
	if radio == "." || radio == ".." {
		return "", noRadio(radio)
	}
	return "/api/bindings/" + url.PathEscape(modem) + "/" + url.PathEscape(mode) + "/" + url.PathEscape(radio), nil
}

func noRadio(name string) error { return fmt.Errorf("there is no radio %q", name) }

// isTerminal says whether someone can be asked. It is replaced in tests.
var isTerminal = func(stdin io.Reader) bool {
	f, ok := stdin.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// errDeclined means that the operator did not say yes; it has been explained.
var errDeclined = errors.New("not confirmed")

// confirmed sends a request that the service may want confirmed. If it does,
// its reason is shown and question asked, and the request is sent again with
// the confirmation.
func (c *cmdline) confirmed(cl client, method, path, question string, body any) ([]byte, error) {
	sure := path + "?confirm=1"
	if c.yes {
		return cl.do(method, sure, body)
	}
	data, err := cl.do(method, path, body)
	var refused refusal
	if !errors.As(err, &refused) || refused.code != "needs_confirm" {
		return data, err
	}
	fmt.Fprintln(c.env.Stderr, refused.msg)
	const inAdvance = "Give --yes to answer in advance. Nothing was changed."
	if !isTerminal(c.env.Stdin) {
		fmt.Fprintln(c.env.Stderr, "patcc cannot ask, because standard input is not a terminal. "+inAdvance)
		return nil, errDeclined
	}
	fmt.Fprintf(c.env.Stderr, "%s [y/N] ", question)
	typed, err := bufio.NewReader(c.env.Stdin).ReadString('\n') // no line is no yes
	// Nothing at all to read: Ctrl-D, or /dev/null, which looks like a terminal.
	if typed == "" && errors.Is(err, io.EOF) {
		fmt.Fprintf(c.env.Stderr, "\npatcc got no answer. %s\n", inAdvance)
		return nil, errDeclined
	}
	if answer := strings.ToLower(strings.TrimSpace(typed)); answer != "y" && answer != "yes" {
		fmt.Fprintln(c.env.Stderr, "nothing was changed")
		return nil, errDeclined
	}
	return cl.do(method, sure, body)
}

// end is the exit status after err, which it prints.
func (c *cmdline) end(err error) int {
	switch {
	case err == nil:
		return exitDone
	case !errors.Is(err, errDeclined):
		fmt.Fprintln(c.env.Stderr, err)
	}
	return exitFailed
}

// show prints an answer: as it came with --json, and otherwise as text does it
// with what it holds, read into what into points to.
func (c *cmdline) show(cl client, data []byte, err error, into any, text func()) int {
	switch {
	case err != nil:
		return c.end(err)
	case c.json:
		c.printJSON(data)
		return exitDone
	}
	if into != nil {
		if err := cl.decode(data, into); err != nil {
			return c.end(err)
		}
	}
	text()
	return exitDone
}

// printJSON writes a body as it is, ending in a newline.
func (c *cmdline) printJSON(data []byte) {
	c.env.Stdout.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		fmt.Fprintln(c.env.Stdout)
	}
}
