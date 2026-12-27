package patapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/patapi"
)

const cfg0 = `{"mycall":"N0CALL","secure_login_password":"hunter2","locator":"JO59jw",
 "http_addr":"127.0.0.1:1","gpsd":{"enable_http":false,"addr":"localhost:2947"},
 "hamlib_rigs":{"Shack SDR":{"address":"192.168.1.20:4532","network":"tcp","VFO":""}},
 "varahf":{"addr":"localhost:8300","bandwidth":2300,"rig":"Shack SDR","ptt_ctrl":false},
 "ardop":{"addr":"localhost:8515","rig":""},"some_future_field":{"x":1.50}}`

var ctx = context.Background()

// pretend starts a pretend Pat holding configJSON and returns a client for it.
func pretend(t *testing.T, configJSON string) (*fakepat.Server, patapi.Client) {
	t.Helper()
	s := fakepat.New(configJSON)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, patapi.Client{Base: srv.URL}
}

func get(t *testing.T, client patapi.Client) patapi.Config {
	t.Helper()
	c, err := client.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func put(t *testing.T, client patapi.Client, c patapi.Config) {
	t.Helper()
	if err := client.PutConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
}

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"localhost:9":   "http://localhost:9",
		":9":            "http://localhost:9",
		"http://h:9/":   "http://h:9",
		"https://h:9":   "https://h:9",
		"http://:9/":    "http://localhost:9",
		"[::1]:9":       "http://[::1]:9",
		" localhost:9 ": "http://localhost:9",
		"h:65535":       "http://h:65535",
		"http://h":      "http://h",
	} {
		got, err := patapi.Normalize(in)
		if err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "  ", "http://", "http://h:9/api", "h:9//", "ftp://h:9",
		"http://h:9?x=1", "http://h:9#x", "http://u@h:9", "h:port",
		"localhost:99999", "localhost:65536", "localhost:0", "[::1]:99999"} {
		if got, err := patapi.Normalize(in); err == nil {
			t.Errorf("Normalize(%q) = %q, want an error", in, got)
		}
	}
}

func TestSetRigKeepsEverythingElse(t *testing.T) {
	s, client := pretend(t, cfg0)
	c := get(t, client)
	c.SetRig("QMX+", "127.0.0.1:4532")
	put(t, client, c)

	// The whole stored config is the original plus the one new rig: the
	// password that came as "[REDACTED]", the unknown field, the numbers.
	want := decode(t, cfg0)
	want["hamlib_rigs"].(map[string]any)["QMX+"] = map[string]any{
		"network": "tcp", "address": "127.0.0.1:4532", "VFO": "",
	}
	if got := s.Stored(); !reflect.DeepEqual(got, want) {
		t.Errorf("stored = %#v\nwant %#v", got, want)
	}
}

func TestSetRigVFO(t *testing.T) {
	c := patapi.Config(decode(t, cfg0))
	c.SetRigVFO("QMX+", "127.0.0.1:4532", "B")
	want := patapi.Rig{Name: "QMX+", Network: "tcp", Address: "127.0.0.1:4532", VFO: "B"}
	if rig, ok := c.Rig("QMX+"); !ok || rig != want {
		t.Errorf("rig %+v, %v", rig, ok)
	}
	if got := c["hamlib_rigs"].(map[string]any)["QMX+"].(map[string]any)["VFO"]; got != "B" {
		t.Errorf("VFO written as %v", got)
	}
}

func TestNumbersGoBackAsWritten(t *testing.T) {
	const numbers = `{"big":9007199254740993,"exp":1E+2,"frac":1.50}`
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(numbers))
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		sent = strings.TrimSpace(string(data))
		if origin := r.Header.Get("Origin"); origin != "" {
			t.Errorf("Origin = %q", origin)
		}
	}))
	defer srv.Close()
	client := patapi.Client{Base: srv.URL}
	put(t, client, get(t, client))
	if sent != numbers {
		t.Errorf("sent %s, want %s", sent, numbers)
	}
}

