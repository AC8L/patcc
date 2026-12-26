// Command patcc runs Hamlib's rigctld for Pat.
package main

import (
	"os"

	"github.com/AC8L/patcc/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
