package connectors

import (
	"context"

	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// newLarkEventDispatcher routes subscribed message, reaction, and bot membership events.
func newLarkEventDispatcher(onMessage func(context.Context, *larkim.P2MessageReceiveV1) error, membershipChanged ...func()) *dispatcher.EventDispatcher {
	onMembershipChanged := func() {}
	if len(membershipChanged) > 0 && membershipChanged[0] != nil {
		onMembershipChanged = membershipChanged[0]
	}
	handler := dispatcher.NewEventDispatcher("", "").
		OnP2MessageReceiveV1(onMessage).
		OnP2MessageReactionCreatedV1(func(context.Context, *larkim.P2MessageReactionCreatedV1) error { return nil }).
		OnP2MessageReactionDeletedV1(func(context.Context, *larkim.P2MessageReactionDeletedV1) error { return nil }).
		OnP2ChatMemberBotAddedV1(func(context.Context, *larkim.P2ChatMemberBotAddedV1) error { onMembershipChanged(); return nil }).
		OnP2ChatMemberBotDeletedV1(func(context.Context, *larkim.P2ChatMemberBotDeletedV1) error { onMembershipChanged(); return nil })
	handler.Config.Logger = quietLarkLogger{}
	return handler
}
