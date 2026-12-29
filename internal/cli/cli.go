// Package cli is the patcc command line.
package cli

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"

	"github.com/AC8L/patcc/internal/carried"
)

// Version is the version of patcc. The program sets it from the file VERSION;
// a test binary keeps this one.
var Version = "0.0.0"

// Build says which build this is: empty for a build from source, "draft.N" for
// the build service's draft N, and "release" for a release. It is set with
// -ldflags "-X github.com/AC8L/patcc/internal/cli.Build=release".
var Build string

// VersionText is the version as patcc shows it.
func VersionText(version, build string) string {
	switch build {
	case "":
		return version + "-dev"
	case "release":
		return version
	}
	return version + "-" + build
}

// Exit statuses.
const (
	exitDone   = 0
	exitFailed = 1 // could not
	exitUsage  = 2 // wrong command line
)

// Env is what a command may read and write.
type Env struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	// Carried is what this patcc carries; a command learns it nowhere else.
	Carried func() (carried.Set, error)
}

type command struct {
	Usage string // the command line, starting with "patcc"
	Short string // one line for the list of commands
	Run   func(env *Env, args []string) int
}

// commands is filled by init functions, because help reads the table itself.
var commands = map[string]command{}

// hidden are the commands for the build service alone, which help does not list.
var hidden = map[string]func(env *Env, args []string) int{"carried-check": runCarriedCheck}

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
	for name, cmd := range map[string]command{
		"http": {"patcc http [-a ADDRESS] [--with-pat] [--env NAME=VALUE]... [--no-window]",
			"Run the service: the web page and each radio's rigctld", runHTTP},
		"install": {"patcc install [--with-pat] [--boot[=false]] [-a ADDRESS] [--env NAME=VALUE]... [--no-start] [--user NAME]\n       patcc install --show",
			"Start the service at login", runInstall},
		"uninstall": {"patcc uninstall [--no-stop] [--user NAME]",
			"No longer start the service at login", runUninstall},
		"stop": {"patcc stop [--yes]",
			"Stop the service, with its radios and the Pat it started", runStop},
		"status": {"patcc status",
			"Show the radios, Hamlib and Pat", runStatus},
		"models": {"patcc models [TEXT]",
			"List Hamlib's radio models, or those matching the text", runModels},
		"components": {"patcc components [--json]",
			"Name the third-party programs that patcc carries", runComponents},
		"ports": {"patcc ports",
			"List the serial ports", runPorts},
		"add": {"patcc add NAME --port DEVICE --model MODEL [--speed N] [--keying cat|rts|dtr|none] [--extra \"ARGS\"] [--leave-lines] [--tcp-port N] [--vfo A|B]",
			"Set up a radio and start it", runAdd},
		"edit": {"patcc edit NAME [--rename NEW] [--port DEVICE] [--model MODEL] [--speed N] [--keying cat|rts|dtr|none] [--extra \"ARGS\"] [--leave-lines] [--tcp-port N] [--vfo A|B] [--yes]",
			"Change a radio", runEdit},
		"remove": {"patcc remove NAME [--yes]",
			"Remove a radio", runRemove},
		"on": {"patcc on NAME",
			"Switch a radio on", runOn},
		"off": {"patcc off NAME [--yes]",
			"Switch a radio off", runOff},
		"restart": {"patcc restart NAME [--yes]",
			"Start a radio's rigctld again", runRestart},
		"move": {"patcc move NAME [--to PORT] [--yes]",
			"Move a radio to another TCP port", runMove},
		"output": {"patcc output NAME",
			"Show what a radio's rigctld printed last", runOutput},
		"log": {"patcc log [NAME] [-n N]",
			"Show what patcc did, and when", runLog},
		"pat": {"patcc pat [start | stop [--yes] | add NAME | apply]",
			"Show Pat's state, start or stop Pat, or give it a radio", runPat},
		"settings": {"patcc settings [--pat-addr URL] [--pat-bin PATH] [--hamlib-dir DIR] [--first-port N] [--with-pat[=false]] [--xara-bin PATH] [--xara-hf-addr HOST:PORT] [--xara-fm-addr HOST:PORT] [--first-modem-port N]",
			"Show patcc's settings, or change those that are given", runSettings},
		"hamlib": {"patcc hamlib rescan",
			"Look for Hamlib again, as after installing it or changing its folder", runHamlib},
		"audio": {"patcc audio",
			"List the sound devices that a modem can use", runAudio},
		"bind": {"patcc bind RADIO --mode hf|fm [--capture ID] [--playback ID] [--drive D] [--fm-width narrow|wide] [--registered[=false]] [--extra \"ARGS\"] [--yes]",
			"Bind XARA to a radio, or change the binding", runBind},
		"unbind": {"patcc unbind RADIO --mode hf|fm [--yes]",
			"Remove a radio's binding of XARA", runUnbind},
		"modem": {"patcc modem RADIO [stop [--yes]]",
			"Show a radio's modem, or stop it", runModem},
		"use": {"patcc use hf|fm RADIO|none [--modem xara]",
			"Choose the radio for Pat's VARA HF or VARA FM", runUse},
	} {
		commands[name] = cmd
	}
}

