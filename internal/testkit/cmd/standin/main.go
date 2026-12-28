// Command standin stands in for rigctl, rigctld or pat, whichever it is named
// as, for a trial run of a patcc that carries programs (scripts/dev-run.sh
// --carried). The file testkit.json beside it says which version it is and
// what rigctl lists.
package main

import (
	"fmt"
	"os"

	"github.com/AC8L/patcc/internal/testkit"
)

func main() {
	testkit.Run()
	fmt.Fprintln(os.Stderr, "standin: copy it to the name rigctl, rigctld or pat")
	os.Exit(2)
}
