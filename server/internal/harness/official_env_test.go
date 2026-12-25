package harness_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Claude Code asks for Claude models by itself. On Official it gets the thread's model instead; a person's own route keeps them.
func TestClaudeCodeAsksOfficialOnlyForTheThreadsModel(t *testing.T) {
	req := harness.TurnRequest{Model: "official/zai/glm-5.4", RouteKind: protocol.RouteKindOfficial,
		RouteMeta: harness.RouteMeta{RouteID: "official", BaseURL: "http://x/gateway/official", ProviderModelID: "zai/glm-5.4"}}
	names := []string{"ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_FABLE_MODEL", "ANTHROPIC_SMALL_FAST_MODEL"}
	env := harness.BuildRouteEnv(protocol.HarnessClaudeCode, req)
	for _, n := range names {
		if env[n] != "zai/glm-5.4" {
			t.Errorf("%s = %q", n, env[n])
		}
	}
	req.RouteKind = protocol.RouteKindBYOK
	env = harness.BuildRouteEnv(protocol.HarnessClaudeCode, req)
	for _, n := range names {
		if v, ok := env[n]; ok {
			t.Errorf("own key: %s = %q", n, v)
		}
	}
}
