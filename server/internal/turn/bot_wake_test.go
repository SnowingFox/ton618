package turn

import (
	"context"
	"errors"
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
	w := newCrewWakeCoalescer(25*time.Millisecond, 10, func(botID, msg string, _ *protocol.MessageSource) bool {
		mu.Lock()
		messages = append(messages, botID+"|"+msg)
		mu.Unlock()
		doneCh <- struct{}{}
		return true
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
	w := newCrewWakeCoalescer(5*time.Millisecond, 10, func(botID, msg string, _ *protocol.MessageSource) bool {
		deliveries <- msg
		return true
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
	w := newCrewWakeCoalescer(40*time.Millisecond, 10, func(_, msg string, _ *protocol.MessageSource) bool {
		deliveries <- msg
		return true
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

func TestCrewWakeCoalescerFlushPendingDeliversImmediately(t *testing.T) {
	var delivered []string
	w := newCrewWakeCoalescer(10*time.Second, 5, func(botID, msg string, _ *protocol.MessageSource) bool {
		delivered = append(delivered, botID+":"+msg)
		return true
	})
	defer w.Stop()

	w.Enqueue("bot-1", crewWakeEvent{ThreadID: "crew-76", Code: "TH-76", Status: "completed", Summary: "rendered Grok round"})
	if len(delivered) != 0 {
		t.Fatalf("expected debounced delivery to wait, got %v", delivered)
	}
	// Flushing before the 10s debounce fires delivers synchronously and clears the pending timer.
	w.FlushPending()
	if len(delivered) != 1 || !strings.Contains(delivered[0], "TH-76") {
		t.Fatalf("FlushPending delivered %v, want 1 wake for TH-76", delivered)
	}
	// Second flush is a no-op (no duplicate wake).
	w.FlushPending()
	if len(delivered) != 1 {
		t.Fatalf("expected no duplicate delivery after FlushPending, got %d", len(delivered))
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

func TestFormatIssueCommentWakeMessage(t *testing.T) {
	iss := protocol.Issue{
		ID:     "iss-12",
		Code:   "TON-12",
		Title:  "Fix websocket reconnect",
		Status: protocol.IssueStatusNeedsYou,
	}
	comment := protocol.IssueComment{
		AuthorKind: "user",
		AuthorName: "Alice",
		Body:       "Use exponential backoff.\r\nCap at 30s.",
	}
	got := formatIssueCommentWakeMessage(iss, comment)
	want := "[issue comment] TON-12 \"Fix websocket reconnect\" (status: needs_you) — Alice commented:\n" +
		"Use exponential backoff.\nCap at 30s.\n\n" +
		"Reply directly on the issue with `ton issues comment TON-12 \"...\"` (and update its status if needed)."
	if got != want {
		t.Fatalf("formatIssueCommentWakeMessage:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Empty user authorName falls back to "the owner".
	noName := formatIssueCommentWakeMessage(iss, protocol.IssueComment{AuthorKind: "user", Body: "Ping"})
	if !strings.Contains(noName, "— the owner commented:\nPing") {
		t.Fatalf("expected fallback author name, got:\n%s", noName)
	}

	// Huge comment body (multi-byte UTF-8) is cleanly truncated around 1500 runes.
	huge := strings.Repeat("测", maxIssueCommentBodyRunes+250)
	truncated := formatIssueCommentWakeMessage(iss, protocol.IssueComment{
		AuthorKind: "user",
		AuthorName: "Bob",
		Body:       huge,
	})
	if !strings.Contains(truncated, strings.Repeat("测", maxIssueCommentBodyRunes)+"...") {
		t.Fatalf("expected truncated body ending in ..., got len=%d", len([]rune(truncated)))
	}
	if strings.Contains(truncated, strings.Repeat("测", maxIssueCommentBodyRunes+1)) {
		t.Fatal("body exceeded maxIssueCommentBodyRunes before ellipsis")
	}
	if !strings.Contains(truncated, "`ton issues comment TON-12 \"...\"`") {
		t.Fatalf("truncated message lost reply instruction:\n%s", truncated)
	}
}

func TestResolveIssueCommentWakeTargets(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }
	capOps := protocol.Thread{ID: "cap-ops", Code: "TH-1", Title: "Ops", IsCaptain: true}
	capOpsLead := protocol.Thread{ID: "cap-ops-lead", Code: "TH-2", Title: "Ops Lead", IsCaptain: true}
	capDesign := protocol.Thread{ID: "cap-design", Code: "TH-3", Title: "Design", IsCaptain: true}
	capArchived := protocol.Thread{ID: "cap-arch", Code: "TH-4", Title: "OldBot", IsCaptain: true, Archived: true}
	capDisabled := protocol.Thread{
		ID:        "cap-off",
		Code:      "TH-5",
		Title:     "Quiet",
		IsCaptain: true,
		BotConfig: &protocol.BotConfig{AutoWakeOnCrewDone: boolPtr(false)},
	}
	crewActive := protocol.Thread{ID: "crew-12", Code: "TH-12", Title: "Fix reconnect", CaptainID: capOps.ID}
	crewLinked := protocol.Thread{ID: "crew-13", Code: "TH-13", Title: "Add tests", CaptainID: capOps.ID}
	crewArchived := protocol.Thread{ID: "crew-arch", Code: "TH-14", Title: "Old crew", CaptainID: capOps.ID, Archived: true}
	unrelatedCrew := protocol.Thread{ID: "crew-other", Code: "TH-99", Title: "Other", CaptainID: capDesign.ID}

	allCandidates := []protocol.Thread{
		capOps, capOpsLead, capDesign, capArchived, capDisabled,
		crewActive, crewLinked, crewArchived, unrelatedCrew,
	}

	crewAssignedIssue := protocol.Issue{
		ID:               "iss-1",
		Code:             "TON-1",
		CaptainID:        capOps.ID,
		AssignedThreadID: crewActive.ID,
		Links: []protocol.IssueLink{
			{Kind: protocol.IssueLinkThread, ThreadID: crewActive.ID},
			{Kind: protocol.IssueLinkThread, ThreadID: crewLinked.ID},
		},
	}
	captainOnlyIssue := protocol.Issue{
		ID:        "iss-2",
		Code:      "TON-2",
		CaptainID: capOps.ID,
	}

	cases := []struct {
		name       string
		issue      protocol.Issue
		comment    protocol.IssueComment
		candidates []protocol.Thread
		want       []string
	}{
		{
			name:       "user comment no mention on crew-assigned issue wakes assigned crew only",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "Please add jitter to the backoff"},
			candidates: allCandidates,
			want:       []string{crewActive.ID},
		},
		{
			name:       "user comment no mention on captain-owned unassigned issue wakes captain",
			issue:      captainOnlyIssue,
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "Can we prioritize this for Friday?"},
			candidates: allCandidates,
			want:       []string{capOps.ID},
		},
		{
			name:       "user comment with @CaptainName wakes that captain instead of crew",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "Hey @ops, please split this into two PRs."},
			candidates: allCandidates,
			want:       []string{capOps.ID},
		},
		{
			name:       "multi-word captain title beats shorter prefix",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "@Ops Lead can you take over?"},
			candidates: allCandidates,
			want:       []string{capOpsLead.ID},
		},
		{
			name:       "explicit @Captain and @TH-12 wake both in order, deduped, max 2",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "@Design @TH-12 @Ops and @design again"},
			candidates: allCandidates,
			want:       []string{capDesign.ID, crewActive.ID},
		},
		{
			name:       "duplicate mention of same captain by title and code dedupes to 1",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "@Ops (@TH-1) please check"},
			candidates: allCandidates,
			want:       []string{capOps.ID},
		},
		{
			name:       "linked crew thread code mention wakes linked crew",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "Please rebase @th-13!"},
			candidates: allCandidates,
			want:       []string{crewLinked.ID},
		},
		{
			name:       "email and non-boundary words do not false-match @Ops",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "Contact alice@ops.com or @Ops2 or @Ops-extra and @TH-99"},
			candidates: allCandidates,
			want:       []string{crewActive.ID},
		},
		{
			name:       "bot comment never wakes anyone (no loop)",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "bot", AuthorID: capOps.ID, Body: "@Design @TH-12 done"},
			candidates: allCandidates,
			want:       nil,
		},
		{
			name:       "thread comment never wakes anyone (no loop)",
			issue:      crewAssignedIssue,
			comment:    protocol.IssueComment{AuthorKind: "thread", AuthorID: crewActive.ID, Body: "@Ops blocked on API key"},
			candidates: allCandidates,
			want:       nil,
		},
		{
			name: "archived assigned crew falls back cleanly to active captain",
			issue: protocol.Issue{
				ID:               "iss-3",
				Code:             "TON-3",
				CaptainID:        capOps.ID,
				AssignedThreadID: crewArchived.ID,
			},
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "Any update?"},
			candidates: allCandidates,
			want:       []string{capOps.ID},
		},
		{
			name: "archived captain is skipped and wakes nobody",
			issue: protocol.Issue{
				ID:        "iss-4",
				Code:      "TON-4",
				CaptainID: capArchived.ID,
			},
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "@OldBot ping"},
			candidates: allCandidates,
			want:       nil,
		},
		{
			name: "captain with AutoWakeOnCrewDone=false is respected",
			issue: protocol.Issue{
				ID:        "iss-5",
				Code:      "TON-5",
				CaptainID: capDisabled.ID,
			},
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "@Quiet please check"},
			candidates: allCandidates,
			want:       nil,
		},
		{
			name:       "unowned unassigned issue without mention wakes nobody",
			issue:      protocol.Issue{ID: "iss-6", Code: "TON-6"},
			comment:    protocol.IssueComment{AuthorKind: "user", Body: "Just noting this down"},
			candidates: allCandidates,
			want:       nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveIssueCommentWakeTargets(tc.issue, tc.comment, tc.candidates)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

type issueWakeGuardStore struct {
	Store
	threads         map[string]protocol.Thread
	turns           map[string][]protocol.TurnRecord
	getTargetCalled int
}

func (s *issueWakeGuardStore) ListTurns(_ context.Context, threadID string) ([]protocol.TurnRecord, error) {
	return s.turns[threadID], nil
}

func (s *issueWakeGuardStore) GetThread(_ context.Context, id string) (protocol.Thread, error) {
	th, ok := s.threads[id]
	if !ok {
		return protocol.Thread{}, errors.New("not found")
	}
	return th, nil
}

var errStopBeforeLaunch = errors.New("stop before launch")

func (s *issueWakeGuardStore) GetTarget(_ context.Context, _ string) (protocol.ExecutionTarget, error) {
	s.getTargetCalled++
	return protocol.ExecutionTarget{}, errStopBeforeLaunch
}

func TestNotifyIssueCommentGuardsAndResetsCrewWakeCap(t *testing.T) {
	ctx := context.Background()
	boolPtr := func(v bool) *bool { return &v }
	st := &issueWakeGuardStore{
		threads: map[string]protocol.Thread{
			"bot-active":   {ID: "bot-active", Title: "Ops", IsCaptain: true, TargetID: "t-1"},
			"bot-archived": {ID: "bot-archived", Title: "Old", IsCaptain: true, Archived: true, TargetID: "t-1"},
			"bot-disabled": {ID: "bot-disabled", Title: "Quiet", IsCaptain: true, TargetID: "t-1", BotConfig: &protocol.BotConfig{AutoWakeOnCrewDone: boolPtr(false)}},
		},
	}
	coord := NewCoordinator(st, nil, nil, nil, nil)
	defer coord.Shutdown(ctx)

	iss := protocol.Issue{ID: "iss-1", Code: "TON-1", Title: "Demo", Status: protocol.IssueStatusTodo}
	userComment := protocol.IssueComment{AuthorKind: "user", AuthorID: "u-1", AuthorName: "Alice", Body: "Please check"}

	// Archived and auto-wake-disabled captains are skipped without attempting a turn.
	if err := coord.NotifyIssueComment(ctx, "bot-archived", iss, userComment, "u-1"); err != nil {
		t.Fatalf("archived captain err = %v", err)
	}
	if err := coord.NotifyIssueComment(ctx, "bot-disabled", iss, userComment, "u-1"); err != nil {
		t.Fatalf("disabled captain err = %v", err)
	}
	if st.getTargetCalled != 0 {
		t.Fatalf("expected 0 delivery attempts for ineligible bots, got %d", st.getTargetCalled)
	}
	// TON-125: a person's comment without an authenticated sender wakes nobody, even when the
	// comment names an author: an empty UserID would run the turn as the thread's owner.
	if err := coord.NotifyIssueComment(ctx, "bot-active", iss, userComment, ""); err != nil {
		t.Fatalf("senderless human comment err = %v", err)
	}
	if st.getTargetCalled != 0 {
		t.Fatalf("a human comment without a sender must not wake, got %d delivery attempts", st.getTargetCalled)
	}

	// Simulate hitting the 10-wake consecutive auto-wake cap on bot-active.
	coord.crewWaker.mu.Lock()
	coord.crewWaker.consecutive["bot-active"] = maxConsecutiveAutoWakes
	coord.crewWaker.mu.Unlock()

	// A human user comment resets the cap and proceeds to SendOrSteer (stopping at GetTarget).
	err := coord.NotifyIssueComment(ctx, "bot-active", iss, userComment, "u-1")
	if !errors.Is(err, errStopBeforeLaunch) {
		t.Fatalf("expected errStopBeforeLaunch proving delivery attempted, got %v", err)
	}
	if st.getTargetCalled != 1 {
		t.Fatalf("expected 1 delivery attempt, got %d", st.getTargetCalled)
	}
	if got := coord.crewWaker.ConsecutiveCount("bot-active"); got != 0 {
		t.Fatalf("human issue comment must reset crewWaker consecutive count, got %d", got)
	}

	// After Shutdown/Stop, NotifyIssueComment becomes a no-op.
	coord.crewWaker.Stop()
	if err := coord.NotifyIssueComment(ctx, "bot-active", iss, userComment, "u-1"); err != nil {
		t.Fatalf("stopped coordinator err = %v", err)
	}
	if st.getTargetCalled != 1 {
		t.Fatalf("expected no delivery attempt after Stop, got %d", st.getTargetCalled)
	}
}

func TestCrewWakeMessageCarriesStackSignal(t *testing.T) {
	parent, behind, kids := stackStateFor("feat/api", []protocol.BranchLayer{
		{Branch: "feat/api", Parent: "batch/x", Behind: 1},
		{Branch: "feat/ui", Parent: "feat/api", Behind: 2},
		{Branch: "feat/cli", Parent: "feat/api", Behind: 0},
		{Branch: "feat/old", Parent: "feat/api", Behind: 4, LandedInto: "feat/api"},
	})
	if parent != "batch/x" || behind != 1 || len(kids) != 1 || kids[0] != "feat/ui (2 behind)" {
		t.Fatalf("stackStateFor: %q %d %v", parent, behind, kids)
	}
	got := formatCrewWakeMessage([]crewWakeEvent{{
		ThreadID: "t1", Code: "TH-1", Title: "API", Status: "completed", Branch: "feat/api",
		StackParent: parent, StackBehind: behind, RestackChildren: kids,
	}})
	want := "[crew update]\n- TH-1 \"API\" [completed] (branch: feat/api)\n  [stack] this layer is 1 behind its parent batch/x; stacked on it and now behind: feat/ui (2 behind) (restack: `ton prs restack`)"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if note := crewStackNote(crewWakeEvent{Branch: "solo"}); note != "" {
		t.Fatalf("unstacked crew must add no note, got %q", note)
	}
	src := crewWakeSource([]crewWakeEvent{{ThreadID: "t1", StackParent: "batch/x", StackBehind: 1, RestackChildren: kids}})
	if it := src.Items[0]; it.StackParent != "batch/x" || it.StackBehind != 1 || len(it.RestackChildren) != 1 {
		t.Fatalf("source item: %+v", it)
	}
}
