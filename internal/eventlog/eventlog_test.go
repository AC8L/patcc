package eventlog

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var testTime = time.Date(2026, 12, 25, 21, 4, 10, 0, time.Local)

func fixedNow() time.Time { return testTime }

func open(t *testing.T, o Options) *Log {
	t.Helper()
	if o.Now == nil {
		o.Now = fixedNow
	}
	l, err := Open(o)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func texts(events []Event) string {
	var s []string
	for _, e := range events {
		s = append(s, e.Text)
	}
	return strings.Join(s, ",")
}

func TestLineFormat(t *testing.T) {
	for _, tc := range []struct{ radio, want string }{
		{"QMX+", "2026-12-25 21:04:10  QMX+     rigctld started"},
		{"", "2026-12-25 21:04:10           rigctld started"},
		{"Радио", "2026-12-25 21:04:10  Радио    rigctld started"},
		{"TX-500 (shack)", "2026-12-25 21:04:10  TX-500 (shack) rigctld started"},
	} {
		if got := Line(Event{Time: testTime, Radio: tc.radio, Text: "rigctld started"}); got != tc.want {
			t.Errorf("Line(%q) = %q, want %q", tc.radio, got, tc.want)
		}
	}
	// A time in another zone is printed as local time.
	if got, want := Line(Event{Time: testTime.UTC()}), "2026-12-25 21:04:10"; !strings.HasPrefix(got, want) {
		t.Errorf("Line(UTC) = %q, want prefix %q", got, want)
	}
}

func TestAddFormatsAndStamps(t *testing.T) {
	l := open(t, Options{})
	l.Add("A", "port %d", 4532)
	got := l.Tail("", 0)
	want := Event{Time: testTime, Radio: "A", Text: "port 4532"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("Tail = %+v, want [%+v]", got, want)
	}
}

func TestAppendsAcrossOpens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", FileName)
	for _, text := range []string{"one", "two"} {
		l := open(t, Options{Path: path})
		l.Add("A", "%s", text)
		if err := l.Err(); err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
	want := "2026-12-25 21:04:10  A        one\n2026-12-25 21:04:10  A        two\n"
	if got := read(t, path); got != want {
		t.Fatalf("file = %q, want %q", got, want)
	}
}

func TestAddAfterCloseIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	l := open(t, Options{Path: path})
	l.Close()
	l.Add("A", "late")
	if got := read(t, path); !strings.Contains(got, "late") {
		t.Fatalf("file = %q, want the late event", got)
	}
}

func TestTailFiltersByRadio(t *testing.T) {
	l := open(t, Options{})
	l.Add("A", "1")
	l.Add("B", "2")
	l.Add("A", "3")
	for _, tc := range []struct {
		radio string
		n     int
		want  string
	}{
		{"A", 10, "1,3"},
		{"", 2, "2,3"},
		{"A", 1, "3"},
		{"", 0, "1,2,3"},
		{"A", -1, "1,3"},
		{"C", 10, ""},
	} {
		if got := texts(l.Tail(tc.radio, tc.n)); got != tc.want {
			t.Errorf("Tail(%q, %d) = %q, want %q", tc.radio, tc.n, got, tc.want)
		}
	}
}

func TestMemoryKeepsLast500(t *testing.T) {
	l := open(t, Options{})
	for i := range 510 {
		l.Add("A", "%d", i)
	}
	got := l.Tail("", 0)
	if len(got) != 500 || got[0].Text != "10" || got[499].Text != "509" {
		t.Fatalf("got %d events, first %q, last %q", len(got), got[0].Text, got[len(got)-1].Text)
	}
}

func TestRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	l := open(t, Options{Path: path, MaxBytes: 200})
	for i := range 20 {
		l.Add("A", "event %02d", i)
		if size := len(read(t, path)); size > 200 {
			t.Fatalf("after event %d the file holds %d bytes", i, size)
		}
	}
	if err := l.Err(); err != nil {
		t.Fatal(err)
	}
	// The two files together end with an unbroken run of the newest events.
	lines := strings.Split(strings.TrimSuffix(read(t, path+".1")+read(t, path), "\n"), "\n")
	for i, line := range lines {
		want := fmt.Sprintf("event %02d", 20-len(lines)+i)
		if !strings.HasSuffix(line, want) {
			t.Fatalf("line %d = %q, want suffix %q", i, line, want)
		}
	}
}

func TestFailedRotationLosesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	// A directory that is not empty cannot be replaced by a rename.
	if err := os.MkdirAll(filepath.Join(path+".1", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	l := open(t, Options{Path: path, MaxBytes: 100})
	for i := range 10 {
		l.Add("A", "event %d", i)
	}
	if l.Err() == nil {
		t.Error("Err() = nil, want the rename failure")
	}
	if got := strings.Count(read(t, path), "\n"); got != 10 {
		t.Errorf("file holds %d lines, want 10", got)
	}
}

func TestRemovedFileIsBegunAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	l := open(t, Options{Path: path})
	l.Add("A", "one")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	l.Add("A", "two")
	if got := read(t, path); !strings.Contains(got, "two") {
		t.Fatalf("file = %q, want the event added after the removal", got)
	}
}

func TestUnwritableFileKeepsRunning(t *testing.T) {
	// The parent of Path is a regular file, so no system can open Path.
	parent := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(parent, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	l := open(t, Options{Path: filepath.Join(parent, FileName), Out: &out})
	if l.Err() == nil {
		t.Error("Err() = nil after Open, want the file error")
	}
	l.Add("A", "one")
	if l.Err() == nil {
		t.Error("Err() = nil after Add, want the file error")
	}
	if got := texts(l.Tail("", 0)); got != "one" {
		t.Errorf("Tail = %q, want one", got)
	}
	if !strings.Contains(out.String(), "one") {
		t.Errorf("Out = %q, want the event", out.String())
	}

	// Once the file can be written again, Err clears.
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	l.Add("A", "two")
	if err := l.Err(); err != nil {
		t.Errorf("Err() = %v after the file became writable", err)
	}
	if got := read(t, filepath.Join(parent, FileName)); !strings.Contains(got, "two") {
		t.Errorf("file = %q, want the event", got)
	}
}

func TestOutGetsEveryLine(t *testing.T) {
	var out bytes.Buffer
	l := open(t, Options{Out: &out})
	l.Add("A", "one")
	l.Add("", "two\r\nlines\n")
	want := "2026-12-25 21:04:10  A        one\n2026-12-25 21:04:10           two  lines\n"
	if got := out.String(); got != want {
		t.Fatalf("Out = %q, want %q", got, want)
	}
}

func TestConcurrentUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	var out bytes.Buffer
	l := open(t, Options{Path: path, Out: &out, Now: time.Now})
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 25 {
				l.Add("A", "%d-%d", g, i)
				l.Tail("A", 5)
				l.Err()
			}
		}()
	}
	wg.Wait()
	if err := l.Err(); err != nil {
		t.Fatal(err)
	}
	if got := len(l.Tail("", 0)); got != 200 {
		t.Errorf("memory holds %d events, want 200", got)
	}
	if got := strings.Count(read(t, path), "\n"); got != 200 {
		t.Errorf("file holds %d lines, want 200", got)
	}
	if got := strings.Count(out.String(), "\n"); got != 200 {
		t.Errorf("Out holds %d lines, want 200", got)
	}
}
