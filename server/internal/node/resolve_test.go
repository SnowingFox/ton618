package node_test

import (
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type stubRuntime struct {
	node.NodeRuntime
	info protocol.NodeInfo
}

func (s stubRuntime) Info() protocol.NodeInfo { return s.info }

type stubLookup struct {
	nodes map[string]node.NodeRuntime
	def   node.NodeRuntime
}

func (l stubLookup) GetNode(id string) (node.NodeRuntime, bool) {
	rt, ok := l.nodes[id]
	return rt, ok
}

func (l stubLookup) DefaultNode() (node.NodeRuntime, bool) { return l.def, l.def != nil }

func TestResolveTargetNodeNeverFallsBackForUnknownNode(t *testing.T) {
	embedded := stubRuntime{info: protocol.NodeInfo{ID: "local-node", Embedded: true}}
	daemon := stubRuntime{info: protocol.NodeInfo{ID: "devbox-1"}}
	withEmbedded := stubLookup{nodes: map[string]node.NodeRuntime{"local-node": embedded, "devbox-1": daemon}, def: embedded}
	daemonOnly := stubLookup{nodes: map[string]node.NodeRuntime{"devbox-1": daemon}, def: daemon}

	cases := []struct {
		name    string
		lookup  node.NodeLookup
		tgt     protocol.ExecutionTarget
		wantID  string
		wantErr bool
	}{
		{"known node", withEmbedded, protocol.ExecutionTarget{NodeID: "devbox-1", Kind: protocol.TargetKindLocal}, "devbox-1", false},
		{"unknown node is unavailable", withEmbedded, protocol.ExecutionTarget{NodeID: "gone", Kind: protocol.TargetKindLocal}, "", true},
		{"unknown node for ssh is unavailable", withEmbedded, protocol.ExecutionTarget{NodeID: "gone", Kind: protocol.TargetKindSSH}, "", true},
		{"empty local -> embedded", withEmbedded, protocol.ExecutionTarget{Kind: protocol.TargetKindLocal}, "local-node", false},
		{"empty local without embedded is unavailable", daemonOnly, protocol.ExecutionTarget{Kind: protocol.TargetKindLocal}, "", true},
		// TON-160: an SSH host runs on its own "ssh-" node; never on whatever node is the default.
		{"empty ssh is unavailable (no default-node fallback)", daemonOnly, protocol.ExecutionTarget{Kind: protocol.TargetKindSSH}, "", true},
		{"empty ssh with embedded is unavailable", withEmbedded, protocol.ExecutionTarget{Kind: protocol.TargetKindSSH}, "", true},
		{"empty docker -> embedded", withEmbedded, protocol.ExecutionTarget{Kind: protocol.TargetKindDocker}, "local-node", false},
		{"no nodes at all", stubLookup{}, protocol.ExecutionTarget{Kind: protocol.TargetKindSSH}, "", true},
		{"nil hub", nil, protocol.ExecutionTarget{Kind: protocol.TargetKindLocal}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt, err := node.ResolveTargetNode(tc.lookup, tc.tgt)
			if tc.wantErr {
				if !errors.Is(err, node.ErrNodeUnavailable) {
					t.Fatalf("want ErrNodeUnavailable, got rt=%v err=%v", rt, err)
				}
				return
			}
			if err != nil || rt.Info().ID != tc.wantID {
				t.Fatalf("want node %q, got rt=%v err=%v", tc.wantID, rt, err)
			}
		})
	}
}

func TestResolveNodeExplicitID(t *testing.T) {
	embedded := stubRuntime{info: protocol.NodeInfo{ID: "local-node", Embedded: true}}
	l := stubLookup{nodes: map[string]node.NodeRuntime{"local-node": embedded}, def: embedded}
	if rt, err := node.ResolveNode(l, ""); err != nil || rt.Info().ID != "local-node" {
		t.Fatalf("empty id should be the default node: %v %v", rt, err)
	}
	if _, err := node.ResolveNode(l, "nope"); !errors.Is(err, node.ErrNodeUnavailable) {
		t.Fatalf("unknown id must not fall back: %v", err)
	}
}

// TestNoDefaultNodeNeverPicksAConnectedDaemon is the TON-114 / TON-119 root: on a jwt server a
// request that names no node must not resolve to "the first connected daemon" (some tenant's
// device) nor to the embedded host; named nodes still resolve.
func TestNoDefaultNodeNeverPicksAConnectedDaemon(t *testing.T) {
	hub := node.NewNodeHub("default", nil)
	daemon := stubRuntime{info: protocol.NodeInfo{ID: "device-victim"}}
	hub.RegisterRuntime(daemon)
	if rt, ok := hub.DefaultNode(); !ok || rt.Info().ID != "device-victim" {
		t.Fatalf("local-mode hub should still default to the only daemon, got %v %v", rt, ok)
	}
	hub.SetNoDefaultNode(true)
	if rt, ok := hub.DefaultNode(); ok {
		t.Fatalf("DefaultNode = %s with SetNoDefaultNode(true), want none", rt.Info().ID)
	}
	if _, err := node.ResolveNode(hub, ""); !errors.Is(err, node.ErrNodeUnavailable) {
		t.Fatalf("ResolveNode(\"\") = %v, want ErrNodeUnavailable", err)
	}
	if _, err := node.ResolveTargetNode(hub, protocol.ExecutionTarget{Kind: protocol.TargetKindSSH}); !errors.Is(err, node.ErrNodeUnavailable) {
		t.Fatalf("an ssh target without node resolved to a daemon: %v", err)
	}
	hub.RegisterEmbedded(stubRuntime{info: protocol.NodeInfo{ID: "local-node", Embedded: true}})
	if _, ok := hub.DefaultNode(); ok {
		t.Fatalf("the embedded host is no default node either in jwt mode")
	}
	if rt, err := node.ResolveNode(hub, "device-victim"); err != nil || rt.Info().ID != "device-victim" {
		t.Fatalf("a named node must still resolve: %v %v", rt, err)
	}
}
