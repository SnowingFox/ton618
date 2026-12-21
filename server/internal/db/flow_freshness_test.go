package db

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-350: a gate step (nothing linked, no manual status) whose predecessors are all finished
// reads "ready" in an active flow; one still waiting, a linked step, a pinned step, a step with
// no predecessors and a closed flow never do. Ready never changes the status itself.
func TestDeriveFlowStatusesReadyGates(t *testing.T) {
	done := step("build")
	done.Override = protocol.IssueStatusDone
	open := step("fix")
	open.Issue = &protocol.FlowStepIssueRef{ID: "i1", Status: protocol.IssueStatusInReview}
	ship := step("ship", "build")
	waits := step("deploy", "build", "fix")
	linked := step("docs", "build")
	linked.Issue = &protocol.FlowStepIssueRef{ID: "i2", Status: protocol.IssueStatusTodo}
	pinned := step("announce", "build")
	pinned.Override = protocol.IssueStatusTodo
	alone := step("later")
	f := protocol.Flow{State: protocol.FlowStateActive, Steps: []protocol.FlowStep{done, open, ship, waits, linked, pinned, alone}}
	deriveFlowStatuses(&f)
	got := map[string]protocol.FlowStep{}
	for _, s := range f.Steps {
		got[s.Key] = s
	}
	if s := got["ship"]; !s.Ready || s.Waiting || s.Status != protocol.IssueStatusTodo {
		t.Fatalf("ship = %+v, want ready todo", s)
	}
	if s := got["deploy"]; s.Ready || !s.Waiting {
		t.Fatalf("deploy waits on fix: %+v", s)
	}
	for _, k := range []string{"docs", "announce", "later", "build", "fix"} {
		if got[k].Ready {
			t.Errorf("%s should not be ready: %+v", k, got[k])
		}
	}
	closed := protocol.Flow{State: protocol.FlowStateDone, Steps: []protocol.FlowStep{done, step("ship", "build")}}
	deriveFlowStatuses(&closed)
	if closed.Steps[1].Ready {
		t.Fatal("a closed flow has no ready steps")
	}
}

// TON-350: three windows. Work with crew that finished its turn uses the quiet window (2h), work
// whose crew waits on the owner or has no crew keeps the long one (12h), released crew is idle at
// once, and a ready gate step is idle after the ready window (1h).
func TestDeriveStepIdleWindows(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	w := FlowIdleWindows{Idle: 12 * time.Hour, Quiet: 2 * time.Hour, Ready: time.Hour}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	inProgress := protocol.FlowStep{Key: "k", Status: protocol.IssueStatusInProgress}
	needsYou := protocol.FlowStep{Key: "k", Status: protocol.IssueStatusNeedsYou}
	ready := protocol.FlowStep{Key: "k", Status: protocol.IssueStatusTodo, Ready: true}
	cases := []struct {
		name  string
		step  protocol.FlowStep
		act   flowStepActivity
		idle  bool
		quiet bool
	}{
		{"quiet crew 2h", inProgress, flowStepActivity{Last: ago(2 * time.Hour), Quiet: true}, true, true},
		{"quiet crew 1h59m", inProgress, flowStepActivity{Last: ago(2*time.Hour - time.Minute), Quiet: true}, false, false},
		{"no crew 3h keeps 12h", inProgress, flowStepActivity{Last: ago(3 * time.Hour)}, false, false},
		{"no crew 12h", inProgress, flowStepActivity{Last: ago(12 * time.Hour)}, true, false},
		{"needs you with quiet crew keeps 12h", needsYou, flowStepActivity{Last: ago(3 * time.Hour), Quiet: true}, false, false},
		{"released at once", inProgress, flowStepActivity{Last: ago(time.Minute), Released: true}, true, false},
		{"live never", inProgress, flowStepActivity{Last: ago(48 * time.Hour), Live: true, Quiet: true}, false, false},
		{"ready 1h", ready, flowStepActivity{Last: ago(time.Hour)}, true, false},
		{"ready 59m", ready, flowStepActivity{Last: ago(59 * time.Minute)}, false, false},
		{"plain todo never", protocol.FlowStep{Key: "k", Status: protocol.IssueStatusTodo}, flowStepActivity{Last: ago(72 * time.Hour)}, false, false},
	}
	for _, c := range cases {
		got := deriveStepIdle(protocol.FlowStateActive, c.step, c.act, now, w)
		if (got != nil) != c.idle {
			t.Errorf("%s: idle = %v, want %v", c.name, got != nil, c.idle)
			continue
		}
		if got != nil && got.Quiet != c.quiet {
			t.Errorf("%s: quiet = %v, want %v", c.name, got.Quiet, c.quiet)
		}
	}
	// A window turned off falls back: no quiet window means 12h; no ready window means never.
	if got := deriveStepIdle(protocol.FlowStateActive, inProgress, flowStepActivity{Last: ago(3 * time.Hour), Quiet: true}, now, FlowIdleWindows{Idle: 12 * time.Hour}); got != nil {
		t.Fatalf("quiet off: %+v", got)
	}
	if got := deriveStepIdle(protocol.FlowStateActive, ready, flowStepActivity{Last: ago(30 * time.Hour)}, now, FlowIdleWindows{Idle: 12 * time.Hour}); got != nil {
		t.Fatalf("ready off: %+v", got)
	}
}

