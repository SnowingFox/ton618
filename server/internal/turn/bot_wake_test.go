package turn

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestCrewWakeCoalescerBatchesBurstAndDeduplicatesThread(t *testing.T) {
	var (
		mu       sync.Mutex
		messages []string
		doneCh   = make(chan struct{}, 4)
	)
	w := newCrewWakeCoalescer(25*time.Millisecond, 10, func(botID, msg string) {
		mu.Lock()
		messages = append(messages, botID+"|"+msg)
		mu.Unlock()
		doneCh <- struct{}{}
	})
	defer w.Stop()

	w.Enqueue("bot-1", crewWakeEvent{
		ThreadID: "crew-1",
		Code:     "TH-11",
		Title:    "Build API",
		Status:   "plan_proposed",
		Branch:   "feat/api",
		Summary:  "Initial plan",
	})
	// Updated event for crew-1 within the debounce window replaces its previous entry.
	w.Enqueue("bot-1", crewWakeEvent{
		ThreadID: "crew-1",
		Code:     "TH-11",
		Title:    "Build API",
		Status:   "completed",
		Branch:   "feat/api",
		Summary:  "All tests green",
	})
	w.Enqueue("bot-1", crewWakeEvent{
		ThreadID: "crew-2",
		Code:     "TH-12",
		Title:    "Fix UI",
		Status:   "approval_requested",
		Branch:   "feat/ui",
		Summary:  "Approval requested for bash",
	})

	select {
	case <-doneCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for coalesced wake")
	}

	// No second delivery should arrive.
	select {
	case <-doneCh:
		t.Fatal("expected single coalesced wake message")
	case <-time.After(60 * time.Millisecond):
	}

	mu.Lock()
	defer mu.Unlock()
	if len(messages) != 1 {
		t.Fatalf("expected 1 message, got %d: %v", len(messages), messages)
	}
	msg := messages[0]
	for _, want := range []string{
		"bot-1|[crew update]",
		`- TH-11 "Build API" [completed] (branch: feat/api) — All tests green`,
		`- TH-12 "Fix UI" [approval_requested] (branch: feat/ui) — Approval requested for bash`,
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("missing %q in wake message:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "Initial plan") {
		t.Fatalf("stale duplicate event for crew-1 should have been replaced:\n%s", msg)
	}
}

func TestCrewWakeCoalescerAntiLoopCapAndHumanReset(t *testing.T) {
	deliveries := make(chan string, 20)
	w := newCrewWakeCoalescer(5*time.Millisecond, 10, func(botID, msg string) {
		deliveries <- msg
	})
	defer w.Stop()

	for i := 1; i <= 10; i++ {
		w.Enqueue("bot-1", crewWakeEvent{
			ThreadID: fmt.Sprintf("crew-%d", i),
			Code:     fmt.Sprintf("TH-%d", i),
			Status:   "completed",
		})
		select {
		case <-deliveries:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for wake #%d", i)
		}
	}
	if got := w.ConsecutiveCount("bot-1"); got != 10 {
		t.Fatalf("expected consecutive count 10, got %d", got)
	}

	// 11th consecutive auto-wake must be suppressed.
	w.Enqueue("bot-1", crewWakeEvent{ThreadID: "crew-11", Code: "TH-11", Status: "completed"})
	select {
	case msg := <-deliveries:
		t.Fatalf("11th consecutive auto-wake should have been suppressed, got %q", msg)
	case <-time.After(40 * time.Millisecond):
	}

	// Human interaction resets the counter and allows wakes again.
	w.ResetBot("bot-1")
	if got := w.ConsecutiveCount("bot-1"); got != 0 {
		t.Fatalf("expected consecutive count 0 after ResetBot, got %d", got)
	}
	w.Enqueue("bot-1", crewWakeEvent{ThreadID: "crew-12", Code: "TH-12", Status: "completed"})
	select {
	case msg := <-deliveries:
		if !strings.Contains(msg, "TH-12") {
			t.Fatalf("unexpected wake after reset: %q", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("expected wake after ResetBot")
	}
}

func TestCrewWakeCoalescerStopCancelsPending(t *testing.T) {
	deliveries := make(chan string, 2)
	w := newCrewWakeCoalescer(40*time.Millisecond, 10, func(_, msg string) {
		deliveries <- msg
	})

	w.Enqueue("bot-1", crewWakeEvent{ThreadID: "crew-1", Status: "completed"})
	w.Stop()
	// Enqueue after Stop is also ignored.
	w.Enqueue("bot-1", crewWakeEvent{ThreadID: "crew-2", Status: "completed"})

	select {
	case msg := <-deliveries:
		t.Fatalf("no wake should fire after Stop(), got %q", msg)
	case <-time.After(80 * time.Millisecond):
	}
}

func TestShouldAutoWakeBotAndLastLineSummary(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }

	if shouldAutoWakeBot(protocol.Thread{IsCaptain: false}) {
		t.Fatal("non-captain must not auto-wake")
	}
	if shouldAutoWakeBot(protocol.Thread{IsCaptain: true, Archived: true}) {
		t.Fatal("archived captain must not auto-wake")
	}
	if !shouldAutoWakeBot(protocol.Thread{IsCaptain: true}) {
		t.Fatal("captain with nil BotConfig should default to auto-wake enabled")
	}
	if !shouldAutoWakeBot(protocol.Thread{IsCaptain: true, BotConfig: &protocol.BotConfig{}}) {
		t.Fatal("captain with nil AutoWakeOnCrewDone should default to auto-wake enabled")
	}
	if shouldAutoWakeBot(protocol.Thread{IsCaptain: true, BotConfig: &protocol.BotConfig{AutoWakeOnCrewDone: boolPtr(false)}}) {
		t.Fatal("explicit AutoWakeOnCrewDone=false must disable auto-wake")
	}
	if !shouldAutoWakeBot(protocol.Thread{IsCaptain: true, BotConfig: &protocol.BotConfig{AutoWakeOnCrewDone: boolPtr(true)}}) {
		t.Fatal("explicit AutoWakeOnCrewDone=true must enable auto-wake")
	}

	got := lastLineSummary("first line\n\n  second   line  \n\n", 100)
	if got != "second line" {
		t.Fatalf("lastLineSummary = %q, want %q", got, "second line")
	}
	truncated := lastLineSummary("abcdefghij", 5)
	if truncated != "abcde..." {
		t.Fatalf("truncated lastLineSummary = %q, want %q", truncated, "abcde...")
	}
}

func TestFormatCrewWakeMessageIncludesAssignedIssue(t *testing.T) {
	got := formatCrewWakeMessage([]crewWakeEvent{
		{ThreadID: "crew-40", Code: "TH-40", Title: "Fix auth", Status: "idle", IssueCode: "TON-12", IssueStatus: "in_review", Summary: "opened PR https://github.com/acme/app/pull/7"},
		{ThreadID: "crew-41", Code: "TH-41", Title: "Docs", Status: "completed", Branch: "docs/x"},
	})
	for _, want := range []string{
		`- TH-40 "Fix auth" [idle] TON-12 in_review — opened PR https://github.com/acme/app/pull/7`,
		`- TH-41 "Docs" [completed] (branch: docs/x)`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}
