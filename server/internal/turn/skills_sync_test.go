package turn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type stubSkillsStore struct {
	mu          sync.Mutex
	skills      []protocol.WorkspaceSkill
	calledUsers []string
	returnAll   bool // simulates a buggy store ignoring userID filtering (defense-in-depth test)
	err         error
}

func (s *stubSkillsStore) ListWorkspaceSkillsForUser(_ context.Context, workspaceID, userID string) ([]protocol.WorkspaceSkill, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calledUsers = append(s.calledUsers, userID)
	if s.err != nil {
		return nil, s.err
	}
	var out []protocol.WorkspaceSkill
	for _, sk := range s.skills {
		if sk.WorkspaceID != "" && workspaceID != "" && sk.WorkspaceID != workspaceID {
			continue
		}
		if s.returnAll || sk.Scope == "workspace" || (userID != "" && sk.Scope == "personal" && sk.OwnerUserID == userID) {
			out = append(out, sk)
		}
	}
	return out, nil
}

func (s *stubSkillsStore) lastUser() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calledUsers) == 0 {
		return "<none>"
	}
	return s.calledUsers[len(s.calledUsers)-1]
}

var skillRoots = []string{".claude/skills", ".codex/skills", ".agents/skills"}

func assertSkillPresent(t *testing.T, home, slug, wantContent string) {
	t.Helper()
	for _, root := range skillRoots {
		p := filepath.Join(home, root, slug, "SKILL.md")
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("expected skill %s at %s: %v", slug, p, err)
		}
		if string(data) != wantContent {
			t.Fatalf("skill %s at %s = %q, want %q", slug, p, string(data), wantContent)
		}
	}
}

func assertSkillAbsent(t *testing.T, home, slug string) {
	t.Helper()
	for _, root := range skillRoots {
		p := filepath.Join(home, root, slug)
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("unexpected skill %s still present at %s", slug, p)
		}
	}
}