func TestRigs(t *testing.T) {
	_, client := pretend(t, `{"hamlib_rigs":{"b":{"address":"h:2","network":"tcp","VFO":"A"},"a":{"address":"h:1","network":"serial"}}}`)
	c := get(t, client)
	want := []patapi.Rig{{Name: "a", Network: "serial", Address: "h:1"}, {Name: "b", Network: "tcp", Address: "h:2", VFO: "A"}}
	if got := c.Rigs(); !reflect.DeepEqual(got, want) {
		t.Errorf("Rigs() = %v", got)
	}
	if got, ok := c.Rig("b"); !ok || got != want[1] {
		t.Errorf("Rig(b) = %v, %v", got, ok)
	}
	if _, ok := c.Rig("c"); ok {
		t.Error("Rig(c) found")
	}
}

func TestRigsWhenMissingOrNull(t *testing.T) {
	for _, start := range []string{`{}`, `{"hamlib_rigs":null}`} {
		_, client := pretend(t, start)
		c := get(t, client)
		if got := c.Rigs(); len(got) != 0 {
			t.Errorf("%s: Rigs() = %v", start, got)
		}
		c.SetRig("QMX+", "127.0.0.1:4532")
		if _, ok := c.Rig("QMX+"); !ok {
			t.Errorf("%s: SetRig did not add the rig", start)
		}
	}
}

func TestRenameUpdatesTransports(t *testing.T) {
	s, client := pretend(t, cfg0)
	c := get(t, client)
	if got := c.RenameRig("Shack SDR", "SDR"); !reflect.DeepEqual(got, []string{"varahf"}) {
		t.Errorf("RenameRig = %v", got)
	}
	put(t, client, c)

	want := decode(t, cfg0)
	rigs := want["hamlib_rigs"].(map[string]any)
	rigs["SDR"] = rigs["Shack SDR"]
	delete(rigs, "Shack SDR")
	want["varahf"].(map[string]any)["rig"] = "SDR"
	if got := s.Stored(); !reflect.DeepEqual(got, want) {
		t.Errorf("stored = %#v\nwant %#v", got, want)
	}
}

func TestRemoveClearsTransports(t *testing.T) {
	s, client := pretend(t, cfg0)
	c := get(t, client)
	if got := c.RemoveRig("Shack SDR"); !reflect.DeepEqual(got, []string{"varahf"}) {
		t.Errorf("RemoveRig = %v", got)
	}
	put(t, client, c)

	want := decode(t, cfg0)
	delete(want["hamlib_rigs"].(map[string]any), "Shack SDR")
	want["varahf"].(map[string]any)["rig"] = ""
	if got := s.Stored(); !reflect.DeepEqual(got, want) {
		t.Errorf("stored = %#v\nwant %#v", got, want)
	}
}

func TestTransports(t *testing.T) {
	_, client := pretend(t, `{"hamlib_rigs":{"a":{},"b":{}},"varahf":{"rig":"a"},"varafm":{"rig":"a"},
		"pactor":{"rig":"a"},"ax25":null,"ardop":{},"telnet":{"rig":"a"}}`)
	c := get(t, client)
	want := []string{"pactor", "varafm", "varahf"}
	if got := c.TransportsUsing("a"); !reflect.DeepEqual(got, want) {
		t.Errorf("TransportsUsing = %v", got)
	}
	if got := c.RenameRig("a", "z"); !reflect.DeepEqual(got, want) {
		t.Errorf("RenameRig = %v", got)
	}
	if got := c.RemoveRig("z"); !reflect.DeepEqual(got, want) {
		t.Errorf("RemoveRig = %v", got)
	}
	// Sections without a "rig" are left as they were, not created or filled.
	if c["ax25"] != nil || len(c["ardop"].(map[string]any)) != 0 {
		t.Errorf("ax25 = %v, ardop = %v", c["ax25"], c["ardop"])
	}
	if _, ok := c["telnet"].(map[string]any); !ok || c["telnet"].(map[string]any)["rig"] != "a" {
		t.Errorf("telnet = %v", c["telnet"])
	}
}

