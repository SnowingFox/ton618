package turn

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
)

type sharedSubscriptionStore struct {
	Store
	device protocol.NodeInfo
}

func (s *sharedSubscriptionStore) GetNode(context.Context, string) (protocol.NodeInfo, error) {
	return s.device, nil
}

func TestComputerSharedDeviceSubscriptionNeverFallsBack(t *testing.T) {
	store := &sharedSubscriptionStore{device: protocol.NodeInfo{ID: "mac", Kind: "device", OwnerUserID: "owner", Access: "shared"}}
	c := &Coordinator{store: store}
	for _, route := range []string{"subscription:claude", "subscription:codex", "subscription:opencode", "", protocol.ComputerRoute("grok", "mac")} {
		in := RoutePreflightInput{ActorID: "editor", UserID: "owner", NodeID: "mac", RouteID: route, Route: RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: route}}, TargetIsLocal: true}
		for _, access := range []string{"selected", "shared"} {
			store.device.Access = access
			if _, err := c.modelDeviceAccess(t.Context(), protocol.ExecutionTarget{NodeID: in.NodeID}, in.ActorID, in.UserID, in.Route.RouteKind); err == nil || err.Code != ErrorCodePersonalRouteNotYours {
				t.Fatalf("accepted %s on %s", route, access)
			}
			if err := c.checkAuxSubscription(WithSender(t.Context(), "editor"), protocol.Thread{CreatedByUserID: "owner", RouteID: route}, protocol.ExecutionTarget{NodeID: "mac", Kind: protocol.TargetKindLocal}, &in.Route); err == nil {
				t.Fatal("aux request used device owner's login")
			}
		}
		in.ActorID = "owner"
		if _, err := c.modelDeviceAccess(t.Context(), protocol.ExecutionTarget{NodeID: in.NodeID}, in.ActorID, in.UserID, in.Route.RouteKind); err != nil {
			t.Fatal("owner rejected", err)
		}
	}
	for _, k := range []protocol.ModelRouteKind{protocol.RouteKindMagpie, protocol.RouteKindBYOK, protocol.RouteKindOfficial} {
		if _, err := c.modelDeviceAccess(t.Context(), protocol.ExecutionTarget{NodeID: "mac"}, "editor", "owner", k); err != nil {
			t.Fatal("unrelated route rejected", err)
		}
	}
}
func TestComputerDefaultNodeChecksLoginOwner(t *testing.T) {
	store := &sharedSubscriptionStore{device: protocol.NodeInfo{ID: "dev-node", Kind: "device", OwnerUserID: "owner", Access: "shared"}}
	c := &Coordinator{store: store, nodes: testNodes{rt: testNodeRuntime{}}}
	check := func(actor string) *RouteError {
		_, denied := c.modelDeviceAccess(t.Context(), protocol.ExecutionTarget{Kind: protocol.TargetKindLocal}, actor, "owner", protocol.RouteKindSubscription)
		return denied
	}
	if check("editor") == nil {
		t.Fatal("default device shared its CLI login")
	}
	if err := check("owner"); err != nil {
		t.Fatal("default owner refused", err)
	}
	c.nodes = nil
	if check("owner") == nil {
		t.Fatal("unknown device admitted")
	}
}

func TestComputerPlanWakeAndCrewRequireConsent(t *testing.T) {
	human := StartTurnInput{UserID: "owner"}
	if computerBackground(protocol.Thread{}, human) {
		t.Fatal("interactive turn marked background")
	}
	for _, tgt := range []protocol.Thread{{IsCaptain: true}, {CaptainID: "captain"}, {CrewOfCaptain: true}, {IntegrationBotID: "bot"}} {
		if !computerBackground(tgt, human) {
			t.Fatal("agent launch marked interactive")
		}
	}
	if !computerBackground(protocol.Thread{}, StartTurnInput{AutoWake: true, UserID: "owner"}) || !computerBackground(protocol.Thread{}, StartTurnInput{}) {
		t.Fatal("wake marked interactive")
	}
	for _, kind := range []protocol.MessageSourceKind{protocol.MessageSourceAutomation, protocol.MessageSourceTimer, protocol.MessageSourceCrewUpdate, protocol.MessageSourceThread, protocol.MessageSourceFlow, protocol.MessageSourceRestart} {
		if !computerBackground(protocol.Thread{}, StartTurnInput{UserID: "owner", Source: &protocol.MessageSource{Kind: kind}}) {
			t.Fatalf("%s ignored", kind)
		}
	}
}

func TestComputerChatGPTWakeCannotJoinLiveTurnWithoutConsent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".ton618", "chatgpt")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(`{"Host":"fake-host","Refresh":"fake-refresh"}`), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Coordinator{active: map[string]*managedTurn{"thread": {turnID: "turn", actingUser: "owner", chatGPTPlan: true}}}
	ctx := t.Context()
	source := &protocol.MessageSource{Kind: protocol.MessageSourceTimer}
	if _, accepted, err := c.queueWhilePreparing(ctx, "thread", "owner", "wake", nil, source, "", nil); accepted || err == nil || err.Error() != subscriptions.ErrBackground.Error() {
		t.Fatalf("automated input joined interactive prompt: %v", err)
	}
	if err := c.checkPlanSteer(ctx, "thread", "owner", nil); err != nil {
		t.Fatalf("interactive input rejected: %v", err)
	}
	if err := c.checkPlanSteer(withSteerSender(ctx, StartTurnInput{AutoWake: true}), "thread", "owner", nil); err == nil {
		t.Fatal("wake with an actor bypassed consent")
	}
	p, err := subscriptions.LocalChatGPT()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.AllowBackground(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := c.checkPlanSteer(ctx, "thread", "owner", source); err != nil {
		t.Fatal("consent not applied to live turn", err)
	}
}
