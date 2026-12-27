// Command patcc runs Hamlib's rigctld for Pat.
package main

import (
	_ "embed"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/AC8L/patcc/internal/cli"
)

// versionFile is the file VERSION, which holds patcc's version.
//
//go:embed VERSION
var versionFile string

// versionPattern is MAJOR.MINOR.PATCH with an optional -suffix, and at most
// one newline at the end.
var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?\n?$`)

// parseVersion returns the version in the text of the file VERSION.
func parseVersion(text string) (string, error) {
	if !versionPattern.MatchString(text) {
		return "", fmt.Errorf("the file VERSION holds %q, not a version such as 1.2.3 or 1.2.3-rc.1", text)
	}
	return strings.TrimSuffix(text, "\n"), nil
}

func main() {
	version, err := parseVersion(versionFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "patcc: %v\n", err)
		os.Exit(2)
	}
	cli.Version = version
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