func TestChangesThatWouldLoseSomething(t *testing.T) {
	const start = `{"hamlib_rigs":{"a":{"address":"h:1"},"b":{"address":"h:2"}},"ardop":{"rig":""},"varahf":{"rig":"a"}}`
	_, client := pretend(t, start)
	c := get(t, client)
	for _, change := range [][]string{
		c.RenameRig("a", "a"),
		c.RenameRig("a", "b"),
		c.RenameRig("a", ""),
		c.RenameRig("", "z"),
		c.RemoveRig(""),
		c.TransportsUsing(""),
	} {
		if len(change) != 0 {
			t.Errorf("changed %v", change)
		}
	}
	if !reflect.DeepEqual(map[string]any(c), decode(t, start)) {
		t.Errorf("config = %v", c)
	}
}

// The case where the old rig is gone from Pat but a transport still names it.
func TestRenameOfAMissingRigOntoAnother(t *testing.T) {
	const start = `{"hamlib_rigs":{"b":{"address":"h:2"}},"varahf":{"rig":"a"}}`
	_, client := pretend(t, start)
	c := get(t, client)
	if got := c.RenameRig("a", "b"); len(got) != 0 {
		t.Errorf("RenameRig = %v", got)
	}
	if !reflect.DeepEqual(map[string]any(c), decode(t, start)) {
		t.Errorf("config = %v", c)
	}
}

func TestStatusAndReload(t *testing.T) {
	s, client := pretend(t, cfg0)
	for _, want := range []patapi.Status{{}, {Dialing: true}, {Connected: true}} {
		s.SetSession(want.Dialing, want.Connected)
		got, err := client.Status(ctx)
		if err != nil || got != want {
			t.Errorf("Status() = %v, %v; want %v", got, err, want)
		}
		if got.Session() != (want.Dialing || want.Connected) {
			t.Errorf("%v.Session() = %v", got, got.Session())
		}
	}
	if err := client.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if s.Reloads() != 1 {
		t.Errorf("Reloads() = %d", s.Reloads())
	}
}

func TestPutRefused(t *testing.T) {
	s, client := pretend(t, cfg0)
	c := get(t, client)
	c["gpsd"].(map[string]any)["enable_http"] = true
	err := client.PutConfig(ctx, c)
	if err == nil || !strings.Contains(err.Error(), "was refused by Pat") || !strings.Contains(err.Error(), "403") {
		t.Errorf("PutConfig = %v", err)
	}
	var status *patapi.StatusError
	if !errors.As(err, &status) {
		t.Fatalf("PutConfig = %T, want a *StatusError", err)
	}
	if status.Code != http.StatusForbidden || status.Method != "PUT" || status.Path != "/api/config" ||
		!strings.Contains(status.Said, "enable_http") && !strings.Contains(status.Said, "EnableHTTP") {
		t.Errorf("StatusError = %#v", status)
	}
	if !reflect.DeepEqual(s.Stored(), decode(t, cfg0)) || s.Puts() != 0 {
		t.Errorf("stored = %v, Puts() = %d", s.Stored(), s.Puts())
	}
}

func TestPutNothing(t *testing.T) {
	s, client := pretend(t, cfg0)
	for _, c := range []patapi.Config{nil, {}} {
		if err := client.PutConfig(ctx, c); err == nil {
			t.Errorf("PutConfig(%v) succeeded", c)
		}
	}
	if s.Puts() != 0 {
		t.Errorf("Puts() = %d", s.Puts())
	}
}

