package install

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const unitName = "patcc.service"

func unitFile(home string) string {
	return filepath.Join(home, ".config", "systemd", "user", unitName)
}

// In a quoted value systemd reads C escapes, so "\", the quote that would end
// the value and the line breaks that would end the line are written as such
// (systemd.syntax(7)). "%" starts a specifier, also inside quotes, and is
// doubled (systemd.unit(5)). "$" is left alone: it has no meaning in
// Environment= (systemd.exec(5)), and Unit deals with it in ExecStart=.
var unitEscapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "\n", `\n`, "\r", `\r`)

func quote(s string) string { return `"` + unitEscapes.Replace(s) + `"` }

// argument is s as one argument of ExecStart, quoted if it needs it.
func argument(s string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			strings.ContainsRune("-_./:[]", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !plain(r) }) < 0 {
		return s
	}
	return quote(s)
}

// Unit is the systemd user unit.
func Unit(p Params) string {
	command := []string{quote(p.Exe)}
	for _, arg := range p.Arguments() {
		command = append(command, argument(arg))
	}
	exec := strings.Join(command, " ")
	// ":" keeps systemd from taking "$" for the start of a variable.
	if strings.Contains(exec, "$") {
		exec = ":" + exec
	}
	// The quotes are around the whole assignment, so that a space does not begin
	// another one.
	environment := ""
	if p.Path != "" {
		environment = "Environment=" + quote("PATH="+p.Path) + "\n"
	}
	for _, v := range p.Env {
		environment += "Environment=" + quote(v) + "\n"
	}
	// KillMode=process: at a stop only patcc is signalled, and it unkeys each radio
	// before it stops that radio's rigctld. When patcc has died unexpectedly, its
	// programs stay; at its next start it unkeys and stops each rigctld that was
	// left, and leaves Pat running.
	return fmt.Sprintf(`[Unit]
Description=patcc, which runs rigctld for Pat

[Service]
ExecStart=%s
Restart=on-failure
RestartSec=5
KillMode=process
TimeoutStopSec=%d
%s
[Install]
WantedBy=default.target
`, exec, stopSeconds, environment)
}

