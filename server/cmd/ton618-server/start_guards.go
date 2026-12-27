package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
)

// Starting the server writes at once: it migrates the database, ends the turns it takes for left
// over and rewrites files in ~/.ton618. The checks here come before that.

const serverUsage = `usage: ton618-server
       ton618-server <command> [flags]

Without a command it starts the server. Settings come from the environment; DATABASE_URL is
required (` + "`make server`" + ` sets the local one).

  seal-secrets | unseal-secrets   encrypt the stored secrets, or write them back as plain text
  password-user <command>         accounts for username + password sign-in
  storage <command>               check or move the file storage
  codex-usage [--turns] [--write] list Codex turns stored with a running total; --write corrects them
  event-log [--days n] [--turns]  what the pieces of ended turns take up, and which of them their blocks hold; only reads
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
	case command == "codex-usage", command == "event-log":
		needsDatabase, rest = !asksForHelp(rest), nil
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

// otherServerPatience is how long a start waits for a server that is shutting down.
const otherServerPatience = 10 * time.Second

// refuseSecondServer runs before the first write of a cold start and gives up when another server
// keeps using the database: starting ends the turns it takes for left over, and they would be the
// other one's. Every serving process holds the scheduler's lock.
//
// It is a safety net against a mistake, not a guarantee. It does not see a server that starts in the
// same second, one that takes the lock just after the look, or one that is without the lock for some
// seconds (after a reload or a restart of the database).
func refuseSecondServer(ctx context.Context, store *db.DB, patience time.Duration, logger *log.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, patience+10*time.Second)
	defer cancel()
	deadline := time.Now().Add(patience)
	for {
		session, err := store.AdvisoryLockHolder(ctx, automations.LeaderLockID)
		if err != nil {
			logger.Printf("warning: could not look for another server on this database: %v", err)
			return nil
		}
		if session == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("another ton618-server is using this database (database session %d). Stop it first, reload it instead (`make reload`), or give this one its own DATABASE_URL. If its computer is gone, Postgres notices in about a minute: start again then", session)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
