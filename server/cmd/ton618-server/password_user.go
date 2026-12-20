package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
)

const passwordUserUsage = `usage: ton618-server password-user <command> [flags]

Accounts for username + password sign-in (TON618_PASSWORD_SIGNIN=1, testing only).
Run on the server host; it talks to the server's database directly.

  create  --username <name> [--email <addr>] [--name <display>] [--password-stdin]
  reset   --username <name> [--password-stdin]      set a new password
  disable --username <name>                         stop password sign-in
  enable  --username <name>
  list

Without --password-stdin a random 20-character password is generated and printed once on
stdout. Passwords are never written to the log.
`

// runPasswordUserCommand is `ton618-server password-user …` (TON-189).
func runPasswordUserCommand(args []string, cfg config.Config, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stderr, passwordUserUsage)
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet("password-user "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "", "username")
	email := fs.String("email", "", "email (optional)")
	name := fs.String("name", "", "display name (optional)")
	fromStdin := fs.Bool("password-stdin", false, "read the password from the first line of stdin")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(stderr, "password-user: %v\n", err)
		return 1
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		fmt.Fprintf(stderr, "password-user: migrate: %v\n", err)
		return 1
	}
	if err := passwordUser(ctx, store, cmd, *username, *email, *name, *fromStdin, stdin, stdout); err != nil {
		fmt.Fprintf(stderr, "password-user %s: %v\n", cmd, err)
		return 1
	}
	if !cfg.PasswordSignIn && cmd != "list" {
		fmt.Fprintln(stderr, "note: TON618_PASSWORD_SIGNIN is not set for this environment; the server only offers password sign-in when it is")
	}
	return 0
}

func passwordUser(ctx context.Context, store *db.DB, cmd, rawUsername, email, name string, fromStdin bool, stdin io.Reader, stdout io.Writer) error {
	if cmd == "list" {
		accts, err := store.ListPasswordAccounts(ctx)
		if err != nil {
			return err
		}
		for _, a := range accts {
			state := "enabled"
			if a.DisabledAt != nil {
				state = "disabled"
			}
			fmt.Fprintf(stdout, "%-24s %-8s %-32s %s\n", a.Username, state, a.Email, a.UserID)
		}
		return nil
	}
	username, err := auth.NormalizeUsername(rawUsername)
	if err != nil {
		return err
	}
	acct, lookupErr := store.GetPasswordAccountByLogin(ctx, username)
	exists := lookupErr == nil && strings.EqualFold(acct.Username, username)
	if lookupErr != nil && !errors.Is(lookupErr, db.ErrNotFound) {
		return lookupErr
	}
	switch cmd {
	case "disable", "enable":
		if !exists {
			return fmt.Errorf("no password account %q", username)
		}
		if err := store.SetPasswordAccountDisabled(ctx, acct.UserID, cmd == "disable"); err != nil {
			return err
		}
		if cmd == "disable" {
			// Disabling an account revokes all of its active sessions (TON-269), matching reset.
			if _, err := store.RevokeOtherUserSessions(ctx, acct.UserID, "", time.Now()); err != nil {
				return err
			}
		}
		fmt.Fprintf(stdout, "%s %sd\n", username, cmd)
		return nil
	case "create", "reset":
	default:
		return fmt.Errorf("unknown command %q\n\n%s", cmd, passwordUserUsage)
	}
	if cmd == "create" && exists {
		return fmt.Errorf("%q already exists (use reset)", username)
	}
	if cmd == "reset" && !exists {
		return fmt.Errorf("no password account %q", username)
	}
	password, generated, err := readOrGeneratePassword(fromStdin, stdin)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if cmd == "reset" {
		if err := store.SetPasswordHash(ctx, acct.UserID, hash); err != nil {
			return err
		}
		// A reset ends every session of the account.
		if _, err := store.RevokeOtherUserSessions(ctx, acct.UserID, "", time.Now()); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "password reset for %s\n", username)
	} else {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" {
			if email, err = auth.NormalizeEmail(email); err != nil {
				return err
			}
			if config.IsMockEmail(email) {
				return errors.New("that email domain is reserved for developer mock users")
			}
			if _, err := store.GetUserByEmailGlobal(ctx, email); err == nil {
				return fmt.Errorf("a user with email %s already exists", email)
			}
		}
		if strings.TrimSpace(name) == "" {
			name = username
		}
		u, _, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{Email: email, Name: name})
		if err != nil {
			return err
		}
		if err := store.CreatePasswordAccount(ctx, u.ID, username, hash); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "created %s (user %s)\n", username, u.ID)
	}
	if generated {
		fmt.Fprintf(stdout, "password: %s\n", password)
	}
	return nil
}

func readOrGeneratePassword(fromStdin bool, stdin io.Reader) (string, bool, error) {
	if !fromStdin {
		pw, err := auth.GeneratePassword(20)
		return pw, true, err
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", false, err
	}
	pw := strings.TrimRight(line, "\r\n")
	if err := auth.ValidatePassword(pw); err != nil {
		return "", false, err
	}
	return pw, false, nil
}
