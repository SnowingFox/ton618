package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-377: neither of ton618's own pushes, at the end of a turn and before the sandbox ends,
// publishes a secret file. The sandbox's events name what stayed behind.
func TestCloudPushesNeverPublishSecretFiles(t *testing.T) {
	const secretText = "SYNTHETIC_NOT_A_REAL_SECRET"
	write := func(dir, name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Error(err)
		}
	}
	for name, tc := range map[string]struct {
		agent  func(cwd string)
		pushed string // a file that must be on the remote branch ("" = the branch is not there)
		event  string
		state  protocol.CloudSandboxState // of the sandbox after the move
	}{
		"uncommitted": {
			agent:  func(cwd string) { write(cwd, ".env", secretText); write(cwd, "work.txt", "work") },
			pushed: "work.txt", event: protocol.CloudEventWIPPushed, state: protocol.CloudSandboxPaused,
		},
		"committed, then deleted": {
			agent: func(cwd string) {
				write(cwd, ".env", secretText)
				gitT(t, cwd, "add", "-A")
				gitT(t, cwd, "commit", "-qm", "add")
				gitT(t, cwd, "rm", "-q", ".env")
				gitT(t, cwd, "commit", "-qm", "remove")
				write(cwd, "later.txt", "ordinary work")
			},
			event: protocol.CloudEventWIPFailed, state: protocol.CloudSandboxPaused,
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			remote := bareRemote(t)
			e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				tc.agent(req.Cwd)
				return &harness.TurnOutcome{SessionID: "s"}, nil
			})
			if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
				t.Fatal(err)
			}
			if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
				t.Fatal(err)
			}
			live, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
			if err != nil {
				t.Fatal(err)
			}
			e.svc.EndThread(ctx, "th-cloud", protocol.CloudEndMoved)

			// .env is only in the sandbox, and after a refused push later.txt too.
			if r, err := e.pg.GetCloudSandbox(ctx, live.ID); err != nil || r.State != tc.state {
				t.Errorf("sandbox %s (%s), %v, want %s", r.State, r.EndReason, err, tc.state)
			}
			if strings.Contains(gitT(t, remote, "cat-file", "--batch-all-objects", "--batch"), secretText) {
				t.Error("a secret file reached the remote")
			}
			if tc.pushed == "" {
				if refs := gitT(t, remote, "for-each-ref", "refs/heads/ton/fix"); refs != "" {
					t.Errorf("the branch was pushed: %s", refs)
				}
			} else if files := gitT(t, remote, "ls-tree", "-r", "--name-only", "ton/fix"); files != tc.pushed {
				t.Errorf("files on the remote: %q, want %q", files, tc.pushed)
			}
			evs, err := e.pg.ListCloudSandboxEvents(ctx, live.ID, 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			var last db.CloudEventRow
			for _, ev := range evs {
				if ev.Type == protocol.CloudEventWIPPushed || ev.Type == protocol.CloudEventWIPFailed {
					last = ev
				}
			}
			names, _ := last.Data["not_saved"].([]any)
			if last.Type != tc.event || len(names) != 1 || names[0] != ".env" {
				t.Errorf("event %s %v, want %s naming .env", last.Type, last.Data, tc.event)
			}
		})
	}
}

// seenNow is a sandbox as a person sees it at this moment.
func seenNow(t *testing.T, store *db.DB, id string) sandbox.Seen {
	t.Helper()
	r, err := store.GetCloudSandbox(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return sandbox.Seen{Disk: db.CloudDiskUse{Ref: r.ProviderRef, Use: r.UseCount}, NoSave: r.State != protocol.CloudSandboxRunning || r.SaveFailedAt != nil}
}
