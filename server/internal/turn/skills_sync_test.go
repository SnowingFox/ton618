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

