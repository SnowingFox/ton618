package turn_test

import (
	"bytes"
	"context"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-406: an agent program fails with a message that repeats what the person wrote. The log says which turn
// and what kind of failure, not the words. The thread still gets its reason.
func TestFailedTurnLogsNoText(t *testing.T) {
	const words = "We exited 42750 shares in June, my salary is 4200"
	store := newMemStore()
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "x",
		Harness: protocol.HarnessClaudeCode, ModelKey: "official/zai/glm-5.4", RouteID: "official", Status: protocol.ThreadStatusIdle}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
		return &harness.TurnOutcome{ErrorCode: "gateway_auth_error", ErrorMessage: "API Error: 401 invalid or unknown token, prompt was: " + words}, nil
	}})
	resolver := func(context.Context, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official", BaseURL: "http://127.0.0.1:1/gateway/official"}}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
	coord.SetTurnTokenIssuer(&recordingIssuer{})
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: words}); err != nil {
		t.Fatal(err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Contains(got, "salary") || strings.Contains(got, "42750") || !strings.Contains(got, "thread th") || !strings.Contains(got, "bytes of text") {
		t.Errorf("log = %q", got)
	}
	if ev := lastTurnFailedEvent(t, store, "th"); ev.Code == "" || ev.Message == "" {
		t.Errorf("the thread got no reason: %+v", ev)
	}
}
