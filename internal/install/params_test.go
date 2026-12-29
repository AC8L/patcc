package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestEnvArguments(t *testing.T) {
	p := Params{Env: []string{"PATCC_A=1", "PATCC_B=two words"}}
	want := []string{"--env", "PATCC_A=1", "--env", "PATCC_B=two words"}
	if got := p.EnvArguments(); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := (Params{}).EnvArguments(); len(got) != 0 {
		t.Errorf("without variables: %q", got)
	}
}

// variables hold what a careless writer or reader of a service file gets wrong.
var variables = []string{
	"PATCC_AMP=a&<b>&amp;",
	"PATCC_BACKSLASH=C:\\new\\",
	"PATCC_DOLLAR=$HOME ${HOME} $$",
	"PATCC_EQUALS=a=b=c",
	"PATCC_LETTER=caf\u00e9",
	"PATCC_LINES=one\ntwo\n[Install]\nExecStart=/bin/false",
	"PATCC_PERCENT=100% %h %%",
	"PATCC_QUOTE=say \"hi\"",
	"PATCC_SINGLE=it's",
	"PATCC_SPACE= two  words ",
	"PATCC_TAB=a\tb",
}

var roundTrips = map[string]Params{
	"plain":        {Exe: "/opt/patcc"},
	"with Pat":     {Exe: "/opt/patcc", WithPat: true, Path: "/usr/local/bin:/usr/bin"},
	"IPv6":         {Exe: "/opt/patcc", Addr: "[fe80::1%en0]:8090", WithPat: true},
	"awkward":      {Exe: "/opt/my apps/a$b 100%/patcc", Addr: "[::1]:9000", Path: "/opt/a b:/usr/bin", Env: variables},
	"only a value": {Exe: "/opt/patcc", Env: []string{"PATCC_STATE_DIR=/srv/ham radio"}},
}

func TestUnitRoundTrip(t *testing.T) {
	for name, p := range roundTrips {
		got, err := ParseUnit(Unit(p))
		if err != nil || !reflect.DeepEqual(got, p) {
			t.Errorf("%s: %v\n got %+v\nwant %+v\n%s", name, err, got, p, Unit(p))
		}
	}
}

func TestPlistRoundTrip(t *testing.T) {
	// A plist is written on macOS only. Elsewhere the test's home folder has
	// that system's separators, as the path of the log in the plist then has.
	for name, p := range roundTrips {
		p.Home = filepath.FromSlash("/home/a b&c")
		got, err := ParsePlist(Plist(p))
		if err != nil || !reflect.DeepEqual(got, p) {
			t.Errorf("%s: %v\n got %+v\nwant %+v\n%s", name, err, got, p, Plist(p))
		}
	}
	p := Params{Exe: "/opt/patcc", Home: filepath.FromSlash("/home/ham"), Env: []string{"PATCC_RETURN=a\r\nb"}}
	if got, err := ParsePlist(Plist(p)); err != nil || !reflect.DeepEqual(got, p) {
		t.Errorf("a carriage return: %v, %+v", err, got)
	}
}

// The round trips show only that writer and reader agree. These are the lines
// as systemd.syntax(7), systemd.exec(5) and systemd.unit(5) have them.
func TestUnitVariables(t *testing.T) {
	s := Unit(Params{Exe: "/opt/patcc", Path: "/usr/bin", Env: variables})
	want := strings.Join([]string{
		`Environment="PATH=/usr/bin"`,
		`Environment="PATCC_AMP=a&<b>&amp;"`,
		`Environment="PATCC_BACKSLASH=C:\\new\\"`,
		`Environment="PATCC_DOLLAR=$HOME ${HOME} $$"`,
		`Environment="PATCC_EQUALS=a=b=c"`,
		`Environment="PATCC_LETTER=café"`,
		`Environment="PATCC_LINES=one\ntwo\n[Install]\nExecStart=/bin/false"`,
		`Environment="PATCC_PERCENT=100%% %%h %%%%"`,
		`Environment="PATCC_QUOTE=say \"hi\""`,
		`Environment="PATCC_SINGLE=it's"`,
		`Environment="PATCC_SPACE= two  words "`,
		"Environment=\"PATCC_TAB=a\tb\"",
		"", "[Install]", "",
	}, "\n")
	if !strings.Contains(s, "\n"+want) {
		t.Errorf("unit:\n%s\nwant in it:\n%s", s, want)
	}
	// The program's line has no ":" for a "$" that is only in a variable.
	hasLines(t, s, `ExecStart="/opt/patcc" http`)
}

