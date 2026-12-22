package turn_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// limitedIssuer notes whether every revocation had a time limit.
type limitedIssuer struct {
	recordingIssuer
	unlimited atomic.Bool
}

func (l *limitedIssuer) RevokeTurnToken(ctx context.Context, tok string) {
	if _, ok := ctx.Deadline(); !ok {
		l.unlimited.Store(true)
	}
	l.recordingIssuer.RevokeTurnToken(ctx, tok)
}

// TON-388: a side question or a summary gets a token of its own, which used to live on for up to
// 15 minutes. It ends with the call, also when the caller's context goes on and the call failed.
func TestSideCallTokensEndWithTheCall(t *testing.T) {
	calls := map[string]func(context.Context, *turn.Coordinator, protocol.Thread) error{
		"side question": func(ctx context.Context, c *turn.Coordinator, th protocol.Thread) error {
			_, err := c.AskBtw(ctx, th.ID, "what is this?", nil)
			return err
		},
		"summary": func(ctx context.Context, c *turn.Coordinator, th protocol.Thread) error {
			_, err := c.CompleteOutOfTurnForTest(ctx, th, "summarize")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			store.targets["tgt"] = protocol.ExecutionTarget{ID: "tgt", NodeID: "local-node", Name: "t", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/w"}
			th := protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "tgt", Cwd: "/w", Title: "x", Harness: protocol.HarnessClaudeCode,
				ModelKey: "official/auto/claude-sonnet-5-5", RouteID: "official", Status: protocol.ThreadStatusIdle}
			store.threads["th"] = th
			resolver := func(context.Context, string, string, string) turn.RouteInfo {
				return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official",
					BaseURL: "http://127.0.0.1:8654/gateway/official", ProviderModelID: "auto/claude-sonnet-5-5"}}
			}
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, harness.NewRegistry(nil), nil, resolver)
			issuer := &limitedIssuer{}
			coord.SetTurnTokenIssuer(issuer)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := call(ctx, coord, th); err == nil {
				t.Fatal("the stub target cannot run anything: want an error")
			}
			counts := func() (int, int) {
				issuer.mu.Lock()
				defer issuer.mu.Unlock()
				return len(issuer.issued), len(issuer.revoked)
			}
			for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				if _, revoked := counts(); revoked == 1 {
					break
				}
			}
			if issued, revoked := counts(); issued != 1 || revoked != 1 {
				t.Fatalf("issued %d, revoked %d, want 1 and 1", issued, revoked)
			}
			if issuer.unlimited.Load() {
				t.Fatal("the revocation has no time limit")
			}
		})
	}
}
