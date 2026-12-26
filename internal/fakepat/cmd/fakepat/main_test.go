package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Like a real Pat, the program is away for a moment after a reload.
func TestAwayAfterReload(t *testing.T) {
	server := httptest.NewServer(newServer(builtin).Handler())
	defer server.Close()
	status := func() error {
		resp, err := http.Get(server.URL + "/api/status")
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	if err := status(); err != nil {
		t.Fatalf("away before a reload: %v", err)
	}
	resp, err := http.Post(server.URL+"/api/reload", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reload answered %d", resp.StatusCode)
	}
	if status() == nil {
		t.Error("it answers without a break after a reload")
	}
}
