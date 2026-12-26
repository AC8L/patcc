package web_test

import (
	"io/fs"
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
		"index.html", "app.js", "patcc.css", "css/style.css", "PAT-LICENSE",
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
		`href="css/style.css"`, `href="patcc.css"`, `src="app.js"`,
		`id="top"`, `id="net-warning"`, `id="no-hamlib"`, `id="radios"`, `id="other-rigs"`,
		`id="add"`, `id="settings"`, `id="log"`,
		`id="pat-start"`, `id="pat-stop"`, `id="pat-apply"`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html lacks %s", want)
		}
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
	for _, name := range []string{"index.html", "app.js", "patcc.css"} {
		text := read(t, name)
		for _, bad := range []string{"http://", "https://", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s contains %s", name, bad)
			}
		}
	}
}
