package turn_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A crew turn in a workspace that pushes as its GitHub App (TON-348) gets the repo-scoped
// credential helper, the bot identity and the brief note; a side thread (read-only) and a
// device-git workspace get none of it. The resolver sees who acts and whether anyone does.
func TestCoordinatorInjectsAppPushIdentity(t *testing.T) {
	store := newMemStore()
	store.targets["ssh-devbox"] = protocol.ExecutionTarget{ID: "ssh-devbox", NodeID: "local-node", Name: "Devbox",
		Kind: protocol.TargetKindSSH, Status: protocol.TargetStatusOnline, DefaultCwd: "/home/dev"}
	store.projects["proj-1"] = protocol.Project{ID: "proj-1", WorkspaceID: "default", Name: "repo", TargetID: "ssh-devbox", Cwd: "/home/dev/repo"}
	crew := protocol.Thread{ID: "crew-1", WorkspaceID: "default", ProjectID: "proj-1", TargetID: "ssh-devbox", Cwd: "/home/dev/repo",
		Branch: "feat/api", Title: "Build API", Harness: protocol.HarnessClaudeCode, ModelKey: "auto/claude-opus-5-5", RouteID: "magpie",
		Status: protocol.ThreadStatusIdle, CaptainID: "cap-1", CreatedByUserID: "u-owner"}
	store.threads[crew.ID] = crew

	var captured harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		captured = req
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	route := func(_ context.Context, _, _, modelKey string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", BaseURL: "http://127.0.0.1:3425", ProviderModelID: modelKey}}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, route)
	coord.SetCaptainConfig("http://127.0.0.1:8618", nil)
	issuer := &recordingIssuer{}
	coord.SetTurnTokenIssuer(issuer) // the helper authenticates with the turn's own token

	var seen []turn.PushIdentityInput
	useApp := true
	coord.SetPushIdentitySource(func(_ context.Context, in turn.PushIdentityInput) turn.PushIdentity {
		seen = append(seen, in)
		return turn.PushIdentity{Repo: "acme/api", UseApp: useApp, BotName: "app[bot]", BotEmail: "9+app[bot]@users.noreply.github.com",
			CoAuthor: "alice <7+alice@users.noreply.github.com>"}
	})
	run := func(threadID string, in turn.StartTurnInput) harness.TurnRequest {
		t.Helper()
		captured = harness.TurnRequest{}
		if _, err := coord.StartTurn(context.Background(), threadID, in); err != nil {
			t.Fatalf("StartTurn %s: %v", threadID, err)
		}
		if err := coord.WaitThreadIdle(context.Background(), threadID); err != nil {
			t.Fatalf("WaitThreadIdle %s: %v", threadID, err)
		}
		return captured
	}

	req := run(crew.ID, turn.StartTurnInput{Message: "ship it", UserID: "u-owner"})
	if req.ExtraEnv[turn.GitIdentityEnv] != turn.GitIdentityApp || req.ExtraEnv["GIT_AUTHOR_NAME"] != "app[bot]" ||
		!strings.Contains(req.ExtraEnv["GIT_CONFIG_PARAMETERS"], "credential.https://github.com/acme/api.git.helper=!ton git-credential") {
		t.Fatalf("app push env missing: %+v", req.ExtraEnv)
	}
	if !strings.Contains(req.SystemInstructions, "## GitHub identity") || !strings.Contains(req.SystemInstructions, "Co-authored-by: alice <7+alice@users.noreply.github.com>") ||
		!strings.Contains(req.SystemInstructions, turn.CommitCoAuthorTrailer) {
		t.Fatalf("brief note missing: %q", req.SystemInstructions)
	}
	if len(seen) != 1 || seen[0].ActingUserID != "u-owner" || seen[0].Unattended || seen[0].Target.ID != "ssh-devbox" {
		t.Fatalf("resolver input = %+v", seen)
	}
	// The helper's token is this turn's own (issued for it even though this target's CLI gets
	// none) and is revoked when the turn ends.
	helper := req.ExtraEnv[turn.GitCredentialTokenEnv]
	if helper == "" || helper != "ton_tt_"+req.TurnID {
		t.Fatalf("helper token = %q (turn %s)", helper, req.TurnID)
	}
	issuer.mu.Lock()
	revoked := strings.Join(issuer.revoked, ",")
	issuer.mu.Unlock()
	if !strings.Contains(revoked, helper) {
		t.Fatalf("helper token not revoked at turn end: %q", revoked)
	}

	// An automation's turn is unattended.
	run(crew.ID, turn.StartTurnInput{Message: "nightly", Source: &protocol.MessageSource{Kind: protocol.MessageSourceAutomation}})
	if len(seen) != 2 || !seen[1].Unattended {
		t.Fatalf("automation turn must be unattended: %+v", seen)
	}

	// Device git: nothing changes in the environment or the brief.
	useApp = false
	req = run(crew.ID, turn.StartTurnInput{Message: "again", UserID: "u-owner"})
	if _, ok := req.ExtraEnv[turn.GitIdentityEnv]; ok || req.ExtraEnv["GIT_CONFIG_PARAMETERS"] != "" || req.ExtraEnv[turn.GitCredentialTokenEnv] != "" ||
		strings.Contains(req.SystemInstructions, "## GitHub identity") {
		t.Fatalf("device identity must not touch git: %+v", req.ExtraEnv)
	}

	// A read-only side thread never asks (it must not push at all).
	useApp = true
	side := crew
	side.ID, side.ParentThreadID, side.CaptainID = "side-1", crew.ID, ""
	store.threads[side.ID] = side
	n := len(seen)
	req = run(side.ID, turn.StartTurnInput{Message: "look", UserID: "u-owner"})
	if len(seen) != n || req.ExtraEnv["GIT_CONFIG_PARAMETERS"] != "" {
		t.Fatalf("side thread got push identity: %+v", req.ExtraEnv)
	}
}

// Without a token issuer the helper can't authenticate: Automatic keeps the device's git login
// (no helper is configured), a required App keeps the helper so the push fails visibly.
func TestCoordinatorAppPushNeedsATurnToken(t *testing.T) {
	store := newMemStore()
	store.targets["ssh-devbox"] = protocol.ExecutionTarget{ID: "ssh-devbox", NodeID: "local-node", Name: "Devbox",
		Kind: protocol.TargetKindSSH, Status: protocol.TargetStatusOnline, DefaultCwd: "/home/dev"}
	store.projects["proj-1"] = protocol.Project{ID: "proj-1", WorkspaceID: "default", Name: "repo", TargetID: "ssh-devbox", Cwd: "/home/dev/repo"}
	store.threads["crew-2"] = protocol.Thread{ID: "crew-2", WorkspaceID: "default", ProjectID: "proj-1", TargetID: "ssh-devbox", Cwd: "/home/dev/repo",
		Harness: protocol.HarnessClaudeCode, ModelKey: "auto/claude-opus-5-5", RouteID: "magpie", Status: protocol.ThreadStatusIdle, CreatedByUserID: "u-owner"}
	var captured harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		captured = req
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	route := func(_ context.Context, _, _, modelKey string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", BaseURL: "http://127.0.0.1:3425", ProviderModelID: modelKey}}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, route)
	coord.SetCaptainConfig("http://127.0.0.1:8618", nil)
	required := false
	coord.SetPushIdentitySource(func(context.Context, turn.PushIdentityInput) turn.PushIdentity {
		return turn.PushIdentity{Repo: "acme/api", UseApp: true, Required: required}
	})
	for _, req := range []bool{false, true} {
		required = req
		captured = harness.TurnRequest{}
		if _, err := coord.StartTurn(context.Background(), "crew-2", turn.StartTurnInput{Message: "go", UserID: "u-owner"}); err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(context.Background(), "crew-2"); err != nil {
			t.Fatal(err)
		}
		hasHelper := strings.Contains(captured.ExtraEnv["GIT_CONFIG_PARAMETERS"], "git-credential")
		if hasHelper != req || captured.ExtraEnv[turn.GitCredentialTokenEnv] != "" {
			t.Fatalf("required=%v: helper=%v env=%+v", req, hasHelper, captured.ExtraEnv)
		}
	}
}
