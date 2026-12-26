// Package hamlib finds an installed Hamlib, lists the radio models it knows
// and builds the arguments for rigctld.
package hamlib

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Install is one Hamlib installation.
type Install struct{ Dir, Rigctl, Rigctld, Version string }

const versionTimeout = 10 * time.Second

var versionPattern = regexp.MustCompile(`Hamlib\s+(\d\S*)`)

// Find locates rigctl and rigctld in dir. With an empty dir it takes the
// rigctld that lookPath finds, and the rigctl beside it.
func Find(dir string, lookPath func(string) (string, error)) (Install, error) {
	if dir == "" {
		path, err := lookPath("rigctld")
		if err != nil {
			return Install{}, fmt.Errorf("rigctld not found on the PATH: %w", err)
		}
		dir = filepath.Dir(path)
	}
	// A bare program name would be searched for on the PATH again when run.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return Install{}, fmt.Errorf("Hamlib folder: %w", err)
	}

	inst := Install{
		Dir:     dir,
		Rigctl:  filepath.Join(dir, programName("rigctl")),
		Rigctld: filepath.Join(dir, programName("rigctld")),
	}
	var missing []string
	for _, path := range []string{inst.Rigctld, inst.Rigctl} {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			missing = append(missing, filepath.Base(path))
		}
	}
	if len(missing) > 0 {
		return Install{}, fmt.Errorf("%s not found in %s", strings.Join(missing, " and "), dir)
	}

	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, errOut, err := run(ctx, inst.Rigctld, "--version")
	if err != nil {
		return Install{}, err
	}
	match := versionPattern.FindSubmatch(out)
	if match == nil {
		return Install{}, fmt.Errorf("no Hamlib version in the output of %s --version: %q",
			inst.Rigctld, strings.TrimSpace(string(out)+string(errOut)))
	}
	inst.Version = string(match[1])
	return inst, nil
}

func programName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// run runs a Hamlib program directly, never through a shell. The two streams
// are kept apart so that one cannot break into a line of the other.
func run(ctx context.Context, path string, args ...string) (stdout, stderr []byte, err error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return nil, nil, fmt.Errorf("%s %s: %w: %s",
			path, strings.Join(args, " "), err, bytes.TrimSpace(errOut.Bytes()))
	}
	return out.Bytes(), errOut.Bytes(), nil
}
