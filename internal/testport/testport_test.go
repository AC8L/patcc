package testport

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/AC8L/patcc/internal/netport"
)

const childEnv = "PATCC_TESTPORT_CHILD"

// As a child of TestProcessesShareNothing this only says which ports it got.
func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		port, err := block()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(port)
		fmt.Scanln() // keeps its part until the parent has looked
		return
	}
	os.Exit(m.Run())
}

func TestBlocks(t *testing.T) {
	seen := map[int]int{}
	for i := range 3 * blocks {
		port := Block(t)
		if port < first+size || port+size > first+parts*partSize || port%size != 0 {
			t.Fatalf("port %d is not the first of a block between %d and %d", port, first+size, first+parts*partSize)
		}
		if last, ok := seen[port]; ok && i-last < blocks/2 {
			t.Fatalf("port %d came again after %d others", port, i-last)
		}
		seen[port] = i
		if !netport.Free(port) {
			t.Fatalf("port %d is in use", port)
		}
	}
}

// The port that keeps this process's part for it is never handed out.
func TestKeepsItsPart(t *testing.T) {
	port := Block(t)
	keeper := port - port%partSize
	if (keeper-first)%partSize != 0 || netport.Free(keeper) {
		t.Errorf("nothing holds port %d, the first of this process's part", keeper)
	}
}

// Two test processes that run at the same time get different ports.
func TestProcessesShareNothing(t *testing.T) {
	mine := Block(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self)
	child.Env = append(os.Environ(), childEnv+"=1")
	child.Stderr = os.Stderr
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	defer in.Close()
	buf := make([]byte, 32)
	n, _ := out.Read(buf)
	theirs, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	if err != nil {
		t.Fatalf("the child said %q", buf[:n])
	}
	if mine/partSize == theirs/partSize {
		t.Errorf("both processes have ports from %d on", mine-mine%partSize)
	}
}

// The system gives the local port of every outgoing connection, and of every
// listener that asks for port 0, from a range of its own. A numbered port from
// that range can be taken at any moment.
func TestOutsideTheSystemsRange(t *testing.T) {
	low := 49152 // macOS, Windows and the BSDs
	if runtime.GOOS == "linux" {
		data, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
		if err != nil {
			t.Skip(err)
		}
		if _, err := fmt.Sscan(string(data), &low); err != nil {
			t.Fatalf("%q: %v", data, err)
		}
	}
	if end := first + parts*partSize; end > low {
		t.Errorf("the tests' ports go up to %d, and this system takes local ports from %d on", end-1, low)
	}
}

// A port stays free when other goroutines start programs: a child has a copy of
// every listener of this process until its program runs, also of the one with
// which the port was tried.
func TestFreeWhileProgramsStart(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					exec.Command(self, "-test.run=^$").Run()
				}
			}
		})
	}
	defer wg.Wait()
	defer close(stop)
	for range 1000 {
		if port := Block(t); !netport.Free(port) {
			t.Fatalf("port %d is in use just after it was given out", port)
		}
	}
}
