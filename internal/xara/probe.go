package xara

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Program is what a program file has told of itself.
type Program struct {
	Path, Version string
	DriveMax      bool // it knows --drive-max-db
}

// Probe asks the xara at path for its version and its help, which is all it
// runs. The context limits the time of both.
func Probe(ctx context.Context, path string) (Program, error) {
	printed, warned, err := ask(ctx, path, "--version")
	if err != nil {
		return Program{}, err
	}
	first, _, _ := strings.Cut(printed, "\n")
	words := strings.Fields(first)
	if len(words) < 2 || words[0] != "xara" {
		return Program{}, fmt.Errorf("%s is not xara: --version printed %q", path, strings.TrimSpace(printed+warned))
	}
	help, more, err := ask(ctx, path, "--help")
	if err != nil {
		return Program{}, err
	}
	return Program{Path: path, Version: words[1], DriveMax: strings.Contains(help+more, "--drive-max-db")}, nil
}

// ask runs the program with one option, never through a shell.
func ask(ctx context.Context, path, option string) (stdout, stderr string, err error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, path, option)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	// A process that the program started may hold the output open after it.
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("%s %s: %w", path, option, Failure(ctx, err, errOut.Bytes()))
	}
	return out.String(), errOut.String(), nil
}

// Failure is the error of a run of xara that ctx limited, in words for the
// operator, with what the program wrote to stderr if that is anything.
func Failure(ctx context.Context, err error, stderr []byte) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded): // err is that of the kill
		err = errors.New("it did not end in time")
	case ctx.Err() != nil:
		err = ctx.Err()
	}
	if said := bytes.TrimSpace(stderr); len(said) > 0 {
		return fmt.Errorf("%w: %s", err, said)
	}
	return err
}
