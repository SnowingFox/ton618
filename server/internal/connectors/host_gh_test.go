package connectors

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// victimDevice is someone's paired device with a logged-in gh; it counts what runs on it.
type victimDevice struct {
	node.NodeRuntime
	ran atomic.Int32
}

func (v *victimDevice) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "device-victim", Status: protocol.NodeStatusOnline}
}

func (v *victimDevice) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	v.ran.Add(1)
	return nil, errors.New("must not be reached")
}

// TestHostGHIsOffOnMultiTenantServers is the TON-114 / TON-119 regression for GitHub bot
// connectors: on a jwt server `gh` never runs on whatever device is connected (it would poll
// that person's private repositories and post comments as them for another workspace).
func TestHostGHIsOffOnMultiTenantServers(t *testing.T) {
	victim := &victimDevice{}
	hub := node.NewNodeHub("default", nil)
	hub.RegisterRuntime(victim)

	if _, err := HostGH(hub, true).Run(context.Background(), []string{"api", "repos/victim/private/issues"}, nil); !errors.Is(err, ErrNoHostGH) {
		t.Fatalf("jwt HostGH.Run err = %v, want ErrNoHostGH", err)
	}
	hub.SetNoDefaultNode(true)
	if _, err := HostGH(hub, false).Run(context.Background(), []string{"api", "user"}, nil); err == nil {
		t.Fatalf("a hub without default node still ran gh")
	}
	if n := victim.ran.Load(); n != 0 {
		t.Fatalf("gh reached the victim's device %d times", n)
	}
}
