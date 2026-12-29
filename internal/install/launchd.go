package install

import (
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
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
func xmlString(s string) string { return xmlElement("string", s) }

// xmlElement is an element that holds the text s. The plist is XML, so "&", "<"
// and ">" are escaped. EscapeText writes quotes, tabs and line breaks as
// numbers, which XML reads back as the same characters; a carriage return
// would otherwise be read as a line break. Nothing else has a meaning to
// launchd: it expands neither "$" nor "%".
func xmlElement(name, s string) string {
	var b strings.Builder
	b.WriteString("<" + name + ">")
	xml.EscapeText(&b, []byte(s)) // writing to a Builder cannot fail
	b.WriteString("</" + name + ">")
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
	for _, arg := range append([]string{p.Exe}, p.Arguments()...) {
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
	var variables []string
	if p.Path != "" {
		variables = append(variables, "PATH="+p.Path)
	}
	variables = append(variables, p.Env...)
	if len(variables) > 0 {
		b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
		for _, v := range variables {
			name, value, _ := strings.Cut(v, "=")
			b.WriteString("\t\t" + xmlElement("key", name) + "\n\t\t" + xmlString(value) + "\n")
		}
		b.WriteString("\t</dict>\n")
	}
	log := xmlString(logFile(p.Home))
	b.WriteString("\t<key>StandardOutPath</key>\n\t" + log +
		"\n\t<key>StandardErrorPath</key>\n\t" + log + "\n</dict>\n</plist>\n")
	return b.String()
}

// ParsePlist reads back what Plist wrote. A plist that starts anything else, or
// in a way that Params cannot say, is an error.
func ParsePlist(text string) (Params, error) {
	if strings.HasPrefix(text, "bplist") {
		return Params{}, errors.New("the plist is a binary one, which patcc does not write")
	}
	root, err := readPlist(text)
	if err != nil {
		return Params{}, err
	}
	// launchd would run this one in place of the first of ProgramArguments.
	if _, ok := root["Program"]; ok {
		return Params{}, errors.New("the plist has Program, which patcc does not write")
	}
	list, _ := root["ProgramArguments"].([]any)
	var command []string
	for _, v := range list {
		word, ok := v.(string)
		if !ok {
			return Params{}, errors.New("the plist has an argument that is no string")
		}
		command = append(command, word)
	}
	if len(command) == 0 {
		return Params{}, errors.New("the plist starts no program")
	}
	var environment []string
	if v, ok := root["EnvironmentVariables"]; ok {
		variables, ok := v.(map[string]any)
		if !ok {
			return Params{}, errors.New("the plist's EnvironmentVariables are no dictionary")
		}
		for name, v := range variables {
			value, ok := v.(string)
			if !ok {
				return Params{}, fmt.Errorf("the plist's variable %s is no string", name)
			}
			environment = append(environment, name+"="+value)
		}
	}
	p, err := startedWith(command[1:], environment)
	if err != nil {
		return Params{}, err
	}
	p.Exe = command[0]
	// The home folder is in the plist only as a part of the log's path.
	log, _ := root["StandardOutPath"].(string)
	if home, ok := strings.CutSuffix(log, string(filepath.Separator)+logFile("")); ok {
		p.Home = home
	}
	return p, nil
}

// errPlist is the error of a text that is no plist. What the XML reader says is
// left out, since it may quote the text.
var errPlist = errors.New("the plist cannot be read: it is cut off, or not a plist")

// readPlist reads the dictionary that a plist in XML holds.
func readPlist(text string) (map[string]any, error) {
	d := xml.NewDecoder(strings.NewReader(text))
	start, err := nextElement(d)
	if err != nil || start == nil || start.Name.Local != "plist" {
		return nil, errPlist
	}
	if start, err = nextElement(d); err != nil || start == nil {
		return nil, errPlist
	}
	value, err := plistValue(d, *start)
	if err != nil {
		return nil, err
	}
	root, ok := value.(map[string]any)
	if !ok {
		return nil, errPlist
	}
	if start, err = nextElement(d); err != nil || start != nil { // </plist>
		return nil, errPlist
	}
	if _, err = nextElement(d); err != io.EOF {
		return nil, errPlist
	}
	return root, nil
}

// nextElement is the start of the next element, or nil when the element around
// it ends first. Text between elements is an error, unless it is only space.
func nextElement(d *xml.Decoder) (*xml.StartElement, error) {
	for {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch token := token.(type) {
		case xml.StartElement:
			return &token, nil
		case xml.EndElement:
			return nil, nil
		case xml.CharData:
			if strings.TrimSpace(string(token)) != "" {
				return nil, errPlist
			}
		}
	}
}

// plistValue reads the element that begins with start: a string, an int64, a
// bool, a []any or a map[string]any.
func plistValue(d *xml.Decoder, start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "string", "integer":
		var text string
		if err := d.DecodeElement(&text, &start); err != nil {
			return nil, errPlist
		}
		if start.Name.Local == "string" {
			return text, nil
		}
		n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
		if err != nil {
			return nil, errPlist
		}
		return n, nil
	case "true", "false":
		if err := d.Skip(); err != nil {
			return nil, errPlist
		}
		return start.Name.Local == "true", nil
	case "array":
		list := []any{}
		for {
			item, err := nextElement(d)
			if err != nil {
				return nil, errPlist
			}
			if item == nil {
				return list, nil
			}
			value, err := plistValue(d, *item)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}
	case "dict":
		dict := map[string]any{}
		for {
			item, err := nextElement(d)
			if err != nil {
				return nil, errPlist
			}
			if item == nil {
				return dict, nil
			}
			var key string
			if item.Name.Local != "key" || d.DecodeElement(&key, item) != nil {
				return nil, errPlist
			}
			if item, err = nextElement(d); err != nil || item == nil {
				return nil, errPlist
			}
			value, err := plistValue(d, *item)
			if err != nil {
				return nil, err
			}
			dict[key] = value
		}
	}
	return nil, errors.New("the plist holds a kind of value that patcc does not write")
}

// refusedByPlist names a variable that the plist cannot carry, or is nil. XML
// 1.0 has no way to write these characters, not even as numbers, and EscapeText
// would put another one in their place.
func refusedByPlist(p Params) error {
	return p.refusedVariables("launchd", func(r rune) bool {
		return r == '\t' || r == '\n' || r == '\r' || r >= ' ' && r != 0xfffe && r != 0xffff
	})
}

// domain is the launchd domain of the logged-in user.
func domain() string { return "gui/" + strconv.Itoa(userID()) }

// unload boots the agent out. launchctl fails that also when the agent is not
// loaded, so after a failure it is asked whether it still has the agent: only
// then is it an error.
func (d *done) unload() error {
	target := domain() + "/" + label
	out, err := d.runner.Run("launchctl", "bootout", target)
	if err == nil {
		d.say("ran: launchctl bootout %s", target)
		return nil
	}
	reason := cmp.Or(strings.TrimSpace(out), err.Error())
	d.say("ran: launchctl bootout %s (it failed: %s)", target, reason)
	if _, printErr := d.runner.Run("launchctl", "print", target); printErr != nil {
		d.say("ran: launchctl print %s (it failed, so the agent is not loaded)", target)
		return nil
	}
	d.say("ran: launchctl print %s", target)
	return fmt.Errorf("launchctl bootout %s: %w\n%s\nThe agent is still loaded and patcc may be running; "+
		"the file was left as it is. Try again in a minute.", target, err, reason)
}

// loaded says whether launchd has the agent. Only a yes is something done on
// the way to another command, so only that is said.
func (d *done) loaded() bool {
	target := domain() + "/" + label
	if _, err := d.runner.Run("launchctl", "print", target); err != nil {
		return false
	}
	d.say("ran: launchctl print %s", target)
	return true
}

func (d *done) installLaunchd(p Params, boot bool) error {
	if err := refusedByPlist(p); err != nil {
		return err
	}
	if boot {
		d.say("--boot is for Linux; on macOS patcc starts when you log in")
	}
	file := plistFile(p.Home)
	replacing := exists(file)
	if replacing {
		if err := d.unload(); err != nil {
			return err
		}
	}
	// launchd makes the log, but not surely its folder.
	if err := os.MkdirAll(filepath.Dir(logFile(p.Home)), 0o755); err != nil {
		return err
	}
	if err := d.write(file, Plist(p)); err != nil {
		return err
	}
	err := d.run("launchctl", "bootstrap", domain(), file)
	// An agent can be loaded with no file, as after it was switched off on the
	// page. launchd takes no second one, so that one has to go first.
	if err != nil && !replacing && d.loaded() {
		if err := d.unload(); err != nil {
			return err
		}
		replacing = true
		err = d.run("launchctl", "bootstrap", domain(), file)
	}
	if err != nil && replacing {
		err = fmt.Errorf("%w\nThe patcc that was running may still be stopping; "+
			"run patcc install again in a minute.", err)
	}
	return err
}

func (d *done) uninstallLaunchd(home string) error {
	file := plistFile(home)
	if !exists(file) {
		d.try("launchctl", "bootout", domain()+"/"+label)
		d.say("nothing was installed: there is no %s", file)
		return nil
	}
	if err := d.unload(); err != nil {
		return err
	}
	return d.remove(file)
}

// launchdDomain is the operator's domain, also when an administrator acts for
// the operator.
func (m Machine) launchdDomain() string { return "gui/" + m.User.ID }

// readLaunchd is Machine.Read on macOS.
func (m Machine) readLaunchd() (Status, error) {
	status := Status{Level: Off}
	file := plistFile(m.Home)
	if !exists(file) || m.agentOff() {
		return status, nil
	}
	status.Level = Login
	// An agent that patcc did not write is started all the same, so that it
	// cannot be read is no error.
	if text, err := os.ReadFile(file); err == nil {
		if p, err := ParsePlist(string(text)); err == nil {
			status.SetUp = &p
		}
	}
	return status, nil
}

// agentOff says whether launchd names the agent as switched off: launchd then
// does not load it, though its file is there. When launchd cannot be asked, the
// file alone decides.
func (m Machine) agentOff() bool {
	out, err := m.Runner.Run("launchctl", "print-disabled", m.launchdDomain())
	if err != nil {
		return false
	}
	for line := range strings.Lines(out) {
		// The quotes are part of the comparison, so that a service whose name
		// only begins with patcc's is not taken for it.
		name, value, _ := strings.Cut(strings.TrimSpace(line), " => ")
		if name == `"`+label+`"` {
			return value == "disabled" || value == "true" // macOS has used both
		}
	}
	return false
}

// armLaunchd is Machine.Arm on macOS. It loads nothing: launchd reads the
// folder of agents when the operator next logs in.
func (d *done) armLaunchd(m Machine, p Params, to Level) error {
	if to == Boot {
		return errors.New(m.BootRefusal())
	}
	if m.Admin {
		return notAsAdmin(m)
	}
	if err := refusedByPlist(p); err != nil {
		return err
	}
	off := m.agentOff()
	// launchd makes the log, but not surely its folder.
	if err := os.MkdirAll(filepath.Dir(logFile(p.Home)), 0o755); err != nil {
		return err
	}
	if err := d.write(plistFile(p.Home), Plist(p)); err != nil {
		return err
	}
	if off {
		return d.run("launchctl", "enable", m.launchdDomain()+"/"+label)
	}
	return nil
}

// disarmLaunchd is Machine.Disarm on macOS. The agent stays loaded until the
// operator logs out: to unload it would stop the patcc that runs. launchd starts
// that one again only if it ends with an error.
func (d *done) disarmLaunchd(m Machine) error {
	if m.Admin {
		return notAsAdmin(m)
	}
	file := plistFile(m.Home)
	if !exists(file) {
		d.say("nothing was set up: there is no %s", file)
		return nil
	}
	return d.remove(file)
}
