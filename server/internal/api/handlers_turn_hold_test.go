package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// The hold on new turns over HTTP (TON-386): only the operator sets it; people's messages are saved.
func TestTurnHoldAPI(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	end := func() { _, _ = store.EndTurnHold(context.Background(), "test") }
	end()
	t.Cleanup(end)
	base := t.TempDir()
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	runner := &heldTurnRunner{release: make(chan struct{}), started: make(chan string, 8)}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	t.Cleanup(func() {
		close(runner.release)
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(c)
	})
	cfg := config.Config{AuthMode: "jwt"}
	cfg.OfficialGateway.OwnerUserID = "u-op"
	router := NewServer(Dependencies{Config: cfg, DB: store, NodeHub: hub, Coordinator: coord}).Router()
	do := func(p *auth.Principal, method, path string, body any, out any) int {
		t.Helper()
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		rec := httptest.NewRecorder()
		withPrincipal(router, p).ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
		if out != nil && rec.Code < 300 {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
			}
		}
		return rec.Code
	}
	all := []auth.Scope{auth.ScopeAll}
	op := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, UserID: "u-op", Role: auth.RoleOwner, Scopes: all}
	owner := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID, Role: auth.RoleOwner, Scopes: all}
	agent := &auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, UserID: "u-op", ThreadID: "th", Role: auth.RoleOwner, Scopes: all}

	for name, p := range map[string]*auth.Principal{"a workspace owner": owner, "the operator's agent": agent} {
		for _, r := range [][2]string{{"GET", "/api/admin/turn-hold"}, {"POST", "/api/admin/turn-hold"}, {"POST", "/api/admin/turn-hold/resume"}} {
			if code := do(p, r[0], r[1], map[string]any{}, nil); code != http.StatusForbidden {
				t.Errorf("%s: %s %s = %d, want 403", name, r[0], r[1], code)
			}
		}
	}
	for _, minutes := range []int{-1, 61, 100000} {
		if code := do(op, "POST", "/api/admin/turn-hold", map[string]any{"minutes": minutes}, nil); code != http.StatusBadRequest {
			t.Errorf("%d minutes = %d, want 400", minutes, code)
		}
	}
	var st protocol.TurnHold
	if code := do(op, "POST", "/api/admin/turn-hold", map[string]any{}, &st); code != http.StatusOK || !st.Active || st.StartedBy != "u-op" {
		t.Fatalf("hold = %d %+v", code, st)
	}
	// Again changes nothing by accident, only on request.
	first := st.HeldUntil
	if code := do(op, "POST", "/api/admin/turn-hold", map[string]any{"minutes": 60}, &st); code != http.StatusOK || st.HeldUntil != first {
		t.Fatalf("second hold = %d %+v, want the end %s", code, st, first)
	}
	if code := do(op, "POST", "/api/admin/turn-hold", map[string]any{"minutes": 60, "changeEnd": true}, &st); code != http.StatusOK || st.HeldUntil <= first {
		t.Fatalf("changed end = %d %+v, want it after %s", code, st, first)
	}
	st.HeldUntil = first
	until, err := time.Parse(time.RFC3339, st.HeldUntil)
	if left := time.Until(until); err != nil || left < 14*time.Minute || left > 15*time.Minute {
		t.Fatalf("held until %q, want 15 minutes by default", st.HeldUntil)
	}

	// A new thread and a message: saved, not an error, and shown in the thread.
	var th protocol.Thread
	if code := do(owner, "POST", "/api/threads", map[string]any{"targetId": db.DefaultLocalTargetID, "cwd": base, "title": "hold", "initialMessage": "first"}, &th); code != http.StatusCreated || th.ID == "" {
		t.Fatalf("create thread = %d", code)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	var sent struct{ Queued *protocol.QueuedMessage }
	if code := do(owner, "POST", "/api/threads/"+th.ID+"/turns", map[string]any{"message": "second"}, &sent); code != http.StatusAccepted || sent.Queued == nil || !sent.Queued.Held {
		t.Fatalf("send = %d %+v", code, sent.Queued)
	}
	var detail protocol.ThreadDetail
	if code := do(owner, "GET", "/api/threads/"+th.ID, nil, &detail); code != http.StatusOK || len(detail.QueuedMessages) != 2 ||
		detail.QueuedMessages[0].Message != "first" || !detail.QueuedMessages[0].Held {
		t.Fatalf("detail = %d %+v", code, detail.QueuedMessages)
	}
	if code := do(op, "GET", "/api/admin/turn-hold", nil, &st); code != http.StatusOK || st.WaitingMessages < 2 || st.WaitingThreads < 1 {
		t.Fatalf("status = %d %+v", code, st)
	}
	// The sender can take one back.
	if code := do(owner, "DELETE", "/api/threads/"+th.ID+"/queue/"+sent.Queued.ID, nil, nil); code != http.StatusNoContent {
		t.Fatalf("withdraw = %d", code)
	}
	if code := do(op, "POST", "/api/admin/turn-hold/resume", map[string]any{}, &st); code != http.StatusOK || st.Active || st.EndedReason != db.TurnHoldResumed {
		t.Fatalf("resume = %d %+v", code, st)
	}
	coord.DrainThreadQueue(ctx, th.ID)
	if turns, err := store.ListTurns(ctx, th.ID); err != nil || len(turns) != 1 || turns[0].UserMessage != "first" {
		t.Fatalf("turns after the hold = %+v, %v", turns, err)
	}
}