// Quiet: crew that finished its turn (idle or errored); not crew that runs, waits on the owner or
// was released, and never a step with no crew.
func TestStepActivityQuiet(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	threads := map[string]protocol.FlowStepThreadRef{
		"idle":   {ID: "idle", Status: protocol.ThreadStatusIdle},
		"broken": {ID: "broken", Status: protocol.ThreadStatusError},
		"runs":   {ID: "runs", Status: protocol.ThreadStatusRunning},
		"asks":   {ID: "asks", Status: protocol.ThreadStatusAwaitingApproval},
		"gone":   {ID: "gone", Status: protocol.ThreadStatusIdle, Archived: true},
	}
	act := map[string]time.Time{}
	for k := range threads {
		act[k] = t0
	}
	for tid, want := range map[string]bool{"idle": true, "broken": true, "runs": false, "asks": false, "gone": false, "": false} {
		if got := stepActivityOf(t0, protocol.Issue{}, time.Time{}, tid, "cap", threads, act).Quiet; got != want {
			t.Errorf("crew %q: quiet = %v, want %v", tid, got, want)
		}
	}
}

func TestFlowIdleWindowsFromEnv(t *testing.T) {
	t.Setenv("TON618_FLOW_STALE_AFTER", "")
	t.Setenv("TON618_FLOW_QUIET_AFTER", "")
	t.Setenv("TON618_FLOW_READY_AFTER", "")
	if got := FlowIdleWindowsFromEnv(); got != (FlowIdleWindows{Idle: 12 * time.Hour, Quiet: 2 * time.Hour, Ready: time.Hour}) {
		t.Fatalf("defaults = %+v", got)
	}
	t.Setenv("TON618_FLOW_QUIET_AFTER", "30m")
	t.Setenv("TON618_FLOW_READY_AFTER", "off")
	if got := FlowIdleWindowsFromEnv(); got.Quiet != 30*time.Minute || got.Ready != 0 {
		t.Fatalf("overrides = %+v", got)
	}
	// The shorter windows never exceed the main one; the main one off turns everything off.
	t.Setenv("TON618_FLOW_STALE_AFTER", "1h")
	t.Setenv("TON618_FLOW_QUIET_AFTER", "3h")
	if got := FlowIdleWindowsFromEnv(); got.Quiet != time.Hour {
		t.Fatalf("quiet capped = %+v", got)
	}
	t.Setenv("TON618_FLOW_STALE_AFTER", "off")
	if got := FlowIdleWindowsFromEnv(); got != (FlowIdleWindows{}) {
		t.Fatalf("off = %+v", got)
	}
}