// TON-289: personal skills MUST NEVER be synced into workstreams, shared threads, integration
// threads, or workstream crew threads — only into private single-owner threads acting as creator.
func TestSyncSkillsToMachineIsolatesPersonalSkills(t *testing.T) {
	ctx := context.Background()
	wsSkill := protocol.WorkspaceSkill{
		ID: "sk-ws", WorkspaceID: "ws-1", Scope: "workspace", Name: "team-guide",
		Content: "# Team Guide", Enabled: true,
	}
	alicePersonal := protocol.WorkspaceSkill{
		ID: "sk-alice", WorkspaceID: "ws-1", Scope: "personal", OwnerUserID: "u-alice", Name: "alice-secret",
		Content: "# Alice Private Prompt", Files: map[string]string{"notes/token.txt": "top-secret"}, Enabled: true,
	}

	wsThread := protocol.Thread{
		ID: "ws-cap-1", WorkspaceID: "ws-1", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		Visibility: "private", CreatedByUserID: "u-alice",
	}
	sharedParent := protocol.Thread{
		ID: "parent-shared", WorkspaceID: "ws-1", Visibility: "private",
		CreatedByUserID: "u-alice", EditorUserIDs: []string{"u-bob"},
	}
	soloParent := protocol.Thread{
		ID: "parent-solo", WorkspaceID: "ws-1", Visibility: "private", CreatedByUserID: "u-alice",
	}
	lookup := &threadLookupStore{threads: map[string]protocol.Thread{
		wsThread.ID:     wsThread,
		sharedParent.ID: sharedParent,
		soloParent.ID:   soloParent,
	}}

	cases := []struct {
		name             string
		thread           protocol.Thread
		actingUser       string
		wantPersonalUser string
		wantPersonal     bool
	}{
		{
			name:             "workstream single creator private still workspace-only",
			thread:           wsThread,
			actingUser:       "u-alice",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "workstream with members",
			thread: protocol.Thread{
				ID: "ws-cap-2", WorkspaceID: "ws-1", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
				Visibility: "private", CreatedByUserID: "u-alice", EditorUserIDs: []string{"u-bob"},
			},
			actingUser:       "u-bob",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "workstream crew thread private",
			thread: protocol.Thread{
				ID: "crew-1", WorkspaceID: "ws-1", CaptainID: wsThread.ID,
				Visibility: "private", CreatedByUserID: "u-alice",
			},
			actingUser:       "u-alice",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "workspace-visible shared thread",
			thread: protocol.Thread{
				ID: "th-ws", WorkspaceID: "ws-1", Visibility: "workspace", CreatedByUserID: "u-alice",
			},
			actingUser:       "u-alice",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "legacy empty visibility thread defaults to workspace-shared",
			thread: protocol.Thread{
				ID: "th-empty-vis", WorkspaceID: "ws-1", Visibility: "", CreatedByUserID: "u-alice",
			},
			actingUser:       "u-alice",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "private thread with editor",
			thread: protocol.Thread{
				ID: "th-shared-priv", WorkspaceID: "ws-1", Visibility: "private",
				CreatedByUserID: "u-alice", EditorUserIDs: []string{"u-bob"},
			},
			actingUser:       "u-alice",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "integration thread of private captain",
			thread: protocol.Thread{
				ID: "th-int", WorkspaceID: "ws-1", Visibility: "private",
				CreatedByUserID: "u-alice", IntegrationBotID: "cap-alice",
			},
			actingUser:       "u-alice",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "private single-owner thread acting as another user",
			thread: protocol.Thread{
				ID: "th-priv-other-actor", WorkspaceID: "ws-1", Visibility: "private", CreatedByUserID: "u-alice",
			},
			actingUser:       "u-bob",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "side thread whose parent is shared",
			thread: protocol.Thread{
				ID: "side-shared", WorkspaceID: "ws-1", ParentThreadID: sharedParent.ID,
				Visibility: "private", CreatedByUserID: "u-alice",
			},
			actingUser:       "u-alice",
			wantPersonalUser: "",
			wantPersonal:     false,
		},
		{
			name: "side thread whose parent is private single-owner",
			thread: protocol.Thread{
				ID: "side-solo", WorkspaceID: "ws-1", ParentThreadID: soloParent.ID,
				Visibility: "private", CreatedByUserID: "u-alice",
			},
			actingUser:       "u-alice",
			wantPersonalUser: "u-alice",
			wantPersonal:     true,
		},
		{
			name: "private single-owner thread allows creator personal skills",
			thread: protocol.Thread{
				ID: "th-priv-solo", WorkspaceID: "ws-1", Visibility: "private", CreatedByUserID: "u-alice",
			},
			actingUser:       "u-alice",
			wantPersonalUser: "u-alice",
			wantPersonal:     true,
		},
		{
			name: "private single-owner personal captain allows creator personal skills",
			thread: protocol.Thread{
				ID: "cap-priv-solo", WorkspaceID: "ws-1", IsCaptain: true, Visibility: "private", CreatedByUserID: "u-alice",
			},
			actingUser:       "",
			wantPersonalUser: "u-alice",
			wantPersonal:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &stubSkillsStore{skills: []protocol.WorkspaceSkill{wsSkill, alicePersonal}}
			c := &Coordinator{store: lookup, skillsStore: st}
			tgt := newFakeMachineTarget(t)

			c.syncSkillsToMachine(ctx, tgt, tc.thread, tc.actingUser)

			if got := st.lastUser(); got != tc.wantPersonalUser {
				t.Fatalf("ListWorkspaceSkillsForUser userID = %q, want %q", got, tc.wantPersonalUser)
			}
			assertSkillPresent(t, tgt.home, "team-guide", "# Team Guide")
			if tc.wantPersonal {
				assertSkillPresent(t, tgt.home, "alice-secret", "# Alice Private Prompt")
				for _, root := range skillRoots {
					extra := filepath.Join(tgt.home, root, "alice-secret", "notes", "token.txt")
					if data, err := os.ReadFile(extra); err != nil || string(data) != "top-secret" {
						t.Fatalf("expected extra file at %s: data=%q err=%v", extra, string(data), err)
					}
				}
			} else {
				assertSkillAbsent(t, tgt.home, "alice-secret")
			}
		})
	}
}