// every calls all four requests and wants an error from each.
func every(t *testing.T, client patapi.Client, what string) {
	t.Helper()
	if c, err := client.Config(ctx); err == nil || c != nil {
		t.Errorf("%s: Config() = %v, %v", what, c, err)
	}
	if _, err := client.Status(ctx); err == nil {
		t.Errorf("%s: Status() succeeded", what)
	}
}

func TestNotJSON(t *testing.T) {
	for what, answer := range map[string]struct {
		code int
		body string
	}{
		"HTML":       {200, "<html>"},
		"500":        {500, "boom"},
		"500 JSON":   {500, `{"dialing":false,"connected":false}`},
		"null":       {200, "null"},
		"array":      {200, "[]"},
		"cut off":    {200, `{"mycall":"N0CALL"`},
		"more after": {200, `{"dialing":false,"connected":false}<html>`},
		"too large":  {200, `{"dialing":false,"connected":false}` + strings.Repeat(" ", 2<<20)},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(answer.code)
			_, _ = w.Write([]byte(answer.body))
		}))
		client := patapi.Client{Base: srv.URL}
		every(t, client, what)
		if answer.code == 500 {
			for _, err := range []error{client.PutConfig(ctx, patapi.Config{"a": 1}), client.Reload(ctx)} {
				if err == nil || !strings.Contains(err.Error(), "500") {
					t.Errorf("%s: %v", what, err)
				}
			}
		}
		srv.Close()
	}
}

// A status that does not say whether there is a session must not read as "none".
func TestStatusWithoutItsFields(t *testing.T) {
	for _, body := range []string{`{}`, `{"dialing":false}`, `{"connected":false}`} {
		_, client := answering(t, body)
		if _, err := client.Status(ctx); err == nil {
			t.Errorf("Status() of %s succeeded", body)
		}
	}
}

func answering(t *testing.T, body string) (*httptest.Server, patapi.Client) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, patapi.Client{Base: srv.URL}
}

// A redirected PUT would arrive as a GET and look like it had worked.
func TestRedirectIsNotFollowed(t *testing.T) {
	s := fakepat.New(cfg0)
	target := httptest.NewServer(s.Handler())
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer srv.Close()
	for _, client := range []patapi.Client{{Base: srv.URL}, {Base: srv.URL, HTTP: &http.Client{}}} {
		if err := client.PutConfig(ctx, patapi.Config{"a": 1}); err == nil {
			t.Error("PutConfig followed a redirect")
		}
	}
}

func TestUnreachable(t *testing.T) {
	client := patapi.Client{Base: "http://127.0.0.1:1"}
	every(t, client, "unreachable")
	_, configErr := client.Config(ctx)
	_, statusErr := client.Status(ctx)
	for _, err := range []error{configErr, statusErr, client.PutConfig(ctx, patapi.Config{"a": 1}), client.Reload(ctx)} {
		var status *patapi.StatusError
		if err == nil || errors.As(err, &status) {
			t.Errorf("unreachable: %T %v, want an error that is not a *StatusError", err, err)
		}
	}
}

// A Pat that stops answering must not hang a call, whichever client is used.
func TestNoAnswer(t *testing.T) {
	patapi.SetTimeout(t, 100*time.Millisecond)
	for what, begin := range map[string]func(http.ResponseWriter){
		"no answer": func(http.ResponseWriter) {},
		"half an answer": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"mycall":`))
			w.(http.Flusher).Flush()
		},
	} {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			begin(w)
			<-release
		}))
		for _, client := range []patapi.Client{{Base: srv.URL}, {Base: srv.URL, HTTP: &http.Client{}}} {
			done := make(chan error, 1)
			go func() {
				_, err := client.Config(ctx)
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					t.Errorf("%s, HTTP %v: Config() succeeded", what, client.HTTP)
				}
			case <-time.After(2 * time.Second):
				t.Errorf("%s, HTTP %v: Config() still waiting", what, client.HTTP)
			}
		}
		close(release)
		srv.Close()
	}
}
