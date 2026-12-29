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
		fmt.Fprintf(env.Stdout, "\nNot unpacked yet; patcc unpacks them into %s when it first needs them\n", dir)
	}
	return exitDone
}

// printComponent prints a component and, further in, those that are part of it.
func printComponent(env *Env, set carried.Set, c carried.Component, indent string) {
	fmt.Fprintf(env.Stdout, "%s%s %s\n", indent, c.Name, c.Version)
	indent += "  "
	fmt.Fprintf(env.Stdout, "%sbuilt from: %s\n", indent, c.From)
	if c.BuiltBy != "" {
		fmt.Fprintf(env.Stdout, "%sbuilt by: %s\n", indent, c.BuiltBy)
	}
	fmt.Fprintf(env.Stdout, "%slicence: %s\n%ssource: %s\n", indent, c.Licence, indent, c.Source)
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
// says where that is not what the manifest says. Carrying nothing is a failure.
// When all is right it prints what the programs said, for who reads the log.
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
	// The build service checks only a patcc that should carry programs. Components
	// without any file are not nothing: their programs are missing.
	if len(set.Manifest().Components) == 0 {
		fmt.Fprintln(env.Stderr, carriesNothing)
		return exitFailed
	}
	report, problems := checkCarried(set)
	for _, problem := range problems {
		fmt.Fprintln(env.Stderr, problem)
	}
	if len(problems) > 0 {
		return exitFailed
	}
	for _, line := range report {
		fmt.Fprintln(env.Stdout, line)
	}
	fmt.Fprintln(env.Stdout, "The carried programs are as their manifest says.")
	return exitDone
}

// checkCarried unpacks the set into a folder of its own, which it removes again,
// runs the programs there and nowhere else, and returns where that was with what
// the programs said, and what is wrong.
func checkCarried(set carried.Set) (report, problems []string) {
	note := func(format string, args ...any) { report = append(report, fmt.Sprintf(format, args...)) }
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
		return report, problems
	}
	note("Unpacked into %s", dir)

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
		} else {
			line, _, _ := strings.Cut(strings.TrimSpace(said), "\n")
			note("%s: %s", c.ID, strings.TrimSpace(line))
		}
	}

	// The models that are carried for one Hamlib alone.
	var alone []int
	for _, c := range set.Manifest().Components {
		alone = append(alone, c.Models...)
	}
	for _, c := range set.Manifest().Components {
		if c.Version == "" { // every text would hold it
			wrong("%s: the manifest gives no version for it", c.ID)
		}
		// Every program, a component inside no other, is one that patcc runs:
		// without its files patcc would take the one on the PATH instead.
		if c.ID == "pat" && len(c.Models) == 0 {
			if path := program(c.ID, "pat"); path != "" {
				// Pat makes its folders even to say its version. It takes them from
				// these variables on every system, Windows too, when they are whole paths.
				env := slices.Concat(os.Environ(), []string{
					"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
					"XDG_DATA_HOME=" + filepath.Join(dir, "data"),
					"XDG_STATE_HOME=" + filepath.Join(dir, "state"),
				})
				version(c, path, env, "version")
			} else if c.Inside == "" {
				wrong("%s: no program pat is carried for it", c.ID)
			}
			continue
		}
		if c.ID == "xara" && len(c.Models) == 0 {
			// These two questions and no other: a start would be a modem, and
			// --list-devices would open the sound system of the build's machine.
			if path := program(c.ID, "xara"); path != "" {
				version(c, path, nil, "--version")
				// XARA without the drive change gives the same version, so only
				// its help tells the two apart.
				const option = "--drive-max-db"
				if said, err := output(path, nil, "--help"); err != nil {
					wrong("%s: %v", c.ID, err)
				} else if !strings.Contains(said, option) {
					wrong("%s: xara --help does not name %s: the drive change is not in it", c.ID, option)
				} else {
					note("%s: its help names %s", c.ID, option)
				}
			} else if c.Inside == "" {
				wrong("%s: no program xara is carried for it", c.ID)
			}
			continue
		}
		rigctld, rigctl := program(c.ID, "rigctld"), program(c.ID, "rigctl")
		switch {
		case rigctld == "" && rigctl == "":
			if c.Inside == "" || len(c.Models) > 0 {
				wrong("%s: no rigctld and no rigctl are carried for it", c.ID)
			}
			continue
		case rigctld == "":
			wrong("%s: no rigctld is carried for it", c.ID)
			continue
		case rigctl == "":
			wrong("%s: no rigctl is carried for it", c.ID)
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
		note("%s: %d models", c.ID, len(listed))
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
	return report, problems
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