// TON-289: if a private single-owner thread synced personal skills to a sandbox and is later
// shared (adding an editor or changing visibility to workspace), the next sync MUST remove
// previously synced personal skills from disk (even when the workspace has zero shared skills or
// the store errors) without disturbing unmanaged system skills.
func TestSyncSkillsToMachineWipesStalePersonalSkillsWhenShared(t *testing.T) {
	ctx := context.Background()
	alicePersonal := protocol.WorkspaceSkill{
		ID: "sk-alice", WorkspaceID: "ws-1", Scope: "personal", OwnerUserID: "u-alice", Name: "alice-secret",
		Content: "# Secret", Files: map[string]string{"cred.txt": "shhh"}, Enabled: true,
	}
	aliceOverride := protocol.WorkspaceSkill{
		ID: "sk-ov-p", WorkspaceID: "ws-1", Scope: "personal", OwnerUserID: "u-alice", Name: "deploy",
		Content: "# Alice Deploy", Files: map[string]string{"private-key.txt": "leak"}, Enabled: true,
	}
	wsDeploy := protocol.WorkspaceSkill{
		ID: "sk-ov-w", WorkspaceID: "ws-1", Scope: "workspace", Name: "deploy",
		Content: "# Team Deploy", Enabled: true,
	}

	t.Run("wipes personal skill and extra file when workspace skill exists", func(t *testing.T) {
		st := &stubSkillsStore{skills: []protocol.WorkspaceSkill{wsDeploy, alicePersonal, aliceOverride}}
		c := &Coordinator{skillsStore: st}
		tgt := newFakeMachineTarget(t)

		// Pre-existing unmanaged system skill must survive reconciliation.
		sysPath := filepath.Join(tgt.home, ".codex", "skills", ".system", "skill-creator", "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(sysPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sysPath, []byte("system"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Turn 1: private single-owner thread -> Alice's personal skills synced.
		priv := protocol.Thread{ID: "th-1", WorkspaceID: "ws-1", Visibility: "private", CreatedByUserID: "u-alice"}
		c.syncSkillsToMachine(ctx, tgt, priv, "u-alice")
		assertSkillPresent(t, tgt.home, "alice-secret", "# Secret")
		assertSkillPresent(t, tgt.home, "deploy", "# Alice Deploy")

		// Turn 2: thread is shared with Bob -> personal skills wiped, workspace skill restored without secret extra file.
		shared := priv
		shared.EditorUserIDs = []string{"u-bob"}
		c.syncSkillsToMachine(ctx, tgt, shared, "u-bob")

		assertSkillAbsent(t, tgt.home, "alice-secret")
		assertSkillPresent(t, tgt.home, "deploy", "# Team Deploy")
		for _, root := range skillRoots {
			leaked := filepath.Join(tgt.home, root, "deploy", "private-key.txt")
			if _, err := os.Stat(leaked); err == nil {
				t.Fatalf("stale personal extra file still present at %s", leaked)
			}
		}
		if data, err := os.ReadFile(sysPath); err != nil || string(data) != "system" {
			t.Fatalf("unmanaged system skill disturbed: data=%q err=%v", string(data), err)
		}
	})

	t.Run("wipes personal skill even when zero workspace skills exist", func(t *testing.T) {
		st := &stubSkillsStore{skills: []protocol.WorkspaceSkill{alicePersonal}}
		c := &Coordinator{skillsStore: st}
		tgt := newFakeMachineTarget(t)

		priv := protocol.Thread{ID: "th-2", WorkspaceID: "ws-1", Visibility: "private", CreatedByUserID: "u-alice"}
		c.syncSkillsToMachine(ctx, tgt, priv, "u-alice")
		assertSkillPresent(t, tgt.home, "alice-secret", "# Secret")

		shared := priv
		shared.Visibility = "workspace"
		c.syncSkillsToMachine(ctx, tgt, shared, "u-bob")
		assertSkillAbsent(t, tgt.home, "alice-secret")
	})

	t.Run("wipes personal skill on store error after thread becomes shared", func(t *testing.T) {
		st := &stubSkillsStore{skills: []protocol.WorkspaceSkill{alicePersonal}}
		c := &Coordinator{skillsStore: st}
		tgt := newFakeMachineTarget(t)

		priv := protocol.Thread{ID: "th-3", WorkspaceID: "ws-1", Visibility: "private", CreatedByUserID: "u-alice"}
		c.syncSkillsToMachine(ctx, tgt, priv, "u-alice")
		assertSkillPresent(t, tgt.home, "alice-secret", "# Secret")

		st.err = errors.New("db hiccup")
		shared := priv
		shared.EditorUserIDs = []string{"u-bob"}
		c.syncSkillsToMachine(ctx, tgt, shared, "u-bob")
		assertSkillAbsent(t, tgt.home, "alice-secret")
	})

	t.Run("defense in depth filters personal skills even if store ignores empty userID", func(t *testing.T) {
		st := &stubSkillsStore{
			skills:    []protocol.WorkspaceSkill{wsDeploy, alicePersonal},
			returnAll: true,
		}
		c := &Coordinator{skillsStore: st}
		tgt := newFakeMachineTarget(t)

		ws := protocol.Thread{
			ID: "ws-1", WorkspaceID: "ws-1", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
			Visibility: "private", CreatedByUserID: "u-alice", EditorUserIDs: []string{"u-bob"},
		}
		c.syncSkillsToMachine(ctx, tgt, ws, "u-bob")
		assertSkillPresent(t, tgt.home, "deploy", "# Team Deploy")
		assertSkillAbsent(t, tgt.home, "alice-secret")
		if got := strings.TrimSpace(st.lastUser()); got != "" {
			t.Fatalf("expected empty userID, got %q", got)
		}
	})
}

// TON-289: verify cloudInjector.Inject(StepHarnessConfig) and attachCloudSide both isolate
// personal skills and wipe stale personal skills when a reused sandbox's owner thread is shared.
func TestCloudInjectAndAttachSideIsolatePersonalSkills(t *testing.T) {
	ctx := context.Background()
	wsSkill := protocol.WorkspaceSkill{
		ID: "sk-ws", WorkspaceID: "ws-1", Scope: "workspace", Name: "team-guide",
		Content: "# Team Guide", Enabled: true,
	}
	alicePersonal := protocol.WorkspaceSkill{
		ID: "sk-alice", WorkspaceID: "ws-1", Scope: "personal", OwnerUserID: "u-alice", Name: "alice-secret",
		Content: "# Alice Secret", Enabled: true,
	}
	st := &stubSkillsStore{skills: []protocol.WorkspaceSkill{wsSkill, alicePersonal}}
	c := &Coordinator{skillsStore: st}
	tgt := newFakeMachineTarget(t)

	newRep := func() *checkoutReporter { return &checkoutReporter{c: c, stepStarted: map[string]time.Time{}} }

	// 1. Main private turn injects Alice's personal skill + workspace skill into the sandbox.
	owner := protocol.Thread{ID: "th-main", WorkspaceID: "ws-1", Visibility: "private", CreatedByUserID: "u-alice"}
	cl := &cloudLaunch{exec: tgt, rep: newRep(), owner: owner}
	inj := &cloudInjector{
		c:      c,
		cl:     cl,
		thread: &owner,
		owner:  &owner,
		l:      turnLaunch{input: StartTurnInput{UserID: "u-alice"}},
		res:    &turnResources{},
	}
	if err := inj.Inject(ctx, sandbox.StepHarnessConfig, &sandbox.InjectContext{}); err != nil {
		t.Fatalf("Inject StepHarnessConfig (private): %v", err)
	}
	assertSkillPresent(t, tgt.home, "team-guide", "# Team Guide")
	assertSkillPresent(t, tgt.home, "alice-secret", "# Alice Secret")

	// 2. Owner thread is later shared with Bob, and Bob attaches a side thread to the SAME running sandbox.
	ownerShared := owner
	ownerShared.EditorUserIDs = []string{"u-bob"}
	side := protocol.Thread{
		ID: "th-side", WorkspaceID: "ws-1", ParentThreadID: ownerShared.ID,
		Visibility: "private", CreatedByUserID: "u-bob", EditorUserIDs: []string{"u-alice"},
	}
	clReuse := &cloudLaunch{exec: tgt, rep: newRep(), reused: true, isSide: true, owner: ownerShared}
	if err := c.attachCloudSide(ctx, clReuse, side, ownerShared, "u-bob", &turnResources{}); err != nil {
		t.Fatalf("attachCloudSide (shared): %v", err)
	}
	assertSkillPresent(t, tgt.home, "team-guide", "# Team Guide")
	assertSkillAbsent(t, tgt.home, "alice-secret")

	// 3. Reused fallbackInject on a workstream never syncs creator personal skills.
	ws := protocol.Thread{
		ID: "ws-main", WorkspaceID: "ws-1", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		Visibility: "private", CreatedByUserID: "u-alice", EditorUserIDs: []string{"u-bob"},
	}
	tgtWS := newFakeMachineTarget(t)
	injWS := &cloudInjector{
		c:      c,
		cl:     &cloudLaunch{exec: tgtWS, rep: newRep(), owner: ws},
		thread: &ws,
		owner:  &ws,
		l:      turnLaunch{input: StartTurnInput{UserID: "u-bob"}},
		res:    &turnResources{},
	}
	if err := injWS.Inject(ctx, sandbox.StepHarnessConfig, &sandbox.InjectContext{}); err != nil {
		t.Fatalf("Inject StepHarnessConfig (workstream): %v", err)
	}
	assertSkillPresent(t, tgtWS.home, "team-guide", "# Team Guide")
	assertSkillAbsent(t, tgtWS.home, "alice-secret")
}

// flakySkillTarget wraps fakeMachineTarget so tests can inject ExecOnce transport errors or
// non-zero exit codes for the first failCount skill-sync calls while letting other commands run.
type flakySkillTarget struct {
	*fakeMachineTarget
	mu        sync.Mutex
	failCount int
	failErr   error
	failExit  int
	attempts  int
}

func (f *flakySkillTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if strings.Contains(req.Command, "synced-skills") || strings.Contains(req.Command, "synced-personal-skills") {
		f.mu.Lock()
		f.attempts++
		shouldFail := f.failCount > 0
		if shouldFail {
			f.failCount--
		}
		errToReturn := f.failErr
		exitToReturn := f.failExit
		f.mu.Unlock()
		if shouldFail {
			if errToReturn != nil {
				return nil, errToReturn
			}
			return &target.ExecResult{ExitCode: exitToReturn, Stderr: "permission denied"}, nil
		}
	}
	return f.fakeMachineTarget.ExecOnce(ctx, req)
}

func (f *flakySkillTarget) attemptCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts
}

