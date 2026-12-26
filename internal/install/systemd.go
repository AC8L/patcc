package install

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

const unitName = "patcc.service"

func unitFile(home string) string {
	return filepath.Join(home, ".config", "systemd", "user", unitName)
}

// In a quoted value systemd reads C escapes, and "%" starts a specifier.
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
	for _, arg := range p.arguments() {
		command = append(command, argument(arg))
	}
	exec := strings.Join(command, " ")
	// ":" keeps systemd from taking "$" for the start of a variable.
	if strings.Contains(exec, "$") {
		exec = ":" + exec
	}
	environment := ""
	if p.Path != "" {
		environment = "Environment=" + quote("PATH="+p.Path) + "\n"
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

func (d *done) installSystemd(p Params, boot bool) error {
	if err := refusedPath(p.Exe); err != nil {
		return err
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
		d.say("patcc starts when you log in. On a machine where nobody logs in, " +
			"such as a Raspberry Pi with no screen, run: patcc install --boot")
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

// refusedPath says why systemd would not run the program at exe, or nil. It
// refuses these characters however they are quoted.
func refusedPath(exe string) error {
	if strings.ContainsAny(exe, `"'\`) || strings.IndexFunc(exe, unicode.IsControl) >= 0 {
		return fmt.Errorf("systemd cannot run a program whose path holds a quote (\" or '), "+
			"a backslash or a control character: %q\nMove patcc to another folder and run install from there.", exe)
	}
	return nil
}
