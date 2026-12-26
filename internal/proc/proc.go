// Package proc runs one child process: it keeps the last lines of its output,
// interrupts it and stops it.
package proc

import (
	"bytes"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
)

// Spec says what to start.
type Spec struct {
	Path string
	Args []string // without the program name
	Env  []string // the whole environment; nil means patcc's own
	Dir  string   // empty means patcc's own
}

const (
	// maxLine bounds one kept line; a longer one is split.
	maxLine = 4096
	// waitDelay is how long output is still read after the child exits, in
	// case a process it started holds the pipe open.
	waitDelay = time.Second
)

// Proc is a started child. It is safe for use by several goroutines.
type Proc struct {
	cmd  *exec.Cmd
	out  ring
	done chan struct{}
	code int // set before done is closed
}

// Start starts the child and keeps the last keepLines lines of its stdout and
// stderr, taken together.
func Start(spec Spec, keepLines int) (*Proc, error) {
	p := &Proc{
		cmd:  exec.Command(spec.Path, spec.Args...),
		out:  ring{keep: max(keepLines, 0)},
		done: make(chan struct{}),
	}
	p.cmd.Env = spec.Env
	p.cmd.Dir = spec.Dir
	p.cmd.Stdout = &p.out
	p.cmd.Stderr = &p.out // the same writer, so exec uses one pipe
	p.cmd.WaitDelay = waitDelay
	setup(p.cmd)
	if err := p.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		p.cmd.Wait() // the exit status is read from ProcessState
		p.code = p.cmd.ProcessState.ExitCode()
		close(p.done)
	}()
	return p, nil
}

// PID is the child's process id.
func (p *Proc) PID() int { return p.cmd.Process.Pid }

// Output returns the kept lines, oldest first.
func (p *Proc) Output() []string { return p.out.lines() }

// Done is closed when the child has exited and its output has been read.
func (p *Proc) Done() <-chan struct{} { return p.done }

// ExitCode is the child's exit status once Done is closed, and -1 before that
// or when a signal killed it.
func (p *Proc) ExitCode() int {
	select {
	case <-p.done:
		return p.code
	default:
		return -1
	}
}

// Interrupt asks the child to stop, as Ctrl-C would. It fails if the child has
// already exited.
func (p *Proc) Interrupt() error {
	select {
	case <-p.done:
		return os.ErrProcessDone
	default:
		return interrupt(p.cmd.Process)
	}
}

// Stop ends the child, killing it if it has not exited after grace, and returns
// once Done is closed. It may be called again, and after the child has exited.
func (p *Proc) Stop(grace time.Duration) {
	select {
	case <-p.done:
		return
	default:
	}
	// An error here means the child has just exited, or cannot be asked; the
	// kill below covers the second case.
	terminate(p.cmd.Process)
	select {
	case <-p.done:
		return
	case <-time.After(grace):
	}
	p.cmd.Process.Kill()
	<-p.done
}

// ring is a writer that keeps the last lines written to it.
type ring struct {
	mu      sync.Mutex
	keep    int
	kept    []string
	partial []byte // a line not yet ended
}

func (r *ring) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(b)
	for len(b) > 0 {
		room := maxLine - len(r.partial)
		// Look one byte past room, where the end of a full line would be.
		if i := bytes.IndexByte(b[:min(len(b), room+1)], '\n'); i >= 0 {
			r.partial = append(r.partial, b[:i]...)
			b = b[i+1:]
		} else if len(b) > room { // too long: split it
			r.partial = append(r.partial, b[:room]...)
			b = b[room:]
		} else {
			r.partial = append(r.partial, b...)
			break
		}
		r.kept = append(r.kept, string(bytes.TrimSuffix(r.partial, []byte("\r"))))
		r.partial = r.partial[:0]
		if len(r.kept) > r.keep {
			r.kept = r.kept[len(r.kept)-r.keep:]
		}
	}
	return n, nil
}

// lines returns a copy of the kept lines, an unfinished one included.
func (r *ring) lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	lines := slices.Clone(r.kept)
	if len(r.partial) > 0 {
		lines = append(lines, string(r.partial))
		lines = lines[max(len(lines)-r.keep, 0):]
	}
	return lines
}
