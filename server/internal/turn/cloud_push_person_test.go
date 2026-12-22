package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// What ton618 saves before a sandbox ends is the person's commit (TON-371), and a push the Git host
// refuses keeps the sandbox: it has the only copy of the work.
func TestCloudSavedWorkIsThePersonsAndSurvivesARefusal(t *testing.T) {
	for name, refuse := range map[string]bool{"accepted": false, "refused": true} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			remote := bareRemote(t)
			if refuse {
				hook := "#!/bin/sh\necho 'refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission' >&2\nexit 1\n"
				if err := os.WriteFile(filepath.Join(remote, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				return &harness.TurnOutcome{SessionID: "s"}, os.WriteFile(filepath.Join(req.Cwd, "work.txt"), []byte("work"), 0o600)
			})
			e.coord.SetPushIdentitySource(func(_ context.Context, in turn.PushIdentityInput) turn.PushIdentity {
				if in.Target.Kind != protocol.TargetKindCloud {
					t.Errorf("asked for %s", in.Target.Kind)
				}
				return turn.PushIdentity{Computer: turn.GitCloudComputer, AuthorName: "ada-gh", AuthorEmail: "201+ada-gh@users.noreply.github.com"}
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
			r, err := e.pg.GetCloudSandbox(ctx, live.ID)
			if err != nil {
				t.Fatal(err)
			}
			if refuse {
				if r.State != protocol.CloudSandboxPaused || !strings.Contains(r.Error, ".github/workflows/ci.yml") {
					t.Errorf("sandbox %s, %q: the only copy of the work must stay", r.State, r.Error)
				}
				return
			}
			got := gitT(t, remote, "log", "-1", "--format=%an <%ae>|%cn|%(trailers:key=Co-Authored-By,valueonly)", "ton/fix")
			if r.State != protocol.CloudSandboxPaused || !strings.HasPrefix(got, "ada-gh <201+ada-gh@users.noreply.github.com>|ada-gh|Ton618 <noreply@ton618.dev>") {
				t.Errorf("sandbox %s, commit %q", r.State, got)
			}
		})
	}
}
