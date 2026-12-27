package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/dirs"
	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/service"
)

const carriesNothing = "This patcc carries no third-party programs."

// runComponents names what patcc carries. It asks no service and writes nothing.
func runComponents(env *Env, args []string) int {
	c := newCmdline(env, "components")
	c.flags.BoolVar(&c.json, "json", false, "print the list as JSON")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	set, err := env.Carried()
	if err != nil {
		return c.end(err)
	}
	if c.json {
		m := set.Manifest()
		// Empty lists, not null, when nothing is carried.
		m.Components = append([]carried.Component{}, m.Components...)
		m.Files = append([]carried.File{}, m.Files...)
		data, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return c.end(err)
		}
		c.printJSON(data)
		return exitDone
	}
	if !set.Carries() {
		fmt.Fprintln(env.Stdout, carriesNothing)
		return exitDone
	}
	state, err := dirs.State(env.Getenv)
	if err != nil {
		return c.end(err)
	}

	fmt.Fprint(env.Stdout, "Third-party components\n\n")
	for _, program := range set.Programs() {
		printComponent(env, set, program, "")
	}
	dir := filepath.Join(service.CarriedRoot(state), set.ID())
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		fmt.Fprintf(env.Stdout, "\nUnpacked into %s\n", dir)
	} else {
		fmt.Fprintf(env.Stdout, "\nNot unpacked yet; \"patcc http\" unpacks them into %s\n", dir)
	}
	return exitDone
}

// printComponent prints a component and, further in, those that are part of it.
func printComponent(env *Env, set carried.Set, c carried.Component, indent string) {
	fmt.Fprintf(env.Stdout, "%s%s %s\n", indent, c.Name, c.Version)
	indent += "  "
	fmt.Fprintf(env.Stdout, "%sbuilt from: %s\n%slicence: %s\n%ssource: %s\n",
		indent, c.From, indent, c.Licence, indent, c.Source)
	if c.Note != "" {
		fmt.Fprintf(env.Stdout, "%snote: %s\n", indent, c.Note)
	}
	for _, part := range set.Manifest().Components {
		if part.Inside == c.ID {
			printComponent(env, set, part, indent)
		}
	}
}

// checkTimeout is how long each program may take that carried-check runs.
const checkTimeout = 10 * time.Second

// runCarriedCheck is for the build service: it runs what this patcc carries and
// says where that is not what the manifest says.
func runCarriedCheck(env *Env, args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(env.Stderr, "usage: patcc carried-check")
		return exitUsage
	}
	set, err := env.Carried()
	if err != nil {
		fmt.Fprintln(env.Stderr, err)
		return exitFailed
	}
	if !set.Carries() {
		fmt.Fprintln(env.Stdout, carriesNothing)
		return exitDone
	}
	problems := checkCarried(set)
	for _, problem := range problems {
		fmt.Fprintln(env.Stderr, problem)
	}
	if len(problems) > 0 {
		return exitFailed
	}
	fmt.Fprintln(env.Stdout, "The carried programs are as their manifest says.")
	return exitDone
}

// checkCarried unpacks the set into a folder of its own, which it removes again,
// runs the programs there and nowhere else, and returns what is wrong.
func checkCarried(set carried.Set) (problems []string) {
	wrong := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	dir, err := os.MkdirTemp("", "patcc-carried-check-*")
	if err == nil {
		defer os.RemoveAll(dir)
		dir, err = filepath.Abs(dir) // a program is run by its whole path
	}
	if err == nil {
		_, err = set.Unpack(dir)
	}
	if err != nil {
		wrong("the carried programs cannot be unpacked: %v", err)
		return problems
	}

	// Where a component's program is once unpacked, "" when it has none.
	program := func(component, name string) string {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		return set.Path(dir, component+"/"+name)
	}
	// version checks that what a program says of itself holds the manifest's
	// version of its component.
	version := func(c carried.Component, path string, env []string, arg string) {
		said, err := output(path, env, arg)
		if err != nil {
			wrong("%s: %v", c.ID, err)
		} else if !strings.Contains(said, c.Version) {
			wrong("%s: the manifest says version %q, but %s %s says %q",
				c.ID, c.Version, filepath.Base(path), arg, strings.TrimSpace(said))
		}
	}

	// The models that are carried for one Hamlib alone.
	var alone []int
	for _, c := range set.Manifest().Components {
		alone = append(alone, c.Models...)
	}
	for _, c := range set.Manifest().Components {
		rigctld, rigctl := program(c.ID, "rigctld"), program(c.ID, "rigctl")
		if rigctld == "" && rigctl == "" {
			continue
		}
		if rigctld == "" || rigctl == "" {
			wrong("%s: a Hamlib needs both rigctld and rigctl, but only one of them is carried", c.ID)
			continue
		}
		version(c, rigctld, nil, "--version")
		list, err := output(rigctl, nil, "-l")
		if err != nil {
			wrong("%s: %v", c.ID, err)
			continue
		}
		listed := map[int]bool{}
		for _, m := range hamlib.ParseModels([]byte(list)) {
			listed[m.ID] = true
		}
		if len(c.Models) == 0 {
			for _, id := range alone {
				if listed[id] {
					wrong("%s: it must not list model %d, which is carried for another Hamlib, but it does", c.ID, id)
				}
			}
		}
		for _, id := range c.Models {
			if !listed[id] {
				wrong("%s: it must list model %d, which it is carried for, but it does not", c.ID, id)
			}
		}
	}

	pat, ok := set.Component("pat")
	if path := program("pat", "pat"); ok && path != "" {
		// Pat makes its folders and its log even to say its version.
		env := slices.Concat(os.Environ(), []string{
			"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
			"XDG_DATA_HOME=" + filepath.Join(dir, "data"),
			"XDG_STATE_HOME=" + filepath.Join(dir, "state"),
		})
		version(pat, path, env, "version")
	}
	return problems
}

// output runs a carried program, in env when that is not nil, and returns what
// it printed on both of its streams.
func output(path string, env []string, arg string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, arg)
	cmd.Env = env
	cmd.WaitDelay = time.Second
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s failed: %w: %s", filepath.Base(path), arg, err, strings.TrimSpace(errOut.String()))
	}
	// Apart, so that one stream cannot break into a line of the other.
	return out.String() + "\n" + errOut.String(), nil
}
