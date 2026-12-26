// Package patapi reads and changes a running Pat through its HTTP API.
package patapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxAnswer = 1 << 20

// timeout limits one request, from connecting to the end of the answer. It is a
// variable so that a test can shorten it.
var timeout = 5 * time.Second

// Client talks to the Pat at Base.
type Client struct {
	Base string       // as given by the operator; see Normalize
	HTTP *http.Client // nil means a plain client; each request has 5 seconds either way
}

// StatusError is an answer from Pat that is not 2xx. Any other error from a
// request means there was no usable answer, such as when Pat cannot be reached.
type StatusError struct {
	Method, Path string
	Code         int
	Said         string // the start of the answer's body
}

func (e *StatusError) Error() string {
	what := "failed"
	if e.Code == http.StatusForbidden {
		what = "was refused"
	}
	return fmt.Sprintf("%s %s %s by Pat: %d %s: %q", e.Method, e.Path, what, e.Code, http.StatusText(e.Code), e.Said)
}

// Normalize turns an address as an operator writes it into Pat's base URL:
// "localhost:9" and ":9" become "http://localhost:9".
func Normalize(addr string) (string, error) {
	full := strings.TrimSpace(addr)
	if full == "" {
		return "", errors.New("no address for Pat")
	}
	if !strings.Contains(full, "://") {
		full = "http://" + full
	}
	u, err := url.Parse(full)
	if err != nil {
		return "", fmt.Errorf("address for Pat: %w", err)
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("address for Pat %q: only http and https", addr)
	case u.Host == "":
		return "", fmt.Errorf("address for Pat %q: no host", addr)
	case u.Path != "" && u.Path != "/":
		return "", fmt.Errorf("address for Pat %q: give no path", addr)
	case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return "", fmt.Errorf("address for Pat %q: give only a host and a port", addr)
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("address for Pat %q: the port must be a number from 1 to 65535", addr)
		}
	}
	host := u.Host
	if u.Hostname() == "" {
		host = net.JoinHostPort("localhost", u.Port())
	}
	return u.Scheme + "://" + host, nil
}

// Status is what patcc reads of Pat's status.
type Status struct{ Dialing, Connected bool }

// Session reports whether a radio session is starting or running.
func (s Status) Session() bool { return s.Dialing || s.Connected }

// Config reads Pat's whole config. A stored password comes as "[REDACTED]",
// which Pat takes back as "keep it".
func (c Client) Config(ctx context.Context) (Config, error) {
	var config Config
	if err := c.get(ctx, "/api/config", &config); err != nil {
		return nil, err
	}
	if config == nil {
		return nil, errors.New("Pat's answer to GET /api/config holds no config")
	}
	return config, nil
}

// PutConfig replaces Pat's whole config with config, which should be what
// Config returned with the wanted changes.
func (c Client) PutConfig(ctx context.Context, config Config) error {
	// Pat would take nothing as a config with everything blank.
	if len(config) == 0 {
		return errors.New("not sending Pat an empty config")
	}
	body, err := json.Marshal(config)
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodPut, "/api/config", body)
	return err
}

// Status reads whether Pat has a radio session.
func (c Client) Status(ctx context.Context) (Status, error) {
	var answer struct{ Dialing, Connected *bool }
	if err := c.get(ctx, "/api/status", &answer); err != nil {
		return Status{}, err
	}
	// An answer without them must not read as "no session".
	if answer.Dialing == nil || answer.Connected == nil {
		return Status{}, errors.New("Pat's status does not say whether there is a session")
	}
	return Status{Dialing: *answer.Dialing, Connected: *answer.Connected}, nil
}

// Reload tells Pat to read its config again.
func (c Client) Reload(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodPost, "/api/reload", nil)
	return err
}

// get decodes the one JSON value Pat answers at path, keeping numbers as written.
func (c Client) get(ctx context.Context, path string, into any) error {
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(into); err != nil {
		return fmt.Errorf("Pat's answer to GET %s: %w", path, err)
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("Pat's answer to GET %s: more than one JSON value", path)
	}
	return nil
}

// do sends one request and returns the body of a 2xx answer.
func (c Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	base, err := Normalize(c.Base)
	if err != nil {
		return nil, err
	}
	// Covers connecting, waiting and reading, whichever client is used.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	var client http.Client
	if c.HTTP != nil {
		client = *c.HTTP
	}
	// A redirected PUT would arrive as a GET and seem to have worked.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, fmt.Errorf("Pat's answer to %s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		said := strings.TrimSpace(string(data[:min(len(data), 300)]))
		return nil, &StatusError{Method: method, Path: path, Code: resp.StatusCode, Said: said}
	}
	if len(data) > maxAnswer {
		return nil, fmt.Errorf("Pat's answer to %s %s is over %d bytes", method, path, maxAnswer)
	}
	return data, nil
}
