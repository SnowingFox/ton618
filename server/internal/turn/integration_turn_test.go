package turn

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// An integration thread runs as its captain: the `ton` CLI sees the captain as its bot.
func TestAgentEnvIntegrationThreadActsAsCaptain(t *testing.T) {
	env := AgentEnv(protocol.Thread{ID: "int-1", TargetID: "t", IntegrationBotID: "cap-1"}, "http://x")
	if env["TON618_BOT_ID"] != "cap-1" || env["TON618_CAPTAIN_ID"] != "cap-1" || env["TON618_THREAD_ID"] != "int-1" {
		t.Fatalf("integration env = %v", env)
	}
}

// Crew started by an integration thread report back to that thread; other crew keep waking the
// captain's main thread.
func TestCrewWakeGoesToOriginIntegrationThread(t *testing.T) {
	ctx := context.Background()
	st := &issueWakeGuardStore{threads: map[string]protocol.Thread{
		"cap-1":   {ID: "cap-1", Title: "Atlas", IsCaptain: true, TargetID: "t-1"},
		"int-1":   {ID: "int-1", Title: "Lark · Ann", IntegrationBotID: "cap-1", TargetID: "t-1"},
		"crew-a":  {ID: "crew-a", Code: "TH-5", Title: "Fix login", CaptainID: "cap-1", OriginThreadID: "int-1"},
		"crew-b":  {ID: "crew-b", Code: "TH-6", Title: "Docs", CaptainID: "cap-1"},
		"other-c": {ID: "other-c", Title: "Lark · Bob", IntegrationBotID: "cap-2"},
		"crew-c":  {ID: "crew-c", Code: "TH-7", Title: "Mismatch", CaptainID: "cap-1", OriginThreadID: "other-c"},
	}}
	coord := NewCoordinator(st, nil, nil, nil, nil)
	defer coord.Shutdown(ctx)

	var mu sync.Mutex
	got := map[string][]string{}
	done := make(chan struct{}, 8)
	coord.crewWaker.Stop()
	coord.crewWaker = newCrewWakeCoalescer(10*time.Millisecond, 10, func(botID, msg string, _ *protocol.MessageSource) bool {
		mu.Lock()
		got[botID] = append(got[botID], msg)
		mu.Unlock()
		done <- struct{}{}
		return true
	})

	for _, id := range []string{"crew-a", "crew-b", "crew-c"} {
		th, _ := st.GetThread(ctx, id)
		coord.maybeNotifyCaptainCrewEvent(ctx, th, "completed", "done")
	}
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for wakes, got %v", got)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got["int-1"]) != 1 || !strings.Contains(got["int-1"][0], "TH-5") || strings.Contains(got["int-1"][0], "TH-6") {
		t.Fatalf("integration thread wake = %v", got["int-1"])
	}
	main := strings.Join(got["cap-1"], "\n")
	if !strings.Contains(main, "TH-6") || !strings.Contains(main, "TH-7") || strings.Contains(main, "TH-5") {
		t.Fatalf("main thread should get only its own crew (and crew whose origin is not its integration thread): %q", main)
	}
}

// A wake delivered to an integration thread starts a turn there while its captain auto-wakes,
// and is skipped when the captain turned auto-wake off.
func TestDeliverCrewWakeToIntegrationThread(t *testing.T) {
	ctx := context.Background()
	off := false
	st := &issueWakeGuardStore{threads: map[string]protocol.Thread{
		"cap-1":   {ID: "cap-1", IsCaptain: true, TargetID: "t-1"},
		"int-1":   {ID: "int-1", IntegrationBotID: "cap-1", TargetID: "t-1"},
		"cap-off": {ID: "cap-off", IsCaptain: true, TargetID: "t-1", BotConfig: &protocol.BotConfig{AutoWakeOnCrewDone: &off}},
		"int-off": {ID: "int-off", IntegrationBotID: "cap-off", TargetID: "t-1"},
	}}
	coord := NewCoordinator(st, nil, nil, nil, nil)
	defer coord.Shutdown(ctx)

	coord.deliverCrewWakeLocal("int-off", "[crew update]", nil)
	if st.getTargetCalled != 0 {
		t.Fatalf("auto-wake off: no delivery expected, got %d", st.getTargetCalled)
	}
	coord.deliverCrewWakeLocal("int-1", "[crew update]", nil)
	if st.getTargetCalled != 1 {
		t.Fatalf("integration thread wake should attempt a turn, got %d", st.getTargetCalled)
	}
}

// The integration rules tell the session it answers one conversation, not the owner's chat.
func TestIntegrationThreadRulesMentionConversation(t *testing.T) {
	joined := strings.Join(IntegrationThreadRules, "\n")
	for _, want := range []string{"ONE external conversation", "ton connectors reply", "report back to this session", "Needs you:"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("rules missing %q", want)
		}
	}
}