// Main runs one command line, without the program name, and returns the
// exit status.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// Before anything is started. That the AppImage's file is gone is for the
	// commands that need it to say.
	if _, inside, _ := ownAppImage(); inside {
		if err := keepOpenFiles(); err != nil {
			fmt.Fprintf(stderr, "patcc: cannot keep the AppImage's open files from the programs that patcc starts: %v\n", err)
		}
	}
	return dispatch(&Env{Stdin: stdin, Stdout: stdout, Stderr: stderr,
		Getenv: os.Getenv, Carried: carried.Embedded}, args)
}

// dispatch is Main in the surroundings that env gives.
func dispatch(env *Env, args []string) int {
	if len(args) == 0 {
		// A double-click on an AppImage gives no words. That its file is gone
		// does not keep patcc from serving.
		if _, inside, _ := ownAppImage(); inside {
			return runDesktop(env)
		}
		args = []string{"help"}
	}
	if run, ok := hidden[args[0]]; ok {
		return run(env, args[1:])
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
	fmt.Fprintf(env.Stdout, "patcc %s\n", VersionText(Version, Build))
	return exitDone
}

func runHelp(env *Env, args []string) int {
	switch len(args) {
	case 0:
		fmt.Fprint(env.Stdout, "patcc (Pat command and control) runs Hamlib's rigctld for Pat. Its service is \"patcc http\".\n\n"+
			"usage: patcc <command> [arguments]\n\nCommands:\n")
		for _, name := range slices.Sorted(maps.Keys(commands)) {
			fmt.Fprintf(env.Stdout, "  %-10s %s\n", name, commands[name].Short)
		}
		fmt.Fprint(env.Stdout, "\n\"patcc help COMMAND\" tells more about a command, and \"patcc COMMAND --help\" lists its options too.\n"+
			"Commands that use the service take --addr ADDRESS (or PATCC_ADDR) and --json.\n"+
			"An AppImage started without words, as by a double-click, serves with Pat and\n"+
			"opens the page, or only opens the page of the patcc that already runs.\n"+
			"The manual is in the folder man of the project, at github.com/AC8L/patcc: \"man ./man/patcc.1\".\n")
	case 1:
		if _, ok := commands[args[0]]; !ok {
			return unknownCommand(env, args[0])
		}
		printHelp(env, args[0])
		if !slices.Contains(withoutOptions, args[0]) {
			fmt.Fprintf(env.Stdout, "\n\"patcc %s --help\" lists the options.\n", args[0])
		}
	default:
		return wrongUsage(env, "help")
	}
	return exitDone
}

// withoutOptions are the commands that take no option.
var withoutOptions = []string{"help", "version"}

// printHelp prints how to use a command and what it does.
func printHelp(env *Env, name string) {
	cmd := commands[name]
	fmt.Fprintf(env.Stdout, "usage: %s\n\n%s.\n", cmd.Usage, cmd.Short)
	if text := more[name]; text != "" {
		fmt.Fprintf(env.Stdout, "\n%s\n", text)
	}
}
