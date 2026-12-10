package main

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// command is one `ton618-daemon <name>` subcommand. run receives the arguments after the
// name and returns the process exit code.
type command struct {
	summary string
	run     func(args []string) int
}

// commands holds every subcommand. Other workstreams add theirs from their own file with
// registerCommand in an init function (e.g. `checkpoint` in checkpoint.go), so dispatch never
// needs editing.
var commands = map[string]command{}

func registerCommand(name, summary string, run func(args []string) int) {
	if _, dup := commands[name]; dup {
		panic("ton618-daemon: duplicate subcommand " + name)
	}
	commands[name] = command{summary: summary, run: run}
}

func init() {
	registerCommand("daemon", "Run as the desktop app's edge node (the default when only flags are given)", runDaemonMode)
	registerCommand("machine", "Run inside a cloud machine (configured from TON618_* environment)", runMachineMode)
	registerCommand("pair", "Pair this computer with a ton618 server by approval code, then run", runPair)
	registerCommand("run", "Run with the configuration saved by `pair` (~/.ton618/daemon.json)", runSaved)
	registerCommand("credential", "Git credential helper: get|store|erase (asks the running machine daemon)", runCredential)
	registerCommand("version", "Print the version", func([]string) int {
		fmt.Println(versionString())
		return 0
	})
}

// dispatch picks the subcommand. No arguments, or a first argument that is a flag, keeps the
// original flag-only invocation (`ton618-daemon --server ws://… --name …`) as daemon mode.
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
	if name == "checkpoint" {
		// Portable checkpoints are the environment/checkpoint workstream's (W3) subcommand,
		// registered from its own file once merged.
		fmt.Fprintln(stderr, "ton618-daemon checkpoint: not implemented in W1")
		return 2
	}
	fmt.Fprintf(stderr, "ton618-daemon: unknown command %q\n\n", name)
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprintf(w, "ton618-daemon %s\n\nUsage:\n  ton618-daemon [--server ws://host:port/ws/nodes] [--name NAME] [flags]\n  ton618-daemon <command> [args]\n\nCommands:\n", versionString())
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
	fmt.Fprintf(os.Stderr, "ton618-daemon: "+format+"\n", args...)
	return 1
}
