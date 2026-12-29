package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/install"
	"github.com/AC8L/patcc/internal/service"
)

// trialPage is a page of the program, over a home folder of the test.
type trialPage struct {
	*trial
	t   *testing.T
	url string
}

func newTrialPage(t *testing.T, o options) *trialPage {
	t.Helper()
	o.page = "127.0.0.1:18092"
	tr, err := newTrial(o, t.TempDir(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.svc.Close)
	server := httptest.NewServer(tr.handler())
	t.Cleanup(server.Close)
	return &trialPage{trial: tr, t: t, url: server.URL}
}

// ask gets the view, or first asks for a level.
func (p *trialPage) ask(level install.Level) (v service.StartupView) {
	p.t.Helper()
	resp, err := http.Get(p.url + "/api/startup")
	if level != "" {
		resp, err = http.Post(p.url+"/api/startup", "application/json", strings.NewReader(`{"level":"`+string(level)+`"}`))
	}
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil || resp.StatusCode != http.StatusOK {
		p.t.Fatalf("to %q: status %d, %v", level, resp.StatusCode, err)
	}
	return v
}

func (p *trialPage) at(want install.Level) {
	p.t.Helper()
	if v := p.ask(""); v.Level != want {
		p.t.Errorf("the level is %s, want %s", v.Level, want)
	}
}

func TestServesPage(t *testing.T) {
	p := newTrialPage(t, options{system: "linux"})
	resp, err := http.Get(p.url + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if page, err := io.ReadAll(resp.Body); err != nil || !strings.Contains(string(page), `id="startup"`) {
		t.Errorf("no page: %v", err)
	}
	if v := p.ask(""); v.Level != install.Off || v.Refusal != "" || v.Error != "" || len(v.Differs) != 0 {
		t.Errorf("at first: %+v", v)
	}
}

// The commands that the page shows, and what typing them does.
func TestLinesOnLinux(t *testing.T) {
	p := newTrialPage(t, options{system: "linux", refuseLinger: true})
	p.ask(install.Login)
	if v := p.ask(install.Boot); v.Level != install.Login || !strings.HasPrefix(v.Steps[install.Boot].Command, "sudo ") {
		t.Fatalf("lingering refused: %+v", v)
	}
	if done := p.line("boot"); len(done) == 0 {
		t.Error("boot says nothing")
	}
	p.at(install.Boot)
	if v := p.ask(""); v.Steps[install.Login].Command == "" {
		t.Errorf("no command to login: %+v", v)
	}
	p.line("login")
	p.at(install.Login)
	p.line("off")
	p.at(install.Off)
}

func TestLinesElsewhere(t *testing.T) {
	for _, system := range []string{"darwin", "windows"} {
		p := newTrialPage(t, options{system: system})
		if v := p.ask(""); v.BootRefusal == "" {
			t.Errorf("%s: the boot level is offered", system)
		}
		p.line("login")
		p.at(install.Login)
		if done := strings.Join(p.line("boot"), " "); !strings.Contains(done, "Not offered") {
			t.Errorf("%s: boot: %q", system, done)
		}
		p.at(install.Login)
		p.line("off")
		p.at(install.Off)
	}
}

// The reading fails for a while, and what is set up stays.
func TestUnreadable(t *testing.T) {
	p := newTrialPage(t, options{system: "linux"})
	p.ask(install.Login)
	p.line("unreadable")
	if v := p.ask(""); v.Error == "" {
		t.Errorf("it was read: %+v", v)
	}
	p.line("readable")
	if v := p.ask(""); v.Error != "" || v.Level != install.Login {
		t.Errorf("readable again: %+v", v)
	}
}

func TestUnknownLine(t *testing.T) {
	p := newTrialPage(t, options{system: "linux"})
	if done := p.line("reboot"); len(done) != 1 || !strings.Contains(done[0], "off, login, boot, ") {
		t.Errorf("said %q", done)
	}
	if done := p.line(""); len(done) != 0 {
		t.Errorf("an empty line: %q", done)
	}
	p.at(install.Off)
}

func TestDiffers(t *testing.T) {
	for _, system := range []string{"linux", "darwin", "windows"} {
		p := newTrialPage(t, options{system: system, differs: true})
		if v := p.ask(""); v.Level != install.Login || len(v.Differs) == 0 {
			t.Errorf("%s: %+v", system, v)
		}
		if v := p.ask(install.Login); len(v.Differs) != 0 {
			t.Errorf("%s: set up anew: %+v", system, v)
		}
	}
}

func TestTemp(t *testing.T) {
	p := newTrialPage(t, options{system: "linux", temp: true})
	if v := p.ask(""); v.Level != install.Off || !strings.Contains(v.Refusal, "temporary folder") {
		t.Errorf("view %+v", v)
	}
}

func TestUnknownSystem(t *testing.T) {
	if _, err := newTrial(options{system: "plan9"}, t.TempDir(), io.Discard); err == nil {
		t.Error("plan9 was taken")
	}
}

// Nothing is left behind.
func TestHomeIsRemoved(t *testing.T) {
	var home string
	if err := withHome(func(dir string) error {
		home = dir
		return os.WriteFile(dir+"/x", nil, 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("%s: %v", home, err)
	}
}
