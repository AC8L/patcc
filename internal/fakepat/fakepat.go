// Package fakepat is a pretend Pat for tests and trial runs. It behaves as Pat
// 1.1.0 does for the four endpoints patcc uses, and keeps its config in memory.
package fakepat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	redacted = "[REDACTED]"
	livePort = 8080 // Pat's default, where a real one may be listening
)

// Server holds the pretend Pat's state.
type Server struct {
	mu                 sync.Mutex
	config             map[string]any
	dialing, connected bool
	puts, reloads      int
	reloadTime         time.Duration
	awayUntil          time.Time // while it reloads
	delay              time.Duration
}

// New is a pretend Pat whose config is configJSON. It panics if that is not one
// JSON object.
func New(configJSON string) *Server {
	config, err := decode([]byte(configJSON))
	if err != nil {
		panic(fmt.Sprintf("fakepat: config: %v", err))
	}
	return &Server{config: config}
}

// CheckAddr reports why the pretend Pat must not listen on addr: it takes only
// a numbered port of 127.0.0.1, and never the port of a real Pat.
func CheckAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("address %q: want 127.0.0.1:PORT", addr)
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if host != "127.0.0.1" || err != nil {
		return fmt.Errorf("address %q: want 127.0.0.1:PORT", addr)
	}
	if number == livePort {
		return fmt.Errorf("address %q: that is the port of a real Pat", addr)
	}
	return nil
}

// Handler serves the pretend Pat's API. Like Pat, it refuses a change that a
// page of another origin asks for.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", s.getConfig)
	mux.HandleFunc("PUT /api/config", s.putConfig)
	mux.HandleFunc("POST /api/reload", s.reload)
	mux.HandleFunc("GET /api/status", s.status)
	handler := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		away, delay := time.Now().Before(s.awayUntil), s.delay
		s.mu.Unlock()
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done(): // who asked did not wait
			}
		}
		if away {
			panic(http.ErrAbortHandler) // the connection ends without an answer
		}
		handler.ServeHTTP(w, r)
	})
}

// SetReloadTime sets for how long after each reload no request is answered. A
// real Pat refuses connections then; this one takes them and closes them without
// an answer, so that its address stays its own. The default is zero, no gap at
// all, for tests that do not concern reloads; the fakepat program sets one.
func (s *Server) SetReloadTime(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadTime = d
}

// SetDelay sets how long each later request waits for its answer, as with a Pat
// that is busy.
func (s *Server) SetDelay(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay = d
}

// SetSession sets what the status says about a radio session.
func (s *Server) SetSession(dialing, connected bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dialing, s.connected = dialing, connected
}

// Stored is a copy of the config as stored, password included.
func (s *Server) Stored() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.Marshal(s.config)
	if err != nil {
		panic(err) // it was decoded from JSON
	}
	config, err := decode(data)
	if err != nil {
		panic(err)
	}
	return config
}

// Puts is how many times the config was replaced; refused ones do not count.
func (s *Server) Puts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.puts
}

// Reloads is how many reloads were asked for.
func (s *Server) Reloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloads
}

func (s *Server) getConfig(w http.ResponseWriter, _ *http.Request) {
	config := s.Stored()
	if password, _ := config["secure_login_password"].(string); password != "" {
		config["secure_login_password"] = redacted
	}
	_ = json.NewEncoder(w).Encode(config)
}

func (s *Server) putConfig(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	config, err := decode(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if gpsdHTTP(config) != gpsdHTTP(s.config) {
		http.Error(w, "GPSd EnableHTTP setting cannot be changed via web interface", http.StatusForbidden)
		return
	}
	if config["secure_login_password"] == redacted {
		config["secure_login_password"] = s.config["secure_login_password"]
	}
	s.config = config
	s.puts++
	_ = json.NewEncoder(w).Encode("OK")
}

func (s *Server) reload(http.ResponseWriter, *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloads++
	s.awayUntil = time.Now().Add(s.reloadTime)
}

func (s *Server) status(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{
		"active_listeners": []string{},
		"connected":        s.connected,
		"dialing":          s.dialing,
		"remote_addr":      "",
		"http_clients":     []string{},
		"config_hash":      "",
	})
}

// gpsdHTTP is the config's gpsd.enable_http; absent means false, as in Pat.
func gpsdHTTP(config map[string]any) bool {
	gpsd, _ := config["gpsd"].(map[string]any)
	on, _ := gpsd["enable_http"].(bool)
	return on
}

// decode reads one JSON object, keeping numbers as written.
func decode(data []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var object map[string]any
	if err := d.Decode(&object); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF || object == nil {
		return nil, errors.New("not one JSON object")
	}
	return object, nil
}
