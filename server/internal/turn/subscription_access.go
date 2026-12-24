package turn

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
)

func (c *Coordinator) checkAuxSubscription(ctx context.Context, thread protocol.Thread, tgt protocol.ExecutionTarget, ri *RouteInfo) *RouteError {
	if ri.RouteKind != protocol.RouteKindSubscription && !provider.IsSubscriptionRouteID(thread.RouteID) {
		return nil
	}
	sender := SenderFrom(ctx)
	actor := TurnActingUser(thread, sender)
	in := RoutePreflightInput{
		WorkspaceID: thread.WorkspaceID, UserID: actor, ActorID: actor,
		Harness: thread.Harness, ModelKey: thread.ModelKey, RouteID: thread.RouteID,
		Route: *ri, LaunchMeta: &ri.Meta, NodeID: tgt.NodeID,
		TargetIsLocal: tgt.Kind == protocol.TargetKindLocal && tgt.MachineID == "" && thread.RunOn != "cloud",
		Background:    computerBackground(thread, StartTurnInput{UserID: sender, Source: SteerSourceFrom(ctx)}),
	}
	if _, denied := c.modelDeviceAccess(ctx, tgt, actor, thread.CreatedByUserID, protocol.RouteKindSubscription); denied != nil {
		return denied
	}
	if strings.HasPrefix(ri.Meta.RouteID, protocol.ComputerRoutePrefix) {
		return c.preflightRoute(ctx, in)
	}
	return nil
}

func computerBackground(t protocol.Thread, in StartTurnInput) bool {
	return in.UserID == "" || in.AutoWake || in.Source != nil || t.IsCaptain || t.BotConfig != nil || t.CaptainID != "" || t.CrewOfCaptain || t.IntegrationBotID != ""
}

// A wake can arrive as a steer or be folded into a still-preparing prompt.
// Check the current preference again before accepting either input.
func (c *Coordinator) checkPlanSteer(ctx context.Context, threadID, sender string, source *protocol.MessageSource) error {
	c.mu.RLock()
	active := c.active[threadID]
	plan := active != nil && active.chatGPTPlan
	c.mu.RUnlock()
	if !plan {
		return nil
	}
	p, err := subscriptions.LocalChatGPT()
	if err != nil {
		return err
	}
	s, err := p.Status(ctx)
	if err != nil || !s.Connected {
		return SubscriptionNotConnected("ChatGPT")
	}
	if (sender == "" || !steerFromPerson(ctx, source)) && !s.Background {
		return &RouteError{Code: ErrorCodeSubscriptionNotConnected, Message: subscriptions.ErrBackground.Error()}
	}
	return nil
}

func checkComputerPermit(meta harness.RouteMeta) *RouteError {
	if strings.HasPrefix(meta.RouteID, protocol.ComputerRoutePrefix) && meta.Computer == nil {
		return SubscriptionNotConnected("Computer")
	}
	return nil
}
