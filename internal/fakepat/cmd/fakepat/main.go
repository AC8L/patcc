// Command fakepat serves a pretend Pat for trial runs of patcc:
//
//	fakepat -addr 127.0.0.1:PORT [-config FILE]
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
)

// builtin is the config used when no file is given.
const builtin = `{"mycall":"N0CALL","secure_login_password":"","locator":"JO59jw",
 "gpsd":{"enable_http":false,"addr":"localhost:2947"},"hamlib_rigs":{},
 "ardop":{"rig":""},"ax25":{"rig":""},"pactor":{"rig":""},"varafm":{"rig":""},"varahf":{"rig":""}}`

// reloadTime is how long the pretend Pat is away after each reload, as a real one
// is while it starts anew.
const reloadTime = time.Second

// newServer is the pretend Pat that the program serves.
func newServer(config string) *fakepat.Server {
	s := fakepat.New(config)
	s.SetReloadTime(reloadTime)
	return s
}

func main() {
	addr := flag.String("addr", "", "address to listen on, 127.0.0.1:PORT (required)")
	file := flag.String("config", "", "file holding the config to start with")
	flag.Parse()

	if err := fakepat.CheckAddr(*addr); err != nil {
		log.Print(err)
		os.Exit(2)
	}
	config := builtin
	if *file != "" {
		data, err := os.ReadFile(*file)
		if err != nil {
			log.Fatal(err)
		}
		if !json.Valid(data) || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
			log.Fatalf("%s: not a JSON object", *file)
		}
		config = string(data)
	}

	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("pretend Pat listening on http://%s", l.Addr())
	log.Fatal(http.Serve(l, newServer(config).Handler()))
}