// The operator sees a hold that a deploy script set in the database, with who and why, and can end it. The
// audit log names both.
func TestOperatorSeesAScriptsHold(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	end := func() { _, _ = store.EndTurnHold(context.Background(), "test") }
	end()
	t.Cleanup(end)
	if _, err := store.TakeTurnHoldChanges(ctx); err != nil {
		t.Fatal(err)
	}
	coord := turn.NewCoordinator(store, nil, nil, nil, nil)
	cfg := config.Config{AuthMode: "jwt"}
	cfg.OfficialGateway.OwnerUserID = db.DefaultUserID
	sink := &auditSink{}
	router := NewServer(Dependencies{Config: cfg, DB: store, Coordinator: coord, Telemetry: sink}).Router()
	op := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
	call := func(method, path string) (st protocol.TurnHold) {
		t.Helper()
		rec := httptest.NewRecorder()
		withPrincipal(router, op).ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewBufferString("{}")))
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &st) != nil {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
		}
		return st
	}
	if _, err := store.Pool().Exec(ctx, `SELECT turn_hold_start('deploy script', 60, 'install 1.4.2')`); err != nil {
		t.Fatal(err)
	}
	if st := call("GET", "/api/admin/turn-hold"); !st.Active || st.StartedBy != "deploy script" || st.Reason != "install 1.4.2" || st.HeldUntil == "" {
		t.Fatalf("status = %+v", st)
	}
	user, err := store.GetUser(ctx, db.DefaultUserID)
	if err != nil {
		t.Fatal(err)
	}
	if st := call("POST", "/api/admin/turn-hold/resume"); st.Active || st.EndedBy != user.Name {
		t.Fatalf("resume = %+v, want it ended by %s", st, user.Name)
	}
	got := sink.entries()
	if len(got) != 2 || got[0].Action != "turns.hold" || got[0].ActorKind != "script" || got[0].ActorID != "deploy script" || got[0].Detail["reason"] != "install 1.4.2" ||
		got[1].Action != "turns.resume" || got[1].ActorKind != "user" || got[1].ActorID != db.DefaultUserID {
		t.Fatalf("audit = %+v", got)
	}
}

// auditSink keeps audit entries.
type auditSink struct {
	telemetry.Sink
	mu  sync.Mutex
	all []telemetry.AuditEntry
}

func (s *auditSink) Audit(e telemetry.AuditEntry) {
	s.mu.Lock()
	s.all = append(s.all, e)
	s.mu.Unlock()
}

func (s *auditSink) entries() []telemetry.AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.all)
}

// A person who left, or lost write access, while their message waited: it does not run.
func TestQueuedSenderAccessIsRechecked(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	s := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt"}, DB: store})
	th := protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, CreatedByUserID: db.DefaultUserID, Visibility: "private"}
	if err := s.checkQueuedSender(ctx, th, db.DefaultUserID); err != nil {
		t.Fatalf("the thread's owner: %v", err)
	}
	if err := s.checkQueuedSender(ctx, th, "u-gone"); err != turn.ErrSenderLostAccess {
		t.Fatalf("someone who left: %v", err)
	}
}
