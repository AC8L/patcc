package testkit

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const xaraVersion = "1.3.0"

// xaraDevices is what the stand-in xara lists if it is told nothing else.
const xaraDevices = `coreaudio capture:
  AppleUSBAudioEngine:QRP Labs:QMX Transceiver:2110000:3  (QMX Transceiver)
  com.vbaudio.vbcable:B6E6D02E-CD32-4C95-B60B-2FC2621CA4E0  (VB-Cable, virtual)
coreaudio playback:
  AppleUSBAudioEngine:C-Media Electronics Inc.:USB PnP Sound Device:2112000:2,1  (USB PnP Sound Device)
  BuiltInSpeakerDevice  (Mac Studio Speakers)
`

// Xara is a folder with a stand-in for the modem program xara.
type Xara struct {
	Path  string // the stand-in program
	notes notes
}

// XaraOptions say how a stand-in xara behaves.
type XaraOptions struct {
	Version    string        // what --version says after "xara"; "" is 1.3.0
	NoDriveMax bool          // --help does not name --drive-max-db
	Devices    string        // what --list-devices prints; "" is a sample of a Mac's
	Fail       string        // a start as a modem says this and fails
	Slow       time.Duration // before a start as a modem listens
	DieAfter   time.Duration // if above 0, how long it listens before it fails
}

// NewXara makes a stand-in for xara that behaves as opts say.
func NewXara(t testing.TB, opts XaraOptions) Xara {
	t.Helper()
	dir := t.TempDir()
	x := Xara{
		Path:  filepath.Join(dir, "xara"),
		notes: notes{Runs: filepath.Join(t.TempDir(), "runs"), Commands: filepath.Join(t.TempDir(), "asked"), Xara: opts},
	}
	if runtime.GOOS == "windows" {
		x.Path += ".exe"
	}
	standIn(t, dir, "xara")
	Hamlib{Dir: dir, notes: x.notes}.writeNotes(t)
	t.Setenv("GORACE", "atexit_sleep_ms=0") // under -race a program lingers for 1 s otherwise
	return x
}

// Runs are the arguments of each start of the stand-in as a modem.
func (x Xara) Runs(t testing.TB) [][]string {
	t.Helper()
	var runs [][]string
	for _, line := range readLines(t, x.notes.Runs) {
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, args)
	}
	return runs
}

// Asked are the options with which the stand-in was asked about itself.
func (x Xara) Asked(t testing.TB) []string { return readLines(t, x.notes.Commands) }

// standInXara answers what patcc asks of the program, or is the modem.
func standInXara(n notes) {
	o := n.Xara
	if o.Version == "" {
		o.Version = xaraVersion
	}
	if o.Devices == "" {
		o.Devices = xaraDevices
	}
	args := os.Args[1:]
	if len(args) == 1 {
		addLine(n.Commands, args[0])
	}
	switch {
	case slices.Contains(args, "--version"):
		fmt.Println("xara " + o.Version)
	case slices.Contains(args, "--help"):
		fmt.Println("usage: xara --call CALL --port N [options]")
		if !o.NoDriveMax {
			fmt.Println("  --drive-max-db N  the most that the transmit drive may be")
		}
	case slices.Contains(args, "--list-devices"):
		fmt.Print(o.Devices)
	default:
		xaraModem(n, o, args)
	}
}

// xaraModem listens on a command port and a data port, one client at a time
// each, until it is asked to end.
func xaraModem(n notes, o XaraOptions, args []string) {
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-asked
		os.Exit(0)
	}()
	// Never outlive a test run, or a trial run, that was killed.
	life := time.Minute
	if n.Trial {
		life = 4 * time.Hour
	}
	time.AfterFunc(life, func() { os.Exit(4) })

	if line, err := json.Marshal(args); err == nil {
		addLine(n.Runs, string(line))
	}
	if o.Fail != "" {
		fmt.Fprintln(os.Stderr, o.Fail)
		os.Exit(3)
	}
	addr, port := "127.0.0.1", 0
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--addr":
			addr = args[i+1]
		case "--port":
			port, _ = strconv.Atoi(args[i+1])
		}
	}
	if port < 1 {
		fmt.Fprintln(os.Stderr, "the stand-in for xara needs --port")
		os.Exit(2)
	}
	time.Sleep(o.Slow)
	listen := func(port int) net.Listener {
		l, err := net.Listen("tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return l
	}
	commands, data := listen(port), listen(port+1)
	if o.DieAfter > 0 {
		time.AfterFunc(o.DieAfter, func() { os.Exit(1) })
	}
	fmt.Println("stub: serving")

	var mu sync.Mutex
	var client net.Conn // of the command port, for what the data port brings
	say := func(line string) {
		mu.Lock()
		defer mu.Unlock()
		if client != nil {
			io.WriteString(client, line+"\r")
		}
	}
	attach := func(conn net.Conn) {
		mu.Lock()
		defer mu.Unlock()
		client = conn
	}
	go serveOne(data, func(conn net.Conn) {
		eachLine(conn, func(line string) {
			if line == "bye" {
				say("DISCONNECTED")
			}
		})
	})
	serveOne(commands, func(conn net.Conn) {
		attach(conn)
		defer attach(nil)
		eachLine(conn, func(line string) {
			words := strings.Fields(line)
			switch {
			case line == "VERSION":
				say("VERSION," + xaraVersion)
			case len(words) == 3 && words[0] == "CONNECT":
				say("CONNECTED " + words[1] + " " + words[2] + " 2300")
			}
		})
	})
}

// serveOne gives one client at a time to handle, as the modem does: while one is
// attached, any other is closed at once.
func serveOne(l net.Listener, handle func(net.Conn)) {
	var busy atomic.Bool
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		if !busy.CompareAndSwap(false, true) {
			conn.Close()
			continue
		}
		go func() {
			defer busy.Store(false)
			defer conn.Close()
			handle(conn)
		}()
	}
}

// eachLine calls f for each line that ends in a carriage return.
func eachLine(r io.Reader, f func(line string)) {
	lines := bufio.NewReader(r)
	for {
		line, err := lines.ReadString('\r')
		if err != nil {
			return
		}
		f(strings.TrimSuffix(line, "\r"))
	}
}
