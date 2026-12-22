package turn

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	tonThatKnows = `[ "$1 $2" = "git-credential probe" ]`
	tonTooOld    = `echo "Unknown command: $*" >&2; exit 1` // what the 0.2.1 release answers
)

// helperDevice is the shared device, where bob is a guest with a connected account. ton is the
// device's `ton` command ("" = none).
func helperDevice(t *testing.T, ton string) (*checkoutTestStore, *reqRunner, *Coordinator, *PushIdentity, func(string)) {
	t.Helper()
	store, gt, run, c, book := sharedDevice(t)
	book.byPerson["bob"] = GitAccess{Usable: true}
	dir := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(dir, "git")); err != nil {
		t.Fatal(err)
	}
	gt.path = dir + ":/usr/bin:/bin" // never the `ton` of the computer the test runs on
	install := func(script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "ton"), []byte("#!/bin/sh\necho x >> "+filepath.Join(dir, "asked")+"\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if ton != "" {
		install(ton)
	}
	id := &PushIdentity{Computer: GitSharedComputer, RepoURL: "https://github.com/acme/web.git", Connected: true, Account: "@bob-gh on github.com"}
	c.SetPushIdentitySource(func(context.Context, PushIdentityInput) PushIdentity { return *id })
	return store, run, c, id, install
}

// On a computer that isn't the person's own, `ton` hands git their account. Where it can't, the
// turn stops with the reason before the agent starts, and goes on once the computer has one that can.
func TestTurnStopsWhereTonCannotSignInToGit(t *testing.T) {
	for name, ton := range map[string]string{"too old": tonTooOld, "missing": ""} {
		t.Run(name, func(t *testing.T) {
			store, run, c, _, install := helperDevice(t, ton)
			got := say(t, c, store, "th-bob", "bob", nil)
			if got.Status != protocol.TurnStatusFailed || got.ErrorCode != ErrorCodeCheckoutFailed || run.count() != 0 {
				t.Fatalf("turn = %s %s %q, %d harness starts", got.Status, got.ErrorCode, got.ErrorMessage, run.count())
			}
			for _, want := range []string{"MacBook", "@bob-gh on github.com", "ton command"} {
				if !strings.Contains(got.ErrorMessage, want) {
					t.Errorf("message %q doesn't name %q", got.ErrorMessage, want)
				}
			}
			th, _ := store.GetThread(context.Background(), "th-bob")
			if st := th.CheckoutStatus; st == nil || st.Phase != protocol.CheckoutPhaseError || st.Fix != protocol.CheckoutFixRetry || st.Error != got.ErrorMessage {
				t.Errorf("the thread shows %+v", st)
			}
			// The failure isn't remembered: Retry asks the new command.
			install(tonThatKnows)
			if _, err := c.RetryCheckout(context.Background(), "th-bob", StartTurnInput{UserID: "bob"}); err != nil {
				t.Fatal(err)
			}
			_ = c.WaitThreadIdle(context.Background(), "th-bob")
			if run.count() != 1 {
				t.Error("the turn doesn't go on once ton can")
			}
		})
	}
}

func TestTonIsAskedOnlyWhereGitNeedsIt(t *testing.T) {
	for name, change := range map[string]func(*PushIdentity){
		"own computer":          func(id *PushIdentity) { id.Computer = GitOwnComputer },
		"cloud":                 func(id *PushIdentity) { id.Computer = GitCloudComputer },
		"no repository":         func(id *PushIdentity) { id.RepoURL = "" },
		"public, not connected": func(id *PushIdentity) { id.Connected, id.Account = false, "" },
	} {
		t.Run(name, func(t *testing.T) {
			store, run, c, id, _ := helperDevice(t, tonTooOld)
			change(id)
			if got := say(t, c, store, "th-bob", "bob", nil); got.Status == protocol.TurnStatusFailed || run.count() != 1 {
				t.Errorf("turn = %s %q", got.Status, got.ErrorMessage)
			}
		})
	}
}

// The server puts its own `ton` on the computer (TON-370), so an old one there doesn't matter. When
// that copy stops working, its yes is forgotten: the PATH is the same, the answer isn't.
func TestTheServersTonSignsInToGit(t *testing.T) {
	requireNode(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	old := systemNodes
	systemNodes = node
	t.Cleanup(func() { systemNodes = old })
	store, run, c, _, _ := helperDevice(t, tonTooOld)
	bundle := filepath.Join(t.TempDir(), "cli.js")
	works := filepath.Join(t.TempDir(), "works")
	writeBundle(t, works, "")
	writeBundle(t, bundle, "#!/usr/bin/env node\nimport { existsSync } from 'node:fs';\nprocess.exit(existsSync('"+works+"') ? 0 : 1);\n")
	c.SetCLIBundlePath(bundle)
	if got := say(t, c, store, "th-bob", "bob", nil); got.Status == protocol.TurnStatusFailed || run.count() != 1 {
		t.Fatalf("with the server's ton: %s %q", got.Status, got.ErrorMessage)
	}
	if err := os.Remove(works); err != nil {
		t.Fatal(err)
	}
	if got := say(t, c, store, "th-bob", "bob", nil); got.Status != protocol.TurnStatusFailed || run.count() != 1 || !strings.Contains(got.ErrorMessage, "can't sign in") {
		t.Errorf("after it stopped working: %s %q, %d harness starts", got.Status, got.ErrorMessage, run.count())
	}
}

// A yes is kept for a while, so that a conversation doesn't ask at every message.
func TestTonsYesIsRemembered(t *testing.T) {
	store, run, c, _, install := helperDevice(t, tonThatKnows)
	say(t, c, store, "th-bob", "bob", nil)
	install(tonTooOld)
	if got := say(t, c, store, "th-bob", "bob", nil); got.Status == protocol.TurnStatusFailed || run.count() != 2 {
		t.Errorf("second turn = %s %q", got.Status, got.ErrorMessage)
	}
}

// A captain's conversation goes on, and the agent knows why git can't sign in. Its automation's
// run stops: nobody reads along there.
func TestCaptainTalksOnWhereTonCannotSignInToGit(t *testing.T) {
	store, run, c, _, _ := helperDevice(t, tonTooOld)
	cap := store.threads["th-bob"]
	cap.IsCaptain = true
	store.threads["th-bob"] = cap
	if got := say(t, c, store, "th-bob", "bob", nil); got.Status == protocol.TurnStatusFailed || run.count() != 1 {
		t.Fatalf("turn = %s %q", got.Status, got.ErrorMessage)
	}
	if s := run.reqs[0].SystemInstructions; !strings.Contains(s, "Git on MacBook can't sign in as @bob-gh on github.com") || strings.Contains(s, "already authenticate") {
		t.Error("the agent isn't told that git can't sign in there")
	}
	got := say(t, c, store, "th-bob", "bob", &protocol.MessageSource{Kind: protocol.MessageSourceAutomation})
	if got.Status != protocol.TurnStatusFailed || run.count() != 1 {
		t.Errorf("automation = %s %q", got.Status, got.ErrorMessage)
	}
}
