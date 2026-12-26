package install

import (
	"fmt"
	"path/filepath"
	"strings"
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
	// KillMode=mixed: only patcc is signalled, so that it can unkey each radio
	// before it stops that radio's rigctld.
	return fmt.Sprintf(`[Unit]
Description=patcc, which runs rigctld for Pat

[Service]
ExecStart=%s
Restart=on-failure
RestartSec=5
KillMode=mixed
TimeoutStopSec=%d
%s
[Install]
WantedBy=default.target
`, exec, stopSeconds, environment)
}

func (d *done) installSystemd(p Params, boot bool) error {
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
	d.try("systemctl", "--user", "disable", "--now", unitName)
	was, err := d.remove(unitFile(home))
	if err != nil {
		return err
	}
	d.try("systemctl", "--user", "daemon-reload")
	if !was {
		d.say("nothing was installed: there is no %s", unitFile(home))
	}
	return nil
}