func harnessStepStatus(rep *checkoutReporter) string {
	rep.mu.Lock()
	defer rep.mu.Unlock()
	if rep.cur == nil {
		return ""
	}
	for _, st := range rep.cur.Steps {
		if st.ID == protocol.CheckoutStepHarnessConfig {
			return st.Status
		}
	}
	return ""
}

// YM-250-1: when ExecOnce fails during stale personal-skill reconciliation, syncSkillsToMachine,
// cloudInjector.Inject(StepHarnessConfig), and attachCloudSide MUST retry boundedly and fail closed
// (never marking CheckoutStepHarnessConfig completed), while succeeding cleanly if a retry recovers.
func TestSyncSkillsFailClosedAndBoundedRetry(t *testing.T) {
	ctx := context.Background()
	wsSkill := protocol.WorkspaceSkill{
		ID: "sk-ws", WorkspaceID: "ws-1", Scope: "workspace", Name: "team-guide",
		Content: "# Team Guide", Enabled: true,
	}
	alicePersonal := protocol.WorkspaceSkill{
		ID: "sk-alice", WorkspaceID: "ws-1", Scope: "personal", OwnerUserID: "u-alice", Name: "alice-secret",
		Content: "# Alice Secret", Enabled: true,
	}

	seedPrivateSandbox := func(t *testing.T, skills []protocol.WorkspaceSkill) (*Coordinator, *stubSkillsStore, *fakeMachineTarget, protocol.Thread) {
		t.Helper()
		st := &stubSkillsStore{skills: skills}
		c := &Coordinator{skillsStore: st}
		tgt := newFakeMachineTarget(t)
		priv := protocol.Thread{ID: "th-main", WorkspaceID: "ws-1", Visibility: "private", CreatedByUserID: "u-alice"}
		if err := c.syncSkillsToMachine(ctx, tgt, priv, "u-alice"); err != nil {
			t.Fatalf("seed private sync: %v", err)
		}
		assertSkillPresent(t, tgt.home, "alice-secret", "# Alice Secret")
		return c, st, tgt, priv
	}

	t.Run("persistent ExecOnce transport error fails closed across sync, inject, and attachCloudSide", func(t *testing.T) {
		c, _, baseTgt, priv := seedPrivateSandbox(t, []protocol.WorkspaceSkill{wsSkill, alicePersonal})
		shared := priv
		shared.EditorUserIDs = []string{"u-bob"}
		side := protocol.Thread{
			ID: "th-side", WorkspaceID: "ws-1", ParentThreadID: shared.ID,
			Visibility: "private", CreatedByUserID: "u-bob", EditorUserIDs: []string{"u-alice"},
		}
		newRep := func() *checkoutReporter { return &checkoutReporter{c: c, stepStarted: map[string]time.Time{}} }

		// Direct syncSkillsToMachine fails after bounded retries.
		flaky := &flakySkillTarget{fakeMachineTarget: baseTgt, failCount: 10, failErr: errors.New("sandbox rpc timeout")}
		if err := c.syncSkillsToMachine(ctx, flaky, shared, "u-bob"); err == nil {
			t.Fatal("expected syncSkillsToMachine error on persistent ExecOnce failure")
		}
		if got := flaky.attemptCount(); got != skillSyncMaxAttempts {
			t.Fatalf("attempts = %d, want %d", got, skillSyncMaxAttempts)
		}

		// attachCloudSide fails closed and marks harness step as error (never completed).
		attachFlaky := &flakySkillTarget{fakeMachineTarget: baseTgt, failCount: 10, failErr: errors.New("sandbox offline")}
		attachRep := newRep()
		clAttach := &cloudLaunch{exec: attachFlaky, rep: attachRep, reused: true, isSide: true, owner: shared}
		if err := c.attachCloudSide(ctx, clAttach, side, shared, "u-bob", &turnResources{}); err == nil {
			t.Fatal("expected attachCloudSide error when personal skill wipe fails")
		}
		if st := harnessStepStatus(attachRep); st != protocol.CheckoutStepError {
			t.Fatalf("attachCloudSide harness step status = %q, want %q", st, protocol.CheckoutStepError)
		}

		// cloudInjector.Inject(StepHarnessConfig) fails closed on non-zero exit code and marks error.
		injFlaky := &flakySkillTarget{fakeMachineTarget: baseTgt, failCount: 10, failExit: 1}
		injRep := newRep()
		inj := &cloudInjector{
			c: c, cl: &cloudLaunch{exec: injFlaky, rep: injRep, owner: shared},
			thread: &shared, owner: &shared,
			l: turnLaunch{input: StartTurnInput{UserID: "u-bob"}}, res: &turnResources{},
		}
		if err := inj.Inject(ctx, sandbox.StepHarnessConfig, &sandbox.InjectContext{}); err == nil {
			t.Fatal("expected Inject(StepHarnessConfig) error on non-zero skill sync exit")
		}
		if st := harnessStepStatus(injRep); st != protocol.CheckoutStepError {
			t.Fatalf("Inject harness step status = %q, want %q", st, protocol.CheckoutStepError)
		}
	})

	t.Run("transient ExecOnce failure recovers on retry and wipes stale personal skills", func(t *testing.T) {
		c, _, baseTgt, priv := seedPrivateSandbox(t, []protocol.WorkspaceSkill{wsSkill, alicePersonal})
		shared := priv
		shared.EditorUserIDs = []string{"u-bob"}
		side := protocol.Thread{
			ID: "th-side", WorkspaceID: "ws-1", ParentThreadID: shared.ID,
			Visibility: "private", CreatedByUserID: "u-bob", EditorUserIDs: []string{"u-alice"},
		}
		flaky := &flakySkillTarget{fakeMachineTarget: baseTgt, failCount: 1, failErr: errors.New("transient eof")}
		rep := &checkoutReporter{c: c, stepStarted: map[string]time.Time{}}
		clAttach := &cloudLaunch{exec: flaky, rep: rep, reused: true, isSide: true, owner: shared}
		if err := c.attachCloudSide(ctx, clAttach, side, shared, "u-bob", &turnResources{}); err != nil {
			t.Fatalf("expected attachCloudSide to succeed on retry: %v", err)
		}
		if got := flaky.attemptCount(); got != 2 {
			t.Fatalf("attempts = %d, want 2", got)
		}
		if st := harnessStepStatus(rep); st != protocol.CheckoutStepCompleted {
			t.Fatalf("harness step status = %q, want %q", st, protocol.CheckoutStepCompleted)
		}
		assertSkillPresent(t, baseTgt.home, "team-guide", "# Team Guide")
		assertSkillAbsent(t, baseTgt.home, "alice-secret")
		if _, err := os.Stat(filepath.Join(baseTgt.home, ".ton618", "synced-personal-skills")); err == nil {
			t.Fatal("synced-personal-skills manifest should be removed after reconciliation")
		}
	})

	t.Run("store error + wipe failure fails closed when personal skills cannot be verified absent", func(t *testing.T) {
		c, st, baseTgt, priv := seedPrivateSandbox(t, []protocol.WorkspaceSkill{alicePersonal})
		st.err = errors.New("db unavailable")
		shared := priv
		shared.Visibility = "workspace"

		flaky := &flakySkillTarget{fakeMachineTarget: baseTgt, failCount: 10, failExit: 1}
		if err := c.syncSkillsToMachine(ctx, flaky, shared, "u-bob"); err == nil {
			t.Fatal("expected syncSkillsToMachine error when store fails and personal skill wipe fails")
		}

		// Once target recovers, wipe succeeds and removes both personal skill and manifest.
		if err := c.syncSkillsToMachine(ctx, baseTgt, shared, "u-bob"); err != nil {
			t.Fatalf("expected wipe recovery after store error: %v", err)
		}
		assertSkillAbsent(t, baseTgt.home, "alice-secret")
		if _, err := os.Stat(filepath.Join(baseTgt.home, ".ton618", "synced-personal-skills")); err == nil {
			t.Fatal("synced-personal-skills manifest should be absent after wipe")
		}
	})
}

