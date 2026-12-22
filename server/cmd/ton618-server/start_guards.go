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
// over and rewrites files in ~/.ton618. The checks here come before all of that.

const serverUsage = `usage: ton618-server
       ton618-server <command> [flags]

Without a command it starts the server. Settings come from the environment; DATABASE_URL is
required (` + "`make server`" + ` sets the local one).

  seal-secrets | unseal-secrets   encrypt the stored secrets, or write them back as plain text
  password-user <command>         accounts for username + password sign-in
  storage <command>               check or move the file storage
  help                            print this
`

func asksForHelp(arg string) bool { return arg == "-h" || arg == "--help" || arg == "help" }

// checkStart refuses arguments the server does not know, and a server or command that would fall
// back to the default database: on a developer's computer that is the live one. exit is the exit
// code when it must not go on.
func checkStart(args []string, getenv func(string) string, stdout, stderr io.Writer) (exit int, stop bool) {
	needsDatabase := true
	if len(args) > 0 {
		unknown := ""
		switch args[0] {
		case "seal-secrets", "unseal-secrets":
			if len(args) > 1 {
				if asksForHelp(args[1]) {
					fmt.Fprint(stdout, serverUsage)
					return 0, true
				}
				unknown = args[1]
			}
		case "password-user":
			needsDatabase = len(args) > 1 && !asksForHelp(args[1])
		case "storage":
			needsDatabase = false
		default:
			if asksForHelp(args[0]) {
				fmt.Fprint(stdout, serverUsage)
				return 0, true
			}
			unknown = args[0]
		}
		if unknown != "" {
			fmt.Fprintf(stderr, "ton618-server: unknown argument %q\n\n%s", unknown, serverUsage)
			return 2, true
		}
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

// serverLockID is the lock every serving process holds on its database: the scheduler's. It is
// given up when a process starts to drain, so a draining one never keeps the next from starting.
const serverLockID = automations.LeaderLockID

// soleServer makes sure no other server uses the database before this one ends its "left over"
// turns: they would be the other one's running turns.
type soleServer struct {
	patience time.Duration // for a server that is shutting down
	takeover time.Duration // a live server may be without the lock this long, after a reload or a database restart
	dead     time.Duration // a live server uses its lock's connection every few seconds
	logger   *log.Logger
}

func newSoleServer(logger *log.Logger) soleServer {
	return soleServer{patience: 10 * time.Second, takeover: 7 * time.Second, dead: 2 * time.Minute, logger: logger}
}

func (s soleServer) check(ctx context.Context, store *db.DB) error {
	started := time.Now()
	var freeSince time.Time
	for {
		holder, err := store.AdvisoryLockHolder(ctx, serverLockID)
		if err != nil {
			return err
		}
		if holder != nil && holder.Quiet < s.dead {
			freeSince = time.Time{}
			if time.Since(started) >= s.patience {
				return fmt.Errorf("another ton618-server is using this database (database session %d). Stop it first, reload it instead (`make reload`), or give this one its own DATABASE_URL", holder.PID)
			}
		} else {
			if freeSince.IsZero() {
				freeSince = time.Now()
			}
			active, err := store.HasActiveTurns(ctx)
			if err != nil {
				return err
			}
			if !active || time.Since(freeSince) >= s.takeover {
				return nil
			}
			if s.logger != nil {
				s.logger.Printf("turns are stored as running; making sure for %s that no other server runs them", s.takeover)
				s.logger = nil // once
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
