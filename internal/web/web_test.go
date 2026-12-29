package web_test

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/web"
)

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := fs.ReadFile(web.Files(), name)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatalf("%s is empty", name)
	}
	return string(data)
}

func TestEmbeddedFiles(t *testing.T) {
	for _, name := range []string{
		"index.html", "app.js", "bindings.js", "patcc.css", "css/style.css", "PAT-LICENSE", "PAT-WEB-LICENSES.md",
		"patcc_logo.svg", "patcc_logo.png", "patcc_logo_192.png", "patcc_icon.png", "manifest.json",
		"fonts/glyphicons-halflings-regular.eot",
		"fonts/glyphicons-halflings-regular.ttf",
		"fonts/glyphicons-halflings-regular.woff",
	} {
		read(t, name)
	}
	if !strings.Contains(read(t, "css/style.css"), "prefers-color-scheme") {
		t.Error("Pat's stylesheet has no dark theme")
	}
	if !strings.Contains(read(t, "PAT-LICENSE"), "Permission is hereby granted") {
		t.Error("PAT-LICENSE is not Pat's licence")
	}
}

func TestIndex(t *testing.T) {
	index := read(t, "index.html")
	for _, want := range []string{
		`href="css/style.css"`, `href="patcc.css"`, `src="app.js"`, `src="bindings.js"`,
		`id="top"`, `id="net-warning"`, `id="no-hamlib"`, `id="radios"`, `id="other-rigs"`,
		`id="add"`, `id="settings"`, `<details id="log" class="panel panel-default" open>`, `</span> Patcc Log</h2>`, `id="top-about"`,
		`id="pat-start"`, `id="pat-stop"`, `id="pat-apply"`,
		// Pat's address is a link while Pat can be opened, and plain text otherwise.
		`<a id="pat-addr-link" target="_blank" rel="noopener" hidden></a>`, `<span id="pat-addr-text"></span>`,
		`<li><a id="menu-stop" href="#"><span class="glyphicon glyphicon-off" aria-hidden="true"></span> Stop patcc</a></li>`,
		`id="status-light"`, `Pat command &amp; control`, `id="action-menu"`, `id="menu-about"`, `id="about"`, `id="version"`,
		`data-over="PATCC_WITH_PAT"`,
		`</span> Patcc Settings</h2>`, `<a id="menu-settings" href="#">Patcc Settings</a>`,
		`<section id="bindings" class="panel panel-default">`, `<h2 class="panel-title">Modem to Radio Bindings</h2>`,
		`<img id="logo" src="patcc_logo.svg"`,
		`<link rel="icon" type="image/svg+xml" href="patcc_logo.svg">`, `<link rel="icon" type="image/png" href="patcc_logo.png">`,
		`<link rel="apple-touch-icon" href="patcc_icon.png">`, `<link rel="manifest" href="manifest.json">`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if strings.Contains(index, "stylesheet;") || strings.Contains(index, `href="PAT-LICENSE"`) {
		t.Error("the About box still tells whose stylesheet the page uses")
	}
	// The Content-Security-Policy of the page allows neither.
	for _, inline := range []string{"<style", "style=", "<script>", "onclick="} {
		if strings.Contains(index, inline) {
			t.Errorf("index.html contains %s", inline)
		}
	}
}

// The page is a client of its own service only, and what the service and Pat
// say goes into it as text.
func TestPageNamesNoHostAndWritesNoHTML(t *testing.T) {
	for _, name := range []string{"index.html", "app.js", "bindings.js", "patcc.css"} {
		text := read(t, name)
		for _, bad := range []string{"http://", "https://", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s contains %s", name, bad)
			}
		}
	}
}

