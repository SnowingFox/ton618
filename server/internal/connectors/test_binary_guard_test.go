package connectors

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Without a stand-in every client of this package refuses in a test, before it connects.
func TestRealServicesAreRefusedInTests(t *testing.T) {
	ctx := context.Background()
	cfg := protocol.LarkConnectorConfig{AppID: "cli_none", AppSecret: "none"}
	m := NewManager(Deps{Store: newMemStore(), Sender: newFakeSender()})
	defer m.Close(ctx)
	api := m.deps.NewLarkAPI(cfg)
	calls := map[string]func() error{
		"stream": func() error { return m.deps.NewLarkStream(cfg, nil, LarkStreamHooks{}).Start(ctx) },
		"bot":    func() error { _, err := api.BotInfo(ctx); return err },
		"reply":  func() error { _, err := api.Reply(ctx, "om_1", "text", "{}", false, ""); return err },
		"send":   func() error { _, err := api.Send(ctx, "chat_id", "oc_1", "text", "{}", ""); return err },
		"setup": func() error {
			_, err := NewLarkRegistrationClient(LarkRegistrationClientConfig{}).cfg.HTTPClient.Get(LarkAccountsFeishu)
			return err
		},
		"sign-in": func() error {
			_, err := NewLarkUserAuthClient(LarkUserAuthConfig{}).cfg.HTTPClient.Get(LarkAccountsLark)
			return err
		},
		"gh": func() error {
			gh := &TargetGH{Resolve: func() (target.ExecutionTarget, error) { return nil, nil }}
			_, err := gh.Run(ctx, []string{"api", "user"}, nil)
			return err
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, errRealServiceInTest) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
