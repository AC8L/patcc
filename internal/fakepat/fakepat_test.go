package fakepat_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
)

const config = `{"mycall":"N0CALL","secure_login_password":"hunter2","gpsd":{"enable_http":false}}`

// do sends one request to the pretend Pat and returns its answer.
func do(t *testing.T, s *fakepat.Server, method, path, body string, header ...string) (int, string) {
	t.Helper()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(data)
}

func TestPasswordIsRedacted(t *testing.T) {
	s := fakepat.New(config)
	code, body := do(t, s, "GET", "/api/config", "")
	if code != 200 || strings.Contains(body, "hunter2") || !strings.Contains(body, `"[REDACTED]"`) {
		t.Fatalf("GET = %d %s", code, body)
	}
	if got := s.Stored()["secure_login_password"]; got != "hunter2" {
		t.Errorf("stored password after GET = %v", got)
	}

	empty := fakepat.New(`{"secure_login_password":""}`)
	if _, body := do(t, empty, "GET", "/api/config", ""); strings.Contains(body, "REDACTED") {
		t.Errorf("an empty password was redacted: %s", body)
	}
}

func TestPutReplacesTheConfig(t *testing.T) {
	s := fakepat.New(config)
	code, body := do(t, s, "PUT", "/api/config", `{"mycall":"N1CALL","secure_login_password":"new"}`)
	if code != 200 {
		t.Fatalf("PUT = %d %s", code, body)
	}
	stored := s.Stored()
	if stored["mycall"] != "N1CALL" || stored["secure_login_password"] != "new" || stored["gpsd"] != nil {
		t.Errorf("stored = %v", stored)
	}
	if s.Puts() != 1 {
		t.Errorf("Puts() = %d", s.Puts())
	}
}

func TestPutNotJSON(t *testing.T) {
	s := fakepat.New(config)
	for _, body := range []string{"<html>", "null", `{} {}`} {
		if code, _ := do(t, s, "PUT", "/api/config", body); code != 400 {
			t.Errorf("PUT %q = %d, want 400", body, code)
		}
	}
	if s.Puts() != 0 || s.Stored()["mycall"] != "N0CALL" {
		t.Errorf("Puts() = %d, stored = %v", s.Puts(), s.Stored())
	}
}

func TestFakepatRefusesOtherOrigin(t *testing.T) {
	s := fakepat.New(config)
	for _, r := range [][2]string{{"PUT", "/api/config"}, {"POST", "/api/reload"}} {
		if code, _ := do(t, s, r[0], r[1], config, "Origin", "http://evil.example"); code != 403 {
			t.Errorf("%s %s = %d, want 403", r[0], r[1], code)
		}
	}
	if s.Puts() != 0 || s.Reloads() != 0 {
		t.Errorf("Puts() = %d, Reloads() = %d", s.Puts(), s.Reloads())
	}
}

func TestFakepatStatus(t *testing.T) {
	s := fakepat.New(config)
	s.SetSession(false, true)
	code, body := do(t, s, "GET", "/api/status", "")
	if code != 200 || !strings.Contains(body, `"connected":true`) || !strings.Contains(body, `"dialing":false`) {
		t.Errorf("GET /api/status = %d %s", code, body)
	}
}

func TestFakepatCmdRefusesLivePort(t *testing.T) {
	live := "80" + "80"
	for _, addr := range []string{"127.0.0.1:" + live, "127.0.0.1:0" + live, "localhost:" + live,
		":" + live, "127.0.0.1:http-alt", "0.0.0.0:45900", ":45900", "127.0.0.1", "127.0.0.1:", ""} {
		if fakepat.CheckAddr(addr) == nil {
			t.Errorf("CheckAddr(%q) accepted it", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:45900", "127.0.0.1:0"} {
		if err := fakepat.CheckAddr(addr); err != nil {
			t.Errorf("CheckAddr(%q) = %v", addr, err)
		}
	}
}

func TestAwayAfterReload(t *testing.T) {
	s := fakepat.New(`{}`)
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	answers := func() bool {
		resp, err := http.Get(server.URL + "/api/status")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return true
	}
	s.SetReloadTime(500 * time.Millisecond)
	if !answers() {
		t.Fatal("away before a reload")
	}
	resp, err := http.Post(server.URL+"/api/reload", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || answers() {
		t.Errorf("reload answered %d, and then it is not away", resp.StatusCode)
	}
	for end := time.Now().Add(5 * time.Second); !answers(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it does not come back")
		}
	}
}