// The picture of patcc: the drawing, the same as PNG for what does not take
// SVG, and the square one that a system cuts to its own shape for an app.
func TestLogo(t *testing.T) {
	drawing := read(t, "patcc_logo.svg")
	for _, bad := range []string{"<text", "<script", "href=", "<style", "style="} {
		if strings.Contains(drawing, bad) {
			t.Errorf("patcc_logo.svg contains %s", bad)
		}
	}
	for name, want := range map[string]struct {
		side   int
		opaque bool
	}{
		"patcc_logo.png":     {512, false},
		"patcc_logo_192.png": {192, false},
		"patcc_icon.png":     {512, true},
	} {
		picture, err := png.Decode(bytes.NewReader([]byte(read(t, name))))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if size := picture.Bounds().Size(); size.X != want.side || size.Y != want.side {
			t.Errorf("%s is %dx%d, want a square of %d", name, size.X, size.Y, want.side)
		}
		// The corner tells the two apart: cut away in the logo, filled in the
		// icon, which the system cuts itself.
		_, _, _, alpha := picture.At(0, 0).RGBA()
		if opaque := alpha == 0xffff; opaque != want.opaque {
			t.Errorf("%s: corner opaque is %v, want %v", name, opaque, want.opaque)
		}
	}
}

// What a browser reads when the page is saved as an app.
func TestManifest(t *testing.T) {
	var manifest struct {
		Name      string `json:"name"`
		ShortName string `json:"short_name"`
		StartURL  string `json:"start_url"`
		Display   string `json:"display"`
		Icons     []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Type    string `json:"type"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}
	text := read(t, "manifest.json")
	if err := json.Unmarshal([]byte(text), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Name != "patcc" || manifest.ShortName != "patcc" || manifest.StartURL != "." || manifest.Display != "standalone" {
		t.Errorf("manifest: %+v", manifest)
	}
	purposes := map[string]bool{}
	for _, icon := range manifest.Icons {
		read(t, icon.Src)
		if icon.Type != "image/png" || icon.Sizes == "" {
			t.Errorf("icon %+v", icon)
		}
		purposes[icon.Purpose] = true
	}
	if !purposes["any"] || !purposes["maskable"] {
		t.Errorf("manifest icons lack a purpose: %+v", manifest.Icons)
	}
	if strings.Contains(text, "://") {
		t.Error("manifest.json names a host")
	}
}

// Where the page shows what patcc carries.
func TestPageNamesCarriedPrograms(t *testing.T) {
	index, script := read(t, "index.html"), read(t, "app.js")
	for _, want := range []string{
		`<dt>Hamlib</dt>`,
		`This radio runs on a Hamlib build that has it before Hamlib's release does.`,
		`id="about-components"`,
		`<p id="find-hamlib-carried" hidden>To use a Hamlib installed on this computer instead, enter its folder.</p>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, want := range []string{"Blank: the Hamlib carried by patcc", "Blank: the Pat carried by patcc",
		"built by: ${c.built_by}", "patcc unpacks them into ${dir}"} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js lacks %s", want)
		}
	}
}

func TestPageHasBindingsSection(t *testing.T) {
	index := read(t, "index.html")
	for _, name := range []string{"index.html", "app.js", "bindings.js"} {
		if strings.Contains(read(t, name), "Under construction") {
			t.Errorf("%s still says Under construction", name)
		}
	}
	for _, id := range []string{"bindings-list", "binding-add-open", "pat-entries"} {
		if !strings.Contains(index, `id="`+id+`"`) {
			t.Errorf("index.html lacks the id %s", id)
		}
	}
}

// Starting with the computer acts at once, so it is not a part of the form that
// "Save settings" sends.
func TestPageHasStartup(t *testing.T) {
	index, script := read(t, "index.html"), read(t, "app.js")
	for _, id := range []string{"startup", "startup-switch", "startup-boot", "startup-now", "startup-differs",
		"startup-again", "startup-refusal", "startup-boot-note", "startup-command", "startup-why", "startup-copy",
		"startup-busy", "startup-error", "startup-unread", "startup-off"} {
		if strings.Count(index, `id="`+id+`"`) != 1 {
			t.Errorf("index.html does not have the id %s once", id)
		}
	}
	form := strings.Index(index, `<form id="settings-form"`)
	block := strings.Index(index, `id="startup"`)
	if form < 0 || block < form {
		t.Fatalf("the form is at %d, the block at %d", form, block)
	}
	between := index[form:block]
	if !strings.Contains(between, "</form>") || strings.Contains(between, "</details>") {
		t.Error("the block is not after the form and in the same section")
	}
	button := regexp.MustCompile(`<button id="startup-switch"[^>]*>`).FindString(index)
	if !strings.Contains(button, `role="switch"`) || !strings.Contains(button, `class="switch"`) {
		t.Errorf("the switch is %s", button)
	}
	// A switch is on or off to a screen reader, so that the level is not known
	// has to be said with it.
	box := regexp.MustCompile(`<input id="startup-boot"[^>]*>`).FindString(index)
	for _, control := range []string{button, box} {
		if !regexp.MustCompile(`aria-describedby="[^"]*\bstartup-unread\b`).MatchString(control) {
			t.Errorf("not described by startup-unread: %s", control)
		}
	}
	for _, want := range []string{"Start patcc with the computer</label>",
		"Also with nobody logged in (a computer with no screen)</label>",
		"What is set up is not the patcc that runs now:", ">Set it up as it runs now</button>",
		"Run this on the computer that patcc runs on:", "This page shows the change once that is done."} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, want := range []string{"Now: off.",
		"This patcc goes on until it is stopped, and does not start by itself again.",
		"; this patcc goes on as it is.", "What is set up could not be read: ", "at boot, with nobody logged in", "next start of the computer",
		"Selected; copy it with the keyboard."} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js lacks %s", want)
		}
	}
}

// The level is read from the system each time that the settings are opened, also
// when an earlier answer is there.
func TestSettingsReadTheLevelWhenOpened(t *testing.T) {
	script := read(t, "app.js")
	for _, c := range []struct{ start, end, want string }{
		{"$('settings').addEventListener('toggle', () => {", "\n  });", "\n    openStartup();"},
		{"\nfunction openStartup() {", "\n}\n", "\n  askStartup();"},
	} {
		_, body, found := strings.Cut(script, c.start)
		body, _, closed := strings.Cut(body, c.end)
		// As a line of its own, it is under no condition.
		if !found || !closed || !strings.Contains(body+"\n", c.want+"\n") {
			t.Errorf("%s lacks the line %q: %q", strings.TrimSpace(c.start), c.want, body)
		}
	}
	// Until the answer is there, an earlier level is not shown and takes no press.
	_, body, _ := strings.Cut(script, "\nfunction openStartup() {")
	body, _, _ = strings.Cut(body, "\n  askStartup();")
	if !strings.Contains(body, "view: null") {
		t.Errorf("openStartup keeps the level of an earlier visit: %q", body)
	}
	// A question that got no answer is asked again.
	if unsettled := regexp.MustCompile(`const unsettled = .*`).FindString(script); !strings.Contains(unsettled, "startup.unanswered") {
		t.Errorf("not asked again without an answer: %q", unsettled)
	}
}

// Without a binding it is no fault that there is no xara, so the reason is red
// only once the script finds a binding.
func TestNoXaraIsRedOnlyWithABinding(t *testing.T) {
	if !strings.Contains(read(t, "index.html"), `<p id="no-xara-reason" class="text-muted">`) {
		t.Error("the reason is not muted at first")
	}
	want := "setClass($('no-xara-reason'), state.bindings.length > 0 ? 'text-danger' : 'text-muted');"
	if !strings.Contains(read(t, "bindings.js"), want) {
		t.Errorf("bindings.js lacks %s", want)
	}
}

// A script that looks up an id the page does not have fails only in a browser.
func TestScriptsFindTheirElements(t *testing.T) {
	index := read(t, "index.html")
	lookup := regexp.MustCompile(`(?:\$\(|getElementById\(|querySelector\()'#?([a-z][a-z0-9-]*)'\)|clone\('([a-z0-9-]+)'\)`)
	for _, name := range []string{"app.js", "bindings.js"} {
		found := lookup.FindAllStringSubmatch(read(t, name), -1)
		if len(found) == 0 {
			t.Errorf("%s looks up no element", name)
		}
		for _, m := range found {
			id := m[1] + m[2]
			// querySelector also takes the name of a kind of element.
			if strings.Contains(m[0], "querySelector('"+id) {
				continue
			}
			if !strings.Contains(index, `id="`+id+`"`) {
				t.Errorf("%s looks up %s, which index.html does not have", name, id)
			}
		}
	}
}
