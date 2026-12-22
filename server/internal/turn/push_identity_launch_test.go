package turn_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type identityLaunch struct {
	t        *testing.T
	store    *memStore
	coord    *turn.Coordinator
	issuer   *recordingIssuer
	seen     []turn.PushIdentityInput
	captured harness.TurnRequest
}

func newIdentityLaunch(t *testing.T, answer *turn.PushIdentity, withTokens bool) *identityLaunch {
	t.Helper()
	f := &identityLaunch{t: t, store: newMemStore(), issuer: &recordingIssuer{}}
	f.store.targets["box"] = protocol.ExecutionTarget{ID: "box", NodeID: "local-node", Name: "Devbox", Kind: protocol.TargetKindSSH,
		Status: protocol.TargetStatusOnline, DefaultCwd: "/home/dev"}
	f.store.projects["proj-1"] = protocol.Project{ID: "proj-1", WorkspaceID: "default", Name: "repo", TargetID: "box", Cwd: "/home/dev/repo"}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		f.captured = req
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	route := func(_ context.Context, _, _, modelKey string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", BaseURL: "http://127.0.0.1:3425", ProviderModelID: modelKey}}
	}
	f.coord = turn.NewCoordinator(f.store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, route)
	f.coord.SetCaptainConfig("http://127.0.0.1:8618", nil)
	if withTokens {
		f.coord.SetTurnTokenIssuer(f.issuer)
	}
	f.coord.SetPushIdentitySource(func(_ context.Context, in turn.PushIdentityInput) turn.PushIdentity {
		f.seen = append(f.seen, in)
		return *answer
	})
	return f
}

// put adds a thread. A launch before may still have its title job reading the store.
func (f *identityLaunch) put(id string, th protocol.Thread) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.threads[id] = th
}

func (f *identityLaunch) run(id string, th protocol.Thread, in turn.StartTurnInput) harness.TurnRequest {
	f.t.Helper()
	th.ID, th.WorkspaceID, th.ProjectID, th.TargetID, th.Cwd = id, "default", "proj-1", "box", "/home/dev/repo"
	th.Harness, th.ModelKey, th.RouteID, th.Status = protocol.HarnessClaudeCode, "auto/claude-opus-5-5", "magpie", protocol.ThreadStatusIdle
	f.put(id, th)
	f.captured = harness.TurnRequest{}
	if _, err := f.coord.StartTurn(context.Background(), id, in); err != nil {
		f.t.Fatal(err)
	}
	if err := f.coord.WaitThreadIdle(context.Background(), id); err != nil {
		f.t.Fatal(err)
	}
	return f.captured
}

// The launch asks for the turn's person, and on a shared computer hands the helper this turn's
// own token, which ends with the turn.
func TestLaunchUsesThePersonsIdentity(t *testing.T) {
	answer := &turn.PushIdentity{Computer: turn.GitSharedComputer, RepoURL: "https://github.com/acme/api.git",
		AuthorName: "ada-gh", AuthorEmail: "201+ada-gh@users.noreply.github.com", Account: "@ada-gh on github.com"}
	f := newIdentityLaunch(t, answer, true)
	f.put("cap", protocol.Thread{ID: "cap", WorkspaceID: "default", IsCaptain: true, CreatedByUserID: "ada"})

	req := f.run("crew", protocol.Thread{CaptainID: "cap", CreatedByUserID: "bob"}, turn.StartTurnInput{Message: "go", UserID: "bob"})
	if len(f.seen) != 1 || f.seen[0].PersonID != "ada" || f.seen[0].Target.ID != "box" {
		t.Fatalf("asked for %+v, want the captain's owner", f.seen)
	}
	helper := req.ExtraEnv[turn.GitCredentialTokenEnv]
	if req.ExtraEnv["GIT_AUTHOR_NAME"] != "ada-gh" || helper != "ton_tt_"+req.TurnID ||
		!strings.Contains(req.ExtraEnv["GIT_CONFIG_PARAMETERS"], "credential.https://github.com/acme/api.git.helper=!ton git-credential") {
		t.Errorf("env = %+v", req.ExtraEnv)
	}
	if !strings.Contains(req.SystemInstructions, "ada-gh <201+ada-gh@users.noreply.github.com>") || !strings.Contains(req.SystemInstructions, turn.CommitCoAuthorTrailer) {
		t.Error("the brief must name the author and keep the Ton618 co-author line")
	}
	f.issuer.mu.Lock()
	revoked := strings.Join(f.issuer.revoked, ",")
	f.issuer.mu.Unlock()
	if !strings.Contains(revoked, helper) {
		t.Errorf("the helper's token outlives the turn: revoked %q", revoked)
	}

	*answer = turn.PushIdentity{Computer: turn.GitOwnComputer}
	req = f.run("own", protocol.Thread{CreatedByUserID: "ada"}, turn.StartTurnInput{Message: "go", UserID: "ada"})
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_CONFIG_PARAMETERS", "GIT_SSH_COMMAND", "GH_CONFIG_DIR", turn.GitIdentityEnv, turn.GitCredentialTokenEnv} {
		if v, ok := req.ExtraEnv[k]; ok {
			t.Errorf("own computer: %s = %q", k, v)
		}
	}
	if !strings.Contains(req.SystemInstructions, turn.CommitCoAuthorTrailer) {
		t.Error("own computer: the co-author line is missing")
	}
}

// Without a token the helper can't authenticate, so a push fails visibly. The computer's own login
// still never answers for the person.
func TestSharedComputerWithoutATurnTokenKeepsTheHelper(t *testing.T) {
	f := newIdentityLaunch(t, &turn.PushIdentity{Computer: turn.GitSharedComputer, RepoURL: "https://github.com/acme/api.git"}, false)
	req := f.run("th", protocol.Thread{CreatedByUserID: "ada"}, turn.StartTurnInput{Message: "go", UserID: "ada"})
	if !strings.Contains(req.ExtraEnv["GIT_CONFIG_PARAMETERS"], "'credential.helper='") || req.ExtraEnv[turn.GitCredentialTokenEnv] != "" {
		t.Errorf("env = %+v", req.ExtraEnv)
	}
}