// ParseUnit reads back what Unit wrote. A unit that starts anything else, or in
// a way that Params cannot say, is an error; a changed RestartSec is none.
func ParseUnit(text string) (Params, error) {
	var section string
	var command, environment []string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.Trim(line, " \t\r")
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasSuffix(line, `\`) {
			return Params{}, errors.New("the unit has a line that goes on in the next one, which patcc does not write")
		}
		if line[0] == '[' {
			section = line
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		key, value = strings.TrimRight(key, " \t"), strings.TrimLeft(value, " \t")
		if section != "[Service]" {
			continue
		}
		switch key {
		case "ExecStart":
			if command != nil {
				return Params{}, errors.New("the unit has more than one ExecStart")
			}
			// Of the marks before a program only ":" is patcc's. Without it systemd
			// puts variables in place of "$".
			line, literal := strings.CutPrefix(value, ":")
			words, err := unitWords(line)
			if err != nil {
				return Params{}, err
			}
			if len(words) == 0 || !strings.HasPrefix(words[0], "/") {
				return Params{}, errors.New("the unit's ExecStart does not begin with the full path of a program")
			}
			if !literal && strings.Contains(line, "$") {
				return Params{}, errors.New("the unit's ExecStart holds a variable")
			}
			command = words
		case "Environment":
			words, err := unitWords(value)
			if err != nil {
				return Params{}, err
			}
			if len(words) == 0 { // an empty one takes back those before it
				environment = nil
			}
			environment = append(environment, words...)
		case "EnvironmentFile", "PassEnvironment", "UnsetEnvironment":
			return Params{}, fmt.Errorf("the unit has %s, which patcc does not write", key)
		}
	}
	if command == nil {
		return Params{}, errors.New("the unit starts no program")
	}
	p, err := startedWith(command[1:], environment)
	if err != nil {
		return Params{}, err
	}
	p.Exe = command[0]
	return p, nil
}

// unitWords splits a value into its words as systemd does: quotes hold a word
// together, C escapes are read, and then "%%" is a "%". The escapes by number
// and the specifiers, which patcc does not write, are errors.
func unitWords(s string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	var quoted rune // the quote that is open, or 0
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quoted == 0 && (r == ' ' || r == '\t'):
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
			continue
		case quoted == 0 && (r == '"' || r == '\''):
			quoted = r
		case r == quoted:
			quoted = 0
		case r == '\\' || r == '%':
			i++
			if i == len(runes) {
				return nil, fmt.Errorf("the unit has a value that ends in %q", r)
			}
			meant := '%'
			if r == '\\' {
				meant = unitUnescaped[runes[i]]
			} else if runes[i] != '%' {
				return nil, errors.New("the unit has a value with a specifier of systemd's")
			}
			if meant == 0 {
				return nil, errors.New("the unit has a value with an escape that patcc does not write")
			}
			word.WriteRune(meant)
		default:
			word.WriteRune(r)
		}
		inWord = true
	}
	if quoted != 0 {
		return nil, errors.New("the unit has a quote that is not closed")
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

// unitUnescaped is what the letter after a "\" stands for.
var unitUnescaped = map[rune]rune{'\\': '\\', '"': '"', '\'': '\'', 'n': '\n', 'r': '\r', 't': '\t', 's': ' '}

func (d *done) installSystemd(p Params, boot bool) error {
	if err := refusedPath(p.Exe); err != nil {
		return err
	}
	if err := refusedByUnit(p); err != nil {
		return err
	}
	if boot && p.AppImage {
		d.say("%s", Machine{GOOS: "linux", AppImage: true}.BootRefusal())
		boot = false
	}
	file := unitFile(p.Home)
	replacing := exists(file)
	if err := d.write(file, Unit(p)); err != nil {
		return err
	}
	if err := d.run("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	if err := d.run("systemctl", "--user", "enable", "--now", unitName); err != nil {
		return err
	}
	if replacing {
		d.say("A patcc that was already running goes on as before. To start it anew: systemctl --user restart %s", unitName)
	}
	if !boot {
		text := "patcc starts when you log in."
		if !p.AppImage {
			text += " On a machine where nobody logs in, such as a Raspberry Pi with no screen, run: patcc install --boot"
		}
		d.say("%s", text)
		return nil
	}
	args := []string{"enable-linger"}
	if name := userName(); name != "" { // without one, it is the caller's
		args = append(args, name)
	}
	return d.run("loginctl", args...)
}

func (d *done) uninstallSystemd(home string) error {
	file := unitFile(home)
	disable := []string{"--user", "disable", "--now", unitName}
	if !exists(file) {
		d.try("systemctl", disable...)
		d.try("systemctl", "--user", "daemon-reload")
		d.say("nothing was installed: there is no %s", file)
		return nil
	}
	// The file stays if this fails, so that uninstall can be run again.
	if err := d.run("systemctl", disable...); err != nil {
		return err
	}
	if err := d.remove(file); err != nil {
		return err
	}
	return d.run("systemctl", "--user", "daemon-reload")
}

// readSystemd is Machine.Read on Linux.
func (m Machine) readSystemd() (Status, error) {
	status := Status{Level: Off}
	file := unitFile(m.Home)
	if exists(file) {
		on, err := m.unitEnabled()
		if err != nil {
			return Status{}, err
		}
		if on {
			status.Level = Login
			// A unit that patcc did not write is started all the same, so that it
			// cannot be read is no error.
			if text, err := os.ReadFile(file); err == nil {
				if p, err := ParseUnit(string(text)); err == nil {
					status.SetUp = &p
				}
			}
		}
	}
	if m.lingers() {
		if status.Level == Login {
			status.Level = Boot
		} else {
			// Who turned it on is not known, and to end it may end the patcc that runs.
			status.Note = "Lingering is on for your user. This turns it off: loginctl disable-linger. " +
				"That ends what runs for you without a login, patcc too if it was started that way."
		}
	}
	return status, nil
}

// unitEnabled asks systemd whether it starts the unit. The answer is in the
// words: the exit status is a failure for "disabled" too.
func (m Machine) unitEnabled() (bool, error) {
	args := []string{"--user", "is-enabled", unitName}
	out, err := m.Runner.Run("systemctl", args...)
	for line := range strings.Lines(out) {
		switch strings.TrimSpace(line) {
		case "enabled":
			return true, nil
		case "disabled":
			return false, nil
		}
	}
	words := strings.TrimSpace(out)
	if words == "" && err != nil {
		words = err.Error()
	}
	return false, fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), cmp.Or(words, "no answer"))
}

// lingers says whether systemd runs the operator's services with nobody logged
// in. loginctl fails for a user who is not logged in and does not linger.
func (m Machine) lingers() bool {
	out, err := m.Runner.Run("loginctl", append(m.ofUser("show-user"), "--property=Linger")...)
	if err != nil {
		return false
	}
	for line := range strings.Lines(out) {
		if strings.TrimSpace(line) == "Linger=yes" {
			return true
		}
	}
	return false
}

// ofUser are the arguments of loginctl with the operator's name after them.
// Without a name, loginctl takes the caller.
func (m Machine) ofUser(args ...string) []string {
	if m.User.Name != "" {
		args = append(args, m.User.Name)
	}
	return args
}

// armSystemd is Machine.Arm on Linux.
func (d *done) armSystemd(m Machine, p Params, to Level) error {
	if text := m.BootRefusal(); to == Boot && text != "" {
		return errors.New(text)
	}
	file := unitFile(m.Home)
	if m.Admin {
		// "systemctl --user" would reach the administrator's own services.
		if to != Boot {
			return notAsAdmin(m)
		}
		if !exists(file) {
			return fmt.Errorf("patcc is not set up to start for the user %s: there is no %s", m.User.Name, file)
		}
		return d.run("loginctl", m.ofUser("enable-linger")...)
	}
	if err := refusedPath(p.Exe); err != nil {
		return err
	}
	if err := refusedByUnit(p); err != nil {
		return err
	}
	if err := d.write(file, Unit(p)); err != nil {
		return err
	}
	if err := d.run("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	if err := d.run("systemctl", "--user", "enable", unitName); err != nil {
		return err
	}
	if to == Login {
		if m.EndLinger {
			return d.endLinger(m)
		}
		if m.lingers() {
			text := "Lingering is on for your user, so patcc also starts with nobody logged in."
			if m.AppImage {
				text += " That has not been shown to work for an AppImage."
			}
			d.say("%s", text)
		}
		return nil
	}
	if m.lingers() {
		return nil
	}
	return d.askLinger(m, p)
}

// askLinger turns lingering on. Some systems want an administrator's password
// for it. patcc never asks for one, so the operator then gets the command.
func (d *done) askLinger(m Machine, p Params) error {
	args := m.ofUser("--no-ask-password", "enable-linger")
	line := strings.Join(append([]string{"loginctl"}, args...), " ")
	out, err := d.runner.Run("loginctl", args...)
	if err != nil {
		d.say("ran: %s (failed)", line)
		return &ByHand{Step{
			Command: shellLine("sudo", p.Exe, "install", "--boot", "--user", m.User.Name),
			Why: "The system did not let patcc turn lingering on for your user: " +
				cmp.Or(strings.TrimSpace(out), err.Error()),
		}}
	}
	d.say("ran: %s", line)
	return nil
}

// endLinger turns lingering off. Where the system refuses it, the operator gets
// the command.
func (d *done) endLinger(m Machine) error {
	args := m.ofUser("disable-linger")
	if err := d.run("loginctl", args...); err != nil {
		return &ByHand{Step{
			Command: shellLine(append([]string{"sudo", "loginctl"}, args...)...),
			Why:     "The system did not let patcc turn lingering off for your user: " + err.Error(),
		}}
	}
	return nil
}

// disarmSystemd is Machine.Disarm on Linux.
func (d *done) disarmSystemd(m Machine) error {
	if m.Admin {
		return notAsAdmin(m)
	}
	file := unitFile(m.Home)
	if !exists(file) {
		d.say("nothing was set up: there is no %s", file)
		return nil
	}
	// The file stays. Without it systemd would forget KillMode=process and the
	// time to stop of the patcc that runs now, and at a logout would kill rigctld
	// before patcc can unkey the radio.
	return d.run("systemctl", "--user", "disable", unitName)
}

func notAsAdmin(m Machine) error {
	return fmt.Errorf("an administrator cannot change this for the user %s: run it as that user, without sudo", m.User.Name)
}

// refusedPath is ProgramRefusal as an error of the command line, or nil.
func refusedPath(exe string) error {
	if text := (Machine{GOOS: "linux"}).ProgramRefusal(exe); text != "" {
		return errors.New(text + "\nMove patcc to another folder and run install from there.")
	}
	return nil
}

// refusedByUnit names a variable that systemd would leave out, or is nil.
// systemd passes over an assignment whose name has other characters than
// letters, digits and "_" (systemd.exec(5)), or whose value is not UTF-8. Older
// versions, such as Debian 11's, do so too when the value holds a control
// character other than a tab or a line break. Its UTF-8 check also refuses the
// code points that Unicode keeps for no character.
func refusedByUnit(p Params) error {
	for _, v := range p.Env {
		name := variableName(v)
		if strings.ContainsFunc(name, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_')
		}) {
			return fmt.Errorf("systemd cannot take the variable %q: its name holds something else than "+
				"letters, digits and \"_\".", name)
		}
	}
	return p.refusedVariables("systemd", func(r rune) bool {
		return r == '\t' || r == '\n' ||
			r >= ' ' && r != 0x7f && !(r >= 0xfdd0 && r <= 0xfdef) && r&0xfffe != 0xfffe
	})
}
