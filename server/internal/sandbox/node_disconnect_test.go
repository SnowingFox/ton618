package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// Disconnect satisfies sandbox.Nodes for the existing service_test.go fake without growing
// service_test.go past its grandfathered line budget.
func (n *nodes) Disconnect(id string) {
	n.mu.Lock()
	delete(n.up, id)
	n.mu.Unlock()
}

func (n *nodes) Drop(id, _ string) { n.Disconnect(id) }

type trackingNodes struct {
	mu           sync.Mutex
	up           map[string]bool
	disconnected map[string]int
}

func (n *trackingNodes) Connected(id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.up[id] || n.up["*"]
}

func (n *trackingNodes) Disconnect(id string) {
	n.mu.Lock()
	if n.disconnected == nil {
		n.disconnected = map[string]int{}
	}
	n.disconnected[id]++
	delete(n.up, id)
	n.mu.Unlock()
}

func (n *trackingNodes) Drop(id, _ string) {
	n.mu.Lock()
	delete(n.up, id)
	n.mu.Unlock()
}

func (n *trackingNodes) disconnects(id string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.disconnected[id]
}

type trackingTokens struct {
	mu      sync.Mutex
	revoked map[string]int
}

func (t *trackingTokens) LiveNodeTokens(context.Context, string) (int, error) { return 0, nil }

func (t *trackingTokens) IssueSandboxNodeToken(context.Context, string, string, string, int64, time.Duration) (string, error) {
	return "ton_nt_test", nil
}

func (t *trackingTokens) AcceptSandboxNodeToken(context.Context, string, string, string, int64, time.Duration, string) error {
	return nil
}
func (t *trackingTokens) RevokeNodeTokens(_ context.Context, nodeID string) error {
	t.mu.Lock()
	if t.revoked == nil {
		t.revoked = map[string]int{}
	}
	t.revoked[nodeID]++
	t.mu.Unlock()
	return nil
}

func (t *trackingTokens) revocations(nodeID string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.revoked[nodeID]
}

