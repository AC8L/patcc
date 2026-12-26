package install

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const label = "io.github.ac8l.patcc"

func plistFile(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func logFile(home string) string {
	return filepath.Join(home, "Library", "Logs", "patcc.log")
}

// xmlString is s as a <string> element.
func xmlString(s string) string {
	var b strings.Builder
	b.WriteString("<string>")
	xml.EscapeText(&b, []byte(s)) // writing to a Builder cannot fail
	b.WriteString("</string>")
	return b.String()
}

// Plist is the launchd agent. launchd expands no "~", so the log's path is made
// from p.Home.
func Plist(p Params) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	` + xmlString(label) + `
	<key>ProgramArguments</key>
	<array>
`)
	for _, arg := range append([]string{p.Exe}, p.arguments()...) {
		b.WriteString("\t\t" + xmlString(arg) + "\n")
	}
	fmt.Fprintf(&b, `	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ExitTimeOut</key>
	<integer>%d</integer>
`, stopSeconds)
	if p.Path != "" {
		b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n\t\t<key>PATH</key>\n\t\t" +
			xmlString(p.Path) + "\n\t</dict>\n")
	}
	log := xmlString(logFile(p.Home))
	b.WriteString("\t<key>StandardOutPath</key>\n\t" + log +
		"\n\t<key>StandardErrorPath</key>\n\t" + log + "\n</dict>\n</plist>\n")
	return b.String()
}

// domain is the launchd domain of the logged-in user.
func domain() string { return "gui/" + strconv.Itoa(userID()) }

func (d *done) installLaunchd(p Params, boot bool) error {
	if boot {
		d.say("--boot is for Linux; on macOS patcc starts when you log in")
	}
	file := plistFile(p.Home)
	replacing := exists(file)
	if replacing {
		d.try("launchctl", "bootout", domain()+"/"+label)
	}
	// launchd makes the log, but not surely its folder.
	if err := os.MkdirAll(filepath.Dir(logFile(p.Home)), 0o755); err != nil {
		return err
	}
	if err := d.write(file, Plist(p)); err != nil {
		return err
	}
	err := d.run("launchctl", "bootstrap", domain(), file)
	if err != nil && replacing {
		err = fmt.Errorf("%w\nThe patcc that was running may still be stopping; "+
			"run patcc install again in a minute.", err)
	}
	return err
}

func (d *done) uninstallLaunchd(home string) error {
	d.try("launchctl", "bootout", domain()+"/"+label)
	was, err := d.remove(plistFile(home))
	if err == nil && !was {
		d.say("nothing was installed: there is no %s", plistFile(home))
	}
	return err
}
