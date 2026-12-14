package turn_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// senderIssuer records who each turn token was minted for.
type senderIssuer struct {
	mu    sync.Mutex
	users []string
}

func (u *senderIssuer) IssueTurnToken(ctx context.Context, ws, th, turnID, routeID, kind string, ttl time.Duration) (string, error) {
	return u.IssueTurnTokenForUser(ctx, ws, "", th, turnID, routeID, kind, ttl)
}

func (u *senderIssuer) IssueTurnTokenForUser(_ context.Context, _, userID, _, turnID, _, _ string, _ time.Duration) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.users = append(u.users, userID)
	return "ton_tt_" + turnID, nil
}

func (u *senderIssuer) RevokeTurnToken(context.Context, string) {}

func (u *senderIssuer) last() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.users) == 0 {
		return ""
	}
	return u.users[len(u.users)-1]
}

// TON-134: a Lark-started turn in an integration thread acts for the linked person who sent the
// message, not the captain's owner. Its turn token, model route, personal MCP servers and the
// fleet snapshot in its prompt are all theirs. A crew update (no sender) keeps acting for the
// last person who wrote; the captain's own turns still act for its owner.
func TestIntegrationTurnActsForTheSender(t *testing.T) {
	store := newMemStore()
	store.threads["cap"] = protocol.Thread{ID: "cap", WorkspaceID: "default", TargetID: "local-target", Title: "Atlas",
		Harness: protocol.HarnessClaudeCode, ModelKey: "m", RouteID: "official", IsCaptain: true, CreatedByUserID: "u-owner",
		Status: protocol.ThreadStatusIdle}
	store.threads["int"] = protocol.Thread{ID: "int", WorkspaceID: "default", TargetID: "local-target", Title: "Lark · Bea",
		Harness: protocol.HarnessClaudeCode, ModelKey: "m", RouteID: "official", IntegrationBotID: "cap", CreatedByUserID: "u-owner",
		Status: protocol.ThreadStatusIdle}

	var mu sync.Mutex
	var captured harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		captured = req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	var routeUsers []string
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetUserRouteResolver(func(_ context.Context, _, userID, _, _ string) turn.RouteInfo {
		mu.Lock()
		routeUsers = append(routeUsers, userID)
		mu.Unlock()
		return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official", BaseURL: "http://127.0.0.1:8654/gateway/official"}}
	})
	var viewers []string
	coord.SetCaptainConfig("http://127.0.0.1:8654", func(_ context.Context, _, viewer string) (*protocol.FleetSummary, error) {
		mu.Lock()
		viewers = append(viewers, viewer)
		mu.Unlock()
		return &protocol.FleetSummary{Threads: []protocol.FleetThreadStatus{{ThreadID: "seen-by-" + viewer, Title: "visible to " + viewer}}}, nil
	})
	issuer := &senderIssuer{}
	coord.SetTurnTokenIssuer(issuer)

	run := func(threadID string, in turn.StartTurnInput) {
		t.Helper()
		if _, err := coord.StartTurn(context.Background(), threadID, in); err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(context.Background(), threadID); err != nil {
			t.Fatal(err)
		}
	}
	lastOf := func(list *[]string) string {
		mu.Lock()
		defer mu.Unlock()
		if len(*list) == 0 {
			return ""
		}
		return (*list)[len(*list)-1]
	}

	// Bea writes in Lark: everything follows Bea.
	run("int", turn.StartTurnInput{Message: "hi", UserID: "u-bea",
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", Author: "Bea"}})
	if got := issuer.last(); got != "u-bea" {
		t.Fatalf("turn token user = %q, want the sender u-bea", got)
	}
	if got := lastOf(&routeUsers); got != "u-bea" {
		t.Fatalf("route resolved for %q, want u-bea", got)
	}
	if got := lastOf(&viewers); got != "u-bea" {
		t.Fatalf("fleet snapshot viewer = %q, want u-bea", got)
	}
	mu.Lock()
	sys := captured.SystemInstructions
	mu.Unlock()
	if !strings.Contains(sys, "seen-by-u-bea") || strings.Contains(sys, "seen-by-u-owner") {
		t.Fatalf("prompt fleet snapshot is not Bea's: %q", sys)
	}
	if !strings.Contains(sys, "runs as the linked person who sent it") {
		t.Fatal("integration rules should say the turn runs as the sender")
	}

	// A crew update (system wake, no sender) continues for Bea, not for the captain's owner,
	// and the turn record says so (the steer guard and the next wake read it).
	run("int", turn.StartTurnInput{Message: "[crew update] done", AutoWake: true})
	if turns, _ := store.ListTurns(context.Background(), "int"); len(turns) != 2 || turns[0].UserID != "u-bea" || turns[1].UserID != "u-bea" {
		t.Fatalf("turn users = %+v", turns)
	}
	if got := issuer.last(); got != "u-bea" {
		t.Fatalf("wake turn token user = %q, want the last sender u-bea", got)
	}
	if got := lastOf(&viewers); got != "u-bea" {
		t.Fatalf("wake fleet viewer = %q, want u-bea", got)
	}

	// The captain's own thread is unchanged: its owner.
	run("cap", turn.StartTurnInput{Message: "status?", UserID: "u-owner"})
	if got := issuer.last(); got != "u-owner" {
		t.Fatalf("captain turn token user = %q, want u-owner", got)
	}
	if got := lastOf(&viewers); got != "u-owner" {
		t.Fatalf("captain fleet viewer = %q, want u-owner", got)
	}
}