// TestSandboxNodeDisconnectOnKillMarkKilledAndRetire verifies TON-257: ending a sandbox via
// Kill(), Reconcile/markKilled() (provider-gone), or Ensure/retire() (unusable service) revokes
// node tokens AND disconnects the sandbox's /ws/nodes socket so it cannot keep minting credentials.
func TestSandboxNodeDisconnectOnKillMarkKilledAndRetire(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "disc-" + suffix, Slug: "disc-" + suffix,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID)
	})

	svcA := "svc_discA_" + suffix
	svcB := "svc_discB_" + suffix
	drvA := fake.New(fake.Options{Record: true, TickEvery: 20 * time.Millisecond, MemoryPause: true})
	drvB := fake.New(fake.Options{Record: true, TickEvery: 20 * time.Millisecond, MemoryPause: true})
	t.Cleanup(drvA.Close)
	t.Cleanup(drvB.Close)

	cfgJSON, _ := json.Marshal(map[string]any{})
	for i, id := range []string{svcA, svcB} {
		if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
			ID: id, Name: id, Provider: "fake", Enabled: true, Priority: i, Source: "db", Config: cfgJSON,
		}, false); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM cloud_sandboxes WHERE service_id = ANY($1)`, []string{svcA, svcB})
		_, _ = store.Pool().Exec(c, `DELETE FROM cloud_services WHERE id = ANY($1)`, []string{svcA, svcB})
	})

	cfg, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	cfg.Provider = "e2b"
	cfg.CircuitAfter = 1
	cfg.CircuitOpenFor = time.Minute

	tn := &trackingNodes{up: map[string]bool{"*": true}}
	tt := &trackingTokens{}
	svc := sandbox.New(sandbox.Options{
		Store:  store,
		Config: cfg,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				switch r.ID {
				case svcA:
					return drvA, nil
				case svcB:
					return drvB, nil
				default:
					return nil, errors.New("unrelated service")
				}
			},
		},
		Billing:     &billing{},
		Tokens:      tt,
		Nodes:       tn,
		Scope:       "disc-" + suffix,
		ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	makeThread := func(label string) protocol.Thread {
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: wsRow.ID, Title: label + "-" + suffix, Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}

	// 1. Explicit Kill() must disconnect node and revoke tokens.
	t1 := makeThread("kill")
	st1, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: t1.ID, TurnID: "trn_1"})
	if err != nil {
		t.Fatalf("Ensure 1: %v", err)
	}
	node1 := sandbox.NodeIDFor(st1.Row.ID)
	if _, err := svc.Kill(ctx, st1.Row.ID, seenNow(t, store, st1.Row.ID), sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, protocol.CloudEndRequest); err != nil {
		t.Fatalf("Kill 1: %v", err)
	}
	if tn.disconnects(node1) == 0 || tt.revocations(node1) == 0 {
		t.Fatalf("Kill did not disconnect/revoke %s: disconnects=%d revocations=%d", node1, tn.disconnects(node1), tt.revocations(node1))
	}

	// 2. ProviderGone -> Reconcile -> markKilled() must disconnect node and revoke tokens.
	t2 := makeThread("reconcile-gone")
	st2, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: t2.ID, TurnID: "trn_2"})
	if err != nil {
		t.Fatalf("Ensure 2: %v", err)
	}
	node2 := sandbox.NodeIDFor(st2.Row.ID)
	drvA.Forget(st2.Row.ProviderRef)
	svc.Reconcile(ctx)
	if tn.disconnects(node2) == 0 || tt.revocations(node2) == 0 {
		t.Fatalf("markKilled via Reconcile did not disconnect/revoke %s: disconnects=%d revocations=%d", node2, tn.disconnects(node2), tt.revocations(node2))
	}

	// 3. Unusable sandbox -> Ensure -> retire() must disconnect old node and revoke its tokens.
	t3 := makeThread("retire")
	st3, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: t3.ID, TurnID: "trn_3"})
	if err != nil {
		t.Fatalf("Ensure 3: %v", err)
	}
	node3 := sandbox.NodeIDFor(st3.Row.ID)
	// Mark svcA unhealthy so Ensure retires st3 and fails over to svcB.
	drvA.FailNext("check", sandbox.ErrRetryable)
	svc.HealthCheckAll(ctx)
	st3New, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: t3.ID, TurnID: "trn_3b"})
	if err != nil {
		t.Fatalf("Ensure 3 failover: %v", err)
	}
	if st3New.Row.ID == st3.Row.ID {
		t.Fatalf("expected failover to a fresh sandbox, got same %s", st3.Row.ID)
	}
	if tn.disconnects(node3) == 0 || tt.revocations(node3) == 0 {
		t.Fatalf("retire did not disconnect/revoke %s: disconnects=%d revocations=%d", node3, tn.disconnects(node3), tt.revocations(node3))
	}
}

// TestSandboxSideThreadLeaseTracking verifies refcounted side-thread holder tracking across
// standalone side turns, concurrent main + side turns, multiple concurrent side turns, and Kill().
func TestSandboxSideThreadLeaseTracking(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()

	st, err := e.ensure()
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	sbID := st.Row.ID
	if e.svc.HasSideThreadHolder(sbID) {
		t.Fatal("fresh sandbox must not report an active side-thread holder")
	}

	// Main turn alone does not mark side-thread holder.
	relMain, err := e.svc.HoldChecked(ctx, st, "trn_main", "trn_main")
	if err != nil {
		t.Fatalf("HoldChecked main: %v", err)
	}
	if e.svc.HasSideThreadHolder(sbID) {
		t.Fatal("main-only lease must not report HasSideThreadHolder=true")
	}

	// Concurrent side turn joins -> HasSideThreadHolder becomes true.
	relSide1, err := e.svc.HoldSideChecked(ctx, st, "trn_side1", "trn_side1")
	if err != nil {
		t.Fatalf("HoldSideChecked 1: %v", err)
	}
	if !e.svc.HasSideThreadHolder(sbID) || e.svc.ActiveHolders(sbID) != 2 {
		t.Fatalf("expected HasSideThreadHolder=true and 2 holders, got side=%v holders=%d", e.svc.HasSideThreadHolder(sbID), e.svc.ActiveHolders(sbID))
	}

	// Second concurrent side turn joins -> stays true until BOTH side turns release.
	relSide2, err := e.svc.HoldSideChecked(ctx, st, "trn_side2", "trn_side2")
	if err != nil {
		t.Fatalf("HoldSideChecked 2: %v", err)
	}
	relSide1(ctx)
	if !e.svc.HasSideThreadHolder(sbID) {
		t.Fatal("second side turn still active; HasSideThreadHolder must remain true")
	}
	relSide2(ctx)
	if e.svc.HasSideThreadHolder(sbID) {
		t.Fatal("all side turns released; HasSideThreadHolder must return to false while main continues")
	}
	if !e.svc.Busy(sbID) || e.svc.ActiveHolders(sbID) != 1 {
		t.Fatalf("main turn still active; want Busy=true holders=1, got busy=%v holders=%d", e.svc.Busy(sbID), e.svc.ActiveHolders(sbID))
	}

	// Killing while a side turn holds a lease clears side-thread tracking cleanly.
	relSide3 := e.svc.HoldSide(ctx, st, "trn_side3", "trn_side3")
	if !e.svc.HasSideThreadHolder(sbID) {
		t.Fatal("expected HasSideThreadHolder=true after HoldSide")
	}
	if _, err := e.svc.Kill(ctx, sbID, seenNow(t, e.store, sbID), sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, protocol.CloudEndRequest); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if e.svc.HasSideThreadHolder(sbID) {
		t.Fatal("Kill must clear HasSideThreadHolder")
	}
	relSide3(ctx)
	relMain(ctx)
}
