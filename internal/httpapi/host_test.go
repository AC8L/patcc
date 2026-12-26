package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/httpapi"
	"github.com/AC8L/patcc/internal/testkit"
)

// as asks a handler of a machine called hostname for something under a Host
// header. Nothing is looked up or connected to.
func as(h http.Handler, host, method, path, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// A page of another site whose name has been pointed at this machine passes the
// cross-origin check, so the Host header is checked too.
func TestForeignHostRefused(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	h := httpapi.NewOnMachine(a.svc, "test", "Shack-Pi")
	for _, host := range []string{
		"evil.example", "evil.example:8090", "", ":8090", "localhost.evil.example",
		"127.0.0.1.evil.example", "shack-pi.evil.example", "shack-pi.local.evil.example", "shack", ".local", "[evil.example]:1",
	} {
		for _, r := range []struct{ method, path, body string }{
			{"GET", "/api/state", ""},
			{"PUT", "/api/settings", `{"pat_bin":"/nowhere/pat"}`},
			{"GET", "/", ""},
		} {
			w := as(h, host, r.method, r.path, r.body, "Origin", "http://"+host, "Sec-Fetch-Site", "same-origin")
			body := w.Body.String()
			if w.Code != 403 || !strings.Contains(body, `"code":"forbidden"`) || !strings.Contains(body, "localhost") {
				t.Errorf("Host %q: %s %s: %d %s", host, r.method, r.path, w.Code, body)
			}
		}
	}
	if s := a.svc.Settings(); s.PatBin != "" {
		t.Errorf("a refused request changed the settings: %+v", s)
	}
	// The Host is looked at before the cross-origin protection.
	w := as(h, "evil.example", "POST", "/api/radios", dummy("x"), "Sec-Fetch-Site", "cross-site")
	if w.Code != 403 || !strings.Contains(w.Body.String(), "localhost") {
		t.Errorf("cross-site with a foreign Host: %d %s", w.Code, w.Body)
	}
}

func TestOwnHostsAccepted(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	for machine, hosts := range map[string][]string{
		"Shack-Pi": {
			"127.0.0.1:1", "127.0.0.1", "[::1]:1", "[::1]", "192.168.1.5:8090", "[fe80::1]:8090",
			"localhost:1", "LOCALHOST", "shack-pi", "SHACK-PI:8090", "shack-pi.local", "Shack-Pi.Local:8090",
		},
		"shack-pi.local":   {"shack-pi.local:1", "shack-pi:1"},
		"shack-pi.example": {"shack-pi.example:1", "shack-pi.example.local:1", "shack-pi:1", "shack-pi.local:1"},
		"":                 {"localhost:1", "127.0.0.1:1"}, // a machine that does not tell its name
	} {
		h := httpapi.NewOnMachine(a.svc, "test", machine)
		for _, host := range hosts {
			for _, path := range []string{"/api/state", "/"} {
				if w := as(h, host, "GET", path, ""); w.Code != 200 {
					t.Errorf("machine %q, Host %q: GET %s: %d %s", machine, host, path, w.Code, w.Body)
				}
			}
		}
	}
}

// A page of another site must not show patcc's page in a frame, where a click
// meant for that site would work a radio.
func TestContentSecurityPolicy(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	h := httpapi.NewOnMachine(a.svc, "test", "shack-pi")
	for _, r := range []struct {
		host, method, path string
		header             []string
		status             int
	}{
		{"localhost", "GET", "/", nil, 200},
		{"localhost", "GET", "/app.js", nil, 200},
		{"localhost", "GET", "/no-such-file", nil, 404},
		{"localhost", "GET", "/api/state", nil, 200},
		{"localhost", "GET", "/api/nothing", nil, 404},
		{"localhost", "POST", "/api/pat/apply", []string{"Sec-Fetch-Site", "cross-site"}, 403},
		{"evil.example", "GET", "/", nil, 403},
	} {
		w := as(h, r.host, r.method, r.path, "", r.header...)
		if w.Code != r.status {
			t.Errorf("%s %s at %s: %d, want %d", r.method, r.path, r.host, w.Code, r.status)
		}
		policy := w.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(policy, want) {
				t.Errorf("%s %s at %s: policy %q lacks %s", r.method, r.path, r.host, policy, want)
			}
		}
	}
}
