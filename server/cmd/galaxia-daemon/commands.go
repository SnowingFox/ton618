package main

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// command is one `galaxia-daemon <name>` subcommand. run receives the arguments after the
// name and returns the process exit code.
type command struct {
	summary string
	run     func(args []string) int
}

// commands holds every subcommand. Additional subcommands register from their own files with
// registerCommand in an init function, so dispatch never needs editing.
var commands = map[string]command{}

func registerCommand(name, summary string, run func(args []string) int) {
	if _, dup := commands[name]; dup {
		panic("galaxia-daemon: duplicate subcommand " + name)
	}
	commands[name] = command{summary: summary, run: run}
}

func init() {
	registerCommand("daemon", "Run as the desktop app's edge node (the default when only flags are given)", runDaemonMode)
	registerCommand("machine", "Run inside a cloud machine (configured from GALAXIA_* environment)", runMachineMode)
	registerCommand("pair", "Pair this computer with a galaxia server, then keep it connected as a background service", runPair)
	registerCommand("run", "Run in this terminal with the pairing saved by `pair` (~/.galaxia/daemon.json)", runSaved)
	registerCommand("credential", "Git credential helper: get|store|erase (asks the running machine daemon)", runCredential)
	registerCommand("version", "Print the version", func([]string) int {
		fmt.Println(versionString())
		return 0
	})
}

// dispatch picks the subcommand. No arguments, or a first argument that is a flag, keeps the
// original flag-only invocation (`galaxia-daemon --server ws://… --name …`) as daemon mode.
func dispatch(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		if len(args) == 1 && (args[0] == "--version" || args[0] == "-version") {
			fmt.Fprintln(stdout, versionString())
			return 0
		}
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-help" || args[0] == "-h") {
			usage(stdout)
			return 0
		}
		return commands["daemon"].run(args)
	}
	name := args[0]
	if name == "help" {
		usage(stdout)
		return 0
	}
	if cmd, ok := commands[name]; ok {
		return cmd.run(args[1:])
	}
	fmt.Fprintf(stderr, "galaxia-daemon: unknown command %q\n\n", name)
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprintf(w, "galaxia-daemon %s\n\nUsage:\n  galaxia-daemon [--server ws://host:port/ws/nodes] [--name NAME] [flags]\n  galaxia-daemon <command> [args]\n\nCommands:\n", versionString())
	names := make([]string, 0, len(commands))
	for name := range commands {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(w, "  %-11s %s\n", name, commands[name].summary)
	}
}

func fatalf(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, "galaxia-daemon: "+format+"\n", args...)
	return 1
}
