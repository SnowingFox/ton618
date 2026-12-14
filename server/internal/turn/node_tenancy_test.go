package turn_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// nodeRowStore adds persisted node rows (turn.NodeStore) to memStore.
type nodeRowStore struct {
	*memStore
	nodes map[string]protocol.NodeInfo
}

func (s *nodeRowStore) GetNode(_ context.Context, id string) (protocol.NodeInfo, error) {
	n, ok := s.nodes[id]
	if !ok {
		return protocol.NodeInfo{}, errors.New("node not found")
	}
	return n, nil
}

// idNodes resolves any node id to its own runtime and has no default node.
type idNodes struct{ rt map[string]node.NodeRuntime }

func (r idNodes) GetNode(id string) (node.NodeRuntime, bool) { rt, ok := r.rt[id]; return rt, ok }
func (r idNodes) DefaultNode() (node.NodeRuntime, bool)      { return nil, false }

// TestStartTurnRefusesForeignOrColleagueNodes is the TON-114 defense in depth: whatever target
// row a thread points at, the coordinator never runs it on another workspace's node, nor on a
// personal device whose owner did not create the thread; the owner's own device still runs.
func TestStartTurnRefusesForeignOrColleagueNodes(t *testing.T) {
	mem := newMemStore()
	store := &nodeRowStore{memStore: mem, nodes: map[string]protocol.NodeInfo{
		"node-b":       {ID: "node-b", WorkspaceID: "ws-b", Kind: "daemon", Access: "shared"},
		"device-alice": {ID: "device-alice", WorkspaceID: "ws-a", Kind: "device", OwnerUserID: "alice", Access: "personal"},
		"node-a":       {ID: "node-a", WorkspaceID: "ws-a", Kind: "daemon", Access: "shared"},
	}}
	for _, id := range []string{"node-b", "device-alice", "node-a"} {
		mem.targets["tgt-"+id] = protocol.ExecutionTarget{ID: "tgt-" + id, WorkspaceID: "ws-a", NodeID: id, Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp"}
	}
	var ran atomic.Int32
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
		ran.Add(1)
		return &harness.TurnOutcome{}, nil
	}})
	rts := map[string]node.NodeRuntime{}
	for _, id := range []string{"node-b", "device-alice", "node-a"} {
		rts[id] = &stubNodeRuntime{tgt: &stubTarget{}}
	}
	coord := turn.NewCoordinator(store, idNodes{rt: rts}, reg, nil, nil)
	coord.SetStrictNodeTenancy(true)

	start := func(threadID, targetID, creator string) error {
		mem.threads[threadID] = protocol.Thread{
			ID: threadID, WorkspaceID: "ws-a", TargetID: targetID, CreatedByUserID: creator, Cwd: "/tmp",
			Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle,
		}
		_, err := coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: "run id", UserID: creator})
		return err
	}

	if err := start("th-foreign", "tgt-node-b", "alice"); !errors.Is(err, turn.ErrNodeNotAllowed) || !strings.Contains(err.Error(), "another workspace") {
		t.Fatalf("thread of ws-a on ws-b's node: err=%v, want ErrNodeNotAllowed", err)
	}
	if err := start("th-colleague", "tgt-device-alice", "bob"); !errors.Is(err, turn.ErrNodeNotAllowed) || !strings.Contains(err.Error(), "personal device") {
		t.Fatalf("bob's thread on alice's personal device: err=%v, want ErrNodeNotAllowed", err)
	}
	if err := start("th-unknown-creator", "tgt-device-alice", ""); !errors.Is(err, turn.ErrNodeNotAllowed) {
		t.Fatalf("creatorless thread on a personal device in jwt mode: err=%v, want ErrNodeNotAllowed", err)
	}
	if ran.Load() != 0 {
		t.Fatalf("a refused turn still ran %d times", ran.Load())
	}

	if err := start("th-own-device", "tgt-device-alice", "alice"); err != nil {
		t.Fatalf("alice's thread on her own device: %v", err)
	}
	if err := start("th-shared", "tgt-node-a", "bob"); err != nil {
		t.Fatalf("bob's thread on a shared node of his workspace: %v", err)
	}
}
