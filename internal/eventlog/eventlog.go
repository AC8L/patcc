// Package eventlog is the operator's record of what patcc does: the newest
// events in memory and every event in a file of limited size.
package eventlog

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FileName is the name of the log file; the file before it has ".1" appended.
const FileName = "patcc.log"

const (
	defaultMaxBytes = 512 * 1024
	keep            = 500 // events held in memory
	timeLayout      = "2006-01-02 15:04:05"
)

// Event is one thing that happened.
type Event struct {
	Time  time.Time `json:"time"`
	Radio string    `json:"radio"` // "" for patcc itself and for Pat
	Text  string    `json:"text"`
}

// Options says where a Log writes.
type Options struct {
	Path     string    // "" = memory only
	MaxBytes int64     // 0 = 512 * 1024
	Out      io.Writer // each line is also written here; may be nil
	Now      func() time.Time
}

// Log records events. It is safe for concurrent use.
type Log struct {
	o Options

	mu     sync.Mutex
	events []Event // oldest first, at most keep
	err    error
}

// Open returns a Log. A file that cannot be written does not stop patcc: the
// error is reported by Err, and every later Add tries the file again. The
// returned error is always nil.
func Open(o Options) (*Log, error) {
	if o.MaxBytes <= 0 {
		o.MaxBytes = defaultMaxBytes
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	l := &Log{o: o}
	if o.Path != "" {
		l.err = l.write("")
	}
	return l, nil
}

// oneLine keeps an event on one line of the log.
var oneLine = strings.NewReplacer("\r", " ", "\n", " ")

// Add records an event of a radio, or of patcc itself when radio is "".
func (l *Log) Add(radio, format string, args ...any) {
	text := strings.TrimRight(fmt.Sprintf(format, args...), "\r\n")

	l.mu.Lock()
	defer l.mu.Unlock()

	e := Event{Time: l.o.Now(), Radio: oneLine.Replace(radio), Text: oneLine.Replace(text)}
	l.events = append(l.events, e)
	if len(l.events) > keep {
		l.events = l.events[len(l.events)-keep:]
	}
	line := Line(e) + "\n"
	if l.o.Out != nil {
		io.WriteString(l.o.Out, line)
	}
	if l.o.Path != "" {
		l.err = l.write(line)
	}
}

// write appends line to the file, first starting a new file if the line would
// take it past MaxBytes. The file is opened for each line, so that nothing is
// written to a file that has since been removed and the rename also works on
// Windows. When the rename fails the line is still appended.
func (l *Log) write(line string) error {
	if err := os.MkdirAll(filepath.Dir(l.o.Path), 0o700); err != nil {
		return err
	}
	var rotateErr error
	info, err := os.Stat(l.o.Path)
	if err == nil && info.Size() > 0 && info.Size()+int64(len(line)) > l.o.MaxBytes {
		rotateErr = os.Rename(l.o.Path, l.o.Path+".1")
	}
	f, err := os.OpenFile(l.o.Path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return errors.Join(rotateErr, err)
	}
	_, err = f.WriteString(line)
	return errors.Join(rotateErr, err, f.Close())
}

// Tail returns the newest n events of a radio, newest last. Radio "" means all
// events; n <= 0 means all that are held in memory.
func (l *Log) Tail(radio string, n int) []Event {
	l.mu.Lock()
	defer l.mu.Unlock()

	var out []Event
	for _, e := range l.events {
		if radio == "" || e.Radio == radio {
			out = append(out, e)
		}
	}
	if n > 0 && len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

// Err returns the last file error, or nil when writing works.
func (l *Log) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// Close ends the use of the Log. No file is held open between events, so there
// is nothing to release, and an event added afterwards is still recorded.
func (l *Log) Close() error {
	return l.Err()
}

// Line formats an event as it appears in the log.
func Line(e Event) string {
	return fmt.Sprintf("%s  %-8s %s", e.Time.Local().Format(timeLayout), e.Radio, e.Text)
}
