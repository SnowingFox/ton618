package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/hotreload"
)

// Starting the server writes at once: it migrates the database, ends the turns it takes for left
// over and rewrites files in ~/.ton618. The checks here and in database_owner.go come before that.

const serverUsage = `usage: ton618-server
       ton618-server <command> [flags]

Without a command it starts the server. Settings come from the environment; DATABASE_URL is
required (` + "`make server`" + ` sets the local one).

  seal-secrets | unseal-secrets   encrypt the stored secrets, or write them back as plain text
  password-user <command>         accounts for username + password sign-in
  storage <command>               check or move the file storage
  help                            print this
`

func asksForHelp(args []string) bool {
	return len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help")
}

// checkStart refuses arguments the server does not know, and a server or command that would fall
// back to the default database: on a developer's computer that is the live one. exit is the exit
// code when it must not go on.
func checkStart(args []string, getenv func(string) string, stdout, stderr io.Writer) (exit int, stop bool) {
	command, rest := "", args
	if len(args) > 0 {
		command, rest = args[0], args[1:]
	}
	needsDatabase := true
	switch {
	case len(args) == 0:
	case command == "password-user":
		needsDatabase, rest = len(rest) > 0 && !asksForHelp(rest), nil // it reads its own arguments
	case command == "storage":
		needsDatabase, rest = false, nil
	case command == "seal-secrets" || command == "unseal-secrets":
	default:
		rest = args
	}
	if asksForHelp(rest) {
		fmt.Fprint(stdout, serverUsage)
		return 0, true
	}
	if len(rest) > 0 {
		fmt.Fprintf(stderr, "ton618-server: unknown argument %q\n\n%s", rest[0], serverUsage)
		return 2, true
	}
	// A hot reload keeps the settings of the server that starts it, also when that one is older and
	// runs on the default.
	handedOver := strings.TrimSpace(getenv(hotreload.EnvInheritedListenerFD)) != ""
	if needsDatabase && !handedOver && strings.TrimSpace(getenv("DATABASE_URL")) == "" {
		fmt.Fprintln(stderr, "ton618-server: DATABASE_URL is not set. Set it to the database this server should use; `make server` uses the local one.")
		return 2, true
	}
	return 0, false
}
