package patapi

import (
	"testing"
	"time"
)

// SetTimeout shortens the limit on one request for the length of a test.
func SetTimeout(t *testing.T, d time.Duration) {
	old := timeout
	timeout = d
	t.Cleanup(func() { timeout = old })
}