func TestPlistVariables(t *testing.T) {
	s := Plist(Params{Exe: "/opt/patcc", Env: []string{"PATCC_A=a&<b>", "PATCC_B=café $x 100%"}})
	const want = `
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATCC_A</key>
		<string>a&amp;&lt;b&gt;</string>
		<key>PATCC_B</key>
		<string>café $x 100%</string>
	</dict>
`
	if !strings.Contains(s, want) {
		t.Errorf("plist:\n%s\nwant in it:%s", s, want)
	}
}

// plutil only reads the file it is given. It is on every Mac.
func TestPlistLint(t *testing.T) {
	plutil, err := exec.LookPath("plutil")
	if err != nil {
		t.Skip("no plutil here")
	}
	file := filepath.Join(t.TempDir(), "patcc.plist")
	if err := os.WriteFile(file, []byte(Plist(roundTrips["awkward"])), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(plutil, "-lint", file).CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
}

func TestFilesWithoutVariablesAreAsBefore(t *testing.T) {
	p := Params{Exe: "/opt/patcc", Addr: "0.0.0.0:8090", WithPat: true, Path: "/usr/local/bin:/usr/bin", Home: "/home/ham"}
	const unit = `[Unit]
Description=patcc, which runs rigctld for Pat

[Service]
ExecStart="/opt/patcc" http -a 0.0.0.0:8090 --with-pat
Restart=on-failure
RestartSec=5
KillMode=process
TimeoutStopSec=45
Environment="PATH=/usr/local/bin:/usr/bin"

[Install]
WantedBy=default.target
`
	if got := Unit(p); got != unit {
		t.Errorf("unit:\n%s\nwant:\n%s", got, unit)
	}
	const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>io.github.ac8l.patcc</string>
	<key>ProgramArguments</key>
	<array>
		<string>/opt/patcc</string>
		<string>http</string>
		<string>-a</string>
		<string>0.0.0.0:8090</string>
		<string>--with-pat</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ExitTimeOut</key>
	<integer>45</integer>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>/usr/local/bin:/usr/bin</string>
	</dict>
	<key>StandardOutPath</key>
	<string>/home/ham/Library/Logs/patcc.log</string>
	<key>StandardErrorPath</key>
	<string>/home/ham/Library/Logs/patcc.log</string>
</dict>
</plist>
`
	const log = "/home/ham/Library/Logs/patcc.log"
	if got := Plist(p); got != strings.ReplaceAll(plist, log, filepath.FromSlash(log)) {
		t.Errorf("plist:\n%s\nwant:\n%s", got, plist)
	}
	// Without a PATH there is no place for variables at all.
	p.Path = ""
	if s := Unit(p) + Plist(p); strings.Contains(s, "Environment") {
		t.Errorf("variables without any:\n%s", s)
	}
}

// unitOf is a unit with these lines under [Service].
func unitOf(lines ...string) string {
	return "[Unit]\nDescription=x\n\n[Service]\n" + strings.Join(lines, "\n") + "\n\n[Install]\nWantedBy=default.target\n"
}

// An older or hand-made file may name the default address, or give the address
// as a variable. It comes back as it does from a running patcc.
func TestParseAddress(t *testing.T) {
	for _, c := range []struct {
		lines []string
		addr  string
	}{
		{[]string{"ExecStart=/opt/patcc http -a 127.0.0.1:8090"}, ""},
		{[]string{"ExecStart=/opt/patcc http", "Environment=PATCC_ADDR=0.0.0.0:9000 PATCC_EMPTY="}, "0.0.0.0:9000"},
		{[]string{"ExecStart=/opt/patcc http", "Environment=PATCC_ADDR=127.0.0.1:8090"}, ""},
		{[]string{"ExecStart=/opt/patcc http", "Environment=PATCC_A=1 PATCC_ADDR=0.0.0.0:9000", "Environment="}, ""},
		{[]string{"ExecStart=/opt/patcc http -a [::1]:1", "Environment=PATCC_ADDR=0.0.0.0:9000"}, "[::1]:1"},
		{[]string{"ExecStart=/opt/patcc http -a 127.0.0.1:8090", "Environment=PATCC_ADDR=0.0.0.0:9000"}, ""},
		{[]string{"ExecStart=/opt/patcc http --env PATCC_ADDR=[::1]:1", "Environment=PATCC_ADDR=0.0.0.0:9000"}, "[::1]:1"},
	} {
		got, err := ParseUnit(unitOf(c.lines...))
		if want := (Params{Exe: "/opt/patcc", Addr: c.addr}); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, %+v", c.lines, err, got)
		}
	}
	s := strings.Replace(Plist(Params{Exe: "/opt/patcc", Home: "/h", Env: []string{"PATCC_X=0.0.0.0:9000"}}), "PATCC_X", "PATCC_ADDR", 1)
	if got, err := ParsePlist(s); err != nil || got.Addr != "0.0.0.0:9000" || len(got.Env) != 0 {
		t.Errorf("plist: %v, %+v", err, got)
	}
}

func TestParseArguments(t *testing.T) {
	want := Params{Addr: "[::1]:9000", WithPat: true, Env: []string{"PATCC_A=1", "PATCC_B=two words"}}
	args := append(append([]string{"http", "--no-window"}, want.Arguments()[1:]...),
		"--env", "PATCC_B=old", "--env", "PATCC_B=two words", "--env", "PATCC_A=1")
	if got, err := parseArguments(args); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v, %+v", err, got)
	}
	for _, args := range [][]string{
		nil, {"radios"}, {"--with-pat", "http"}, {"http", "secret"}, {"http", "--other=secret"},
		{"http", "-a"}, {"http", "--env"}, {"http", "--env", "secret"}, {"http", "--env", "HOME=secret"},
	} {
		if _, err := parseArguments(args); err == nil {
			t.Errorf("%q is taken", args)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: the error holds a value: %v", args, err)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	const start = "ExecStart=/opt/patcc http"
	for name, text := range map[string]string{
		"empty":                     "",
		"no program":                unitOf("Restart=no"),
		"program in another part":   "[Unit]\n" + start + "\n",
		"another command":           unitOf("ExecStart=/bin/sh -c x"),
		"no command":                unitOf("ExecStart=/opt/patcc"),
		"two programs":              unitOf(start, start),
		"runs without rules":        unitOf("ExecStart=-/opt/patcc http"),
		"a variable in the line":    unitOf("ExecStart=/opt/patcc http -a $SECRET"),
		"a specifier":               unitOf(`Environment="PATCC_A=%h/SECRET"`, start),
		"an open quote":             unitOf(start, `Environment="PATCC_A=SECRET`),
		"an unknown escape":         unitOf(start, `Environment="PATCC_A=SECRET\q"`),
		"a line that goes on":       unitOf(start+` \`, "--with-pat"),
		"another variable":          unitOf(start, "Environment=XDG_CONFIG_HOME=SECRET"),
		"no variable":               unitOf(start, "Environment=SECRET"),
		"variables of another file": unitOf(start, "EnvironmentFile=/etc/SECRET"),
	} {
		if p, err := ParseUnit(text); err == nil {
			t.Errorf("unit, %s: taken as %+v", name, p)
		} else if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("unit, %s: the error holds a value: %v", name, err)
		}
	}

	good := Plist(Params{Exe: "/opt/patcc", Path: "/usr/bin", Home: "/h", Env: []string{"PATCC_A=SECRET"}})
	for name, text := range map[string]string{
		"empty":              "",
		"binary":             "bplist00\xd4\x01\x02",
		"cut off":            good[:len(good)/2],
		"cut off in the end": strings.TrimSuffix(good, "</plist>\n"),
		"another command":    strings.Replace(good, "<string>http<", "<string>radios<", 1),
		"no arguments":       strings.Replace(good, "ProgramArguments", "Other", 1),
		"another program":    strings.Replace(good, "<key>RunAtLoad</key>\n\t<true/>", "<key>Program</key><string>/bin/sh</string>", 1),
		"another variable":   strings.Replace(good, "PATCC_A", "XDG_CONFIG_HOME", 1),
		"not a string":       strings.Replace(good, "<string>SECRET</string>", "<true/>", 1),
		"a key with nothing": strings.Replace(good, "<string>SECRET</string>", "", 1),
		"an unknown kind":    strings.Replace(good, "<string>SECRET</string>", "<data>SECRET</data>", 1),
		"not a plist":        "<html><dict></dict></html>",
	} {
		if p, err := ParsePlist(text); err == nil {
			t.Errorf("plist, %s: taken as %+v", name, p)
		} else if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("plist, %s: the error holds a value: %v", name, err)
		}
	}
}

// A variable that a file cannot carry stops the install before anything is
// done, a service that is there included.
func TestInstallRefusesVariables(t *testing.T) {
	stubUser(t)
	for _, c := range []struct {
		variable      string
		darwin, linux bool // whether it is refused there
	}{
		{"PATCC_BAD=SECRET\x00", true, true},
		{"PATCC_BAD=SECRET\x1b[0m", true, true},
		{"PATCC_BAD=SECRET\xff", true, true},
		{"PATCC_BAD=SECRET\uffff", true, true},
		{"PATCC_BAD=SECRET\r", false, true},
		{"PATCC_BAD=SECRET\x7f", false, true},
		{"PATCC_BAD-NAME=SECRET", false, true},
		{"PATCC_BAD=SECRET\t\n\u00e9\ufffd📻", false, false},
	} {
		for goos, refused := range map[string]bool{"darwin": c.darwin, "linux": c.linux} {
			home, r := t.TempDir(), &fakeRunner{}
			p := params
			p.Env = []string{"PATCC_A=1", c.variable}
			messages, err := Install(goos, p, home, r, false)
			if !refused {
				if err != nil {
					t.Errorf("%s, %q: %v", goos, c.variable, err)
				}
				continue
			}
			if err == nil || !strings.Contains(err.Error(), "PATCC_BAD") || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("%s, %q: err %v", goos, c.variable, err)
			}
			if !empty(t, home) || len(r.calls) != 0 || len(messages) != 0 {
				t.Errorf("%s, %q: something was done: %q %q", goos, c.variable, r.calls, messages)
			}
		}
	}
}

func TestDifferences(t *testing.T) {
	base := Params{Exe: "/a/patcc", Path: "/usr/bin", Home: "/home/a",
		Env: []string{"PATCC_PAT_ADDR=SECRET1", "PATCC_STATE_DIR=SECRET2"}}
	for name, c := range map[string]struct {
		change func(*Params)
		want   []string
	}{
		"equal":               {func(p *Params) {}, nil},
		"another PATH":        {func(p *Params) { p.Path = "/bin" }, nil},
		"another home":        {func(p *Params) { p.Home = "/home/b" }, nil},
		"the default address": {func(p *Params) { p.Addr = DefaultAddr }, nil},
		"program": {func(p *Params) { p.Exe = "/b/patcc" },
			[]string{"the program: /a/patcc is set up, /b/patcc runs"}},
		"address": {func(p *Params) { p.Addr = "0.0.0.0:8090" },
			[]string{"the page's address: 127.0.0.1:8090 is set up, 0.0.0.0:8090 runs"}},
		"Pat": {func(p *Params) { p.WithPat = true },
			[]string{"Pat is started: with --with-pat in what runs, not in what is set up"}},
		"another value": {func(p *Params) { p.Env = []string{"PATCC_PAT_ADDR=SECRET1", "PATCC_STATE_DIR=SECRET3"} },
			[]string{"PATCC_STATE_DIR"}},
		"one less": {func(p *Params) { p.Env = p.Env[:1] }, []string{"PATCC_STATE_DIR"}},
		"others":   {func(p *Params) { p.Env = []string{"PATCC_A=SECRET3", "PATCC_PAT_ADDR=SECRET1"} }, []string{"PATCC_A", "PATCC_STATE_DIR"}},
	} {
		q := base
		c.change(&q)
		equal(t, name, base.Differences(q), c.want)
	}
	with, without := base, base
	with.WithPat = true
	equal(t, "Pat no more", with.Differences(without),
		[]string{"Pat is started: with --with-pat in what is set up, not in what runs"})
}

func TestWords(t *testing.T) {
	for want, p := range map[string]Params{
		"page 127.0.0.1:8090":         {Exe: "/opt/patcc"},
		"page 0.0.0.0:8090, with Pat": {Addr: "0.0.0.0:8090", WithPat: true},
		"page 0.0.0.0:8090, with Pat, with PATCC_PAT_ADDR and PATCC_STATE_DIR": {Addr: "0.0.0.0:8090", WithPat: true,
			Env: []string{"PATCC_PAT_ADDR=SECRET", "PATCC_STATE_DIR=SECRET"}},
		"page 127.0.0.1:8090, with Pat, with PATCC_A":                      {WithPat: true, Env: []string{"PATCC_A=1"}},
		"page 127.0.0.1:8090, with Pat, with PATCC_A, PATCC_B and PATCC_C": {WithPat: true, Env: []string{"PATCC_A=1", "PATCC_B=2", "PATCC_C=3"}},
	} {
		if got := p.Words(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
