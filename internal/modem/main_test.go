package modem

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// standinVar makes the test binary a modem instead of a run of the tests.
const standinVar = "PATCC_MODEM_STANDIN"

// What the stand-in prints about the clients of its first port.
const (
	tookClient = "took a client"
	freeAgain  = "free again"
)

func TestMain(m *testing.M) {
	if os.Getenv(standinVar) != "" {
		standin(os.Args[1:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// standin is a pretend modem. It listens on the addresses in its arguments: the
// first takes commands, the others send back what they get. As a real one, each
// port serves one client at a time, resets any other, and takes the next only a
// moment after the one it served has left.
func standin(args []string) {
	flags := flag.NewFlagSet("standin", flag.ExitOnError)
	slow := flags.Duration("slow", 0, "wait before listening")
	fail := flags.Bool("fail", false, "print a line and exit 3")
	dieAfter := flags.Duration("die-after", 0, "exit this long after the first command")
	ignoreTerm := flags.Bool("ignore-term", false, "do not end when asked to")
	echo := flags.Bool("echo", false, "send back what the first port gets, too")
	pause := flags.Duration("pause", 30*time.Millisecond, "how long a port still counts a client that has left")
	touch := flags.String("touch", "", "only make this file, and exit")
	flags.Parse(args)

	if *touch != "" {
		if err := os.WriteFile(*touch, nil, 0o600); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		return
	}
	if *fail {
		fmt.Println("no such sound device")
		os.Exit(3)
	}
	if *ignoreTerm {
		signal.Ignore(syscall.SIGTERM)
	}
	time.Sleep(*slow)
	for i, addr := range flags.Args() {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		tell := func(line string) {
			if i == 0 {
				fmt.Println(line)
			}
		}
		go func() {
			var busy atomic.Bool
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				if !busy.CompareAndSwap(false, true) {
					c.(*net.TCPConn).SetLinger(0) // so that Close resets it
					c.Close()
					continue
				}
				tell(tookClient)
				go func() {
					if i > 0 || *echo {
						io.Copy(c, c)
					} else {
						commands(c, *dieAfter)
					}
					c.Close()
					time.Sleep(*pause)
					busy.Store(false)
					tell(freeAgain)
				}()
			}
		}()
	}
	fmt.Println("standing in")
	time.Sleep(time.Minute) // never outlive a test run that was killed
}

// commands answers VERSION, and to "SAY words" it says the words.
func commands(c net.Conn, dieAfter time.Duration) {
	r := bufio.NewReader(c)
	for {
		line, err := r.ReadString('\r')
		if err != nil {
			return
		}
		line = strings.TrimSuffix(line, "\r")
		if words, ok := strings.CutPrefix(line, "SAY "); ok {
			fmt.Fprintf(c, "%s\r", words)
		} else if line == "VERSION" {
			fmt.Fprint(c, "VERSION,1\r")
		}
		if dieAfter > 0 {
			time.AfterFunc(dieAfter, func() {
				fmt.Println("the sound device is gone")
				os.Exit(4)
			})
		}
	}
}
