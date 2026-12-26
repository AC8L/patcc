// Package cli is the patcc command line.
package cli

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
)

// Version is the version of patcc.
var Version = "0.1.0-dev"

// Exit statuses.
const (
	exitDone  = 0
	exitUsage = 2 // wrong command line
)

// Env is what a command may read and write.
type Env struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Getenv         func(string) string
}

type command struct {
	Usage string // the command line, starting with "patcc"
	Short string // one line for the list of commands
	Run   func(env *Env, args []string) int
}

// commands is filled by init functions, because help reads the table itself.
var commands = map[string]command{}

func init() {
	commands["help"] = command{
		Usage: "patcc help [command]",
		Short: "Show the commands, or how to use one",
		Run:   runHelp,
	}
	commands["version"] = command{
		Usage: "patcc version",
		Short: "Print the version",
		Run:   runVersion,
	}
}

// Main runs one command line, without the program name, and returns the
// exit status.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	env := &Env{Stdin: stdin, Stdout: stdout, Stderr: stderr, Getenv: os.Getenv}
	if len(args) == 0 {
		args = []string{"help"}
	}
	cmd, ok := commands[args[0]]
	if !ok {
		return unknownCommand(env, args[0])
	}
	return cmd.Run(env, args[1:])
}

func unknownCommand(env *Env, name string) int {
	fmt.Fprintf(env.Stderr, "patcc: unknown command %q\nRun \"patcc help\" for the list of commands.\n", name)
	return exitUsage
}

func wrongUsage(env *Env, name string) int {
	fmt.Fprintf(env.Stderr, "usage: %s\n", commands[name].Usage)
	return exitUsage
}

func runVersion(env *Env, args []string) int {
	if len(args) != 0 {
		return wrongUsage(env, "version")
	}
	fmt.Fprintf(env.Stdout, "patcc %s\n", Version)
	return exitDone
}

func runHelp(env *Env, args []string) int {
	switch len(args) {
	case 0:
		fmt.Fprint(env.Stdout, "patcc runs Hamlib's rigctld for Pat. Its service is \"patcc http\".\n\n"+
			"usage: patcc <command> [arguments]\n\nCommands:\n")
		for _, name := range slices.Sorted(maps.Keys(commands)) {
			fmt.Fprintf(env.Stdout, "  %-10s %s\n", name, commands[name].Short)
		}
	case 1:
		cmd, ok := commands[args[0]]
		if !ok {
			return unknownCommand(env, args[0])
		}
		fmt.Fprintf(env.Stdout, "usage: %s\n\n%s.\n", cmd.Usage, cmd.Short)
	default:
		return wrongUsage(env, "help")
	}
	return exitDone
}
