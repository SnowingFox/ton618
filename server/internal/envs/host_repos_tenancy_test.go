package envs_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type countingDevice struct {
	node.NodeRuntime
	ran atomic.Int32
}

func (d *countingDevice) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "device-victim", Status: protocol.NodeStatusOnline}
}

func (d *countingDevice) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	d.ran.Add(1)
	return nil, errors.New("must not be reached")
}

// TestHostReposNeverUsesATenantDevice is the TON-114 / TON-119 regression for environment repo
// inspection: with the jwt hub (no default node) `git ls-remote` / `gh api` never run on a
// connected tenant device (its credentials would read another workspace's private repos).
func TestHostReposNeverUsesATenantDevice(t *testing.T) {
	dev := &countingDevice{}
	hub := node.NewNodeHub("default", nil)
	hub.RegisterRuntime(dev)
	hub.SetNoDefaultNode(true)

	repos := &envs.HostRepos{Nodes: hub}
	if _, _, err := repos.ResolveBranch(context.Background(), "https://github.com/victim/private", "main"); err == nil {
		t.Fatalf("ResolveBranch ran on a tenant device")
	}
	if dev.ran.Load() != 0 {
		t.Fatalf("the tenant device was used %d times", dev.ran.Load())
	}
}
