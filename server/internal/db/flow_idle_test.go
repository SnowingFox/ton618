package db

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-205: a step that says work is going on but sat still for the idle window is idle; the
// derivation itself never changes a status.
func TestDeriveStepIdle(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	after := 12 * time.Hour
	at := func(ago time.Duration) flowStepActivity { return flowStepActivity{Last: now.Add(-ago)} }
	st := func(s protocol.IssueStatus) protocol.FlowStep { return protocol.FlowStep{Key: "k", Status: s} }

	cases := []struct {
		name  string
		state protocol.FlowState
		step  protocol.FlowStep
		act   flowStepActivity
		after time.Duration
		idle  bool
	}{
		{"needs_you 14h quiet", protocol.FlowStateActive, st(protocol.IssueStatusNeedsYou), at(14 * time.Hour), after, true},
		{"in_progress 12h quiet (boundary)", protocol.FlowStateActive, st(protocol.IssueStatusInProgress), at(12 * time.Hour), after, true},
		{"in_progress 11h59m quiet", protocol.FlowStateActive, st(protocol.IssueStatusInProgress), at(12*time.Hour - time.Minute), after, false},
		{"todo never idle", protocol.FlowStateActive, st(protocol.IssueStatusTodo), at(72 * time.Hour), after, false},
		{"in_review never idle", protocol.FlowStateActive, st(protocol.IssueStatusInReview), at(72 * time.Hour), after, false},
		{"done never idle", protocol.FlowStateActive, st(protocol.IssueStatusDone), at(72 * time.Hour), after, false},
		{"closed flow never idle", protocol.FlowStateDone, st(protocol.IssueStatusNeedsYou), at(72 * time.Hour), after, false},
		{"running crew never idle", protocol.FlowStateActive, st(protocol.IssueStatusInProgress), flowStepActivity{Last: now.Add(-72 * time.Hour), Live: true}, after, false},
		{"released crew idle at once", protocol.FlowStateActive, st(protocol.IssueStatusInProgress), flowStepActivity{Last: now.Add(-time.Minute), Released: true}, after, true},
		{"off", protocol.FlowStateActive, st(protocol.IssueStatusNeedsYou), at(72 * time.Hour), 0, false},
		{"shorter window", protocol.FlowStateActive, st(protocol.IssueStatusNeedsYou), at(2 * time.Hour), time.Hour, true},
	}
	for _, c := range cases {
		got := deriveStepIdle(c.state, c.step, c.act, now, FlowIdleWindows{Idle: c.after})
		if (got != nil) != c.idle {
			t.Errorf("%s: idle = %v, want %v", c.name, got != nil, c.idle)
			continue
		}
		if got != nil {
			if got.Since != formatTS(c.act.Last) || got.Released != c.act.Released {
				t.Errorf("%s: idle = %+v", c.name, got)
			}
		}
	}
}

// Activity: the step, its issue (fields and events) and its crew threads count; the captain
// never does; only a running crew thread keeps a step from going idle; a step whose every crew
// thread was released counts as released.
func TestStepActivityOf(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	h := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }
	threads := map[string]protocol.FlowStepThreadRef{
		"crew":     {ID: "crew", Status: protocol.ThreadStatusIdle},
		"runner":   {ID: "runner", Status: protocol.ThreadStatusRunning},
		"asking":   {ID: "asking", Status: protocol.ThreadStatusAwaitingQuestion},
		"gone":     {ID: "gone", Status: protocol.ThreadStatusIdle, Archived: true},
		"captain":  {ID: "captain", Status: protocol.ThreadStatusRunning},
		"assignee": {ID: "assignee", Status: protocol.ThreadStatusIdle},
	}
	activity := map[string]time.Time{"crew": h(5), "runner": h(1), "asking": h(1), "gone": h(2), "captain": h(20), "assignee": h(7)}
	iss := protocol.Issue{ID: "i", UpdatedAt: formatTS(h(3))}

	if a := stepActivityOf(h(1), protocol.Issue{}, time.Time{}, "", "captain", threads, activity); !a.Last.Equal(h(1)) || a.Live || a.Released {
		t.Fatalf("bare step = %+v", a)
	}
	if a := stepActivityOf(h(1), iss, h(4), "", "captain", threads, activity); !a.Last.Equal(h(4)) {
		t.Fatalf("issue event should count: %+v", a)
	}
	if a := stepActivityOf(h(1), iss, time.Time{}, "crew", "captain", threads, activity); !a.Last.Equal(h(5)) || a.Live {
		t.Fatalf("crew activity should count: %+v", a)
	}
	if a := stepActivityOf(h(1), iss, time.Time{}, "captain", "captain", threads, activity); !a.Last.Equal(h(3)) || a.Live {
		t.Fatalf("the captain is never a step's crew: %+v", a)
	}
	if a := stepActivityOf(h(1), iss, time.Time{}, "runner", "captain", threads, activity); !a.Live {
		t.Fatalf("a running crew thread is live: %+v", a)
	}
	if a := stepActivityOf(h(1), iss, time.Time{}, "asking", "captain", threads, activity); a.Live {
		t.Fatalf("a crew thread waiting on the owner is not live: %+v", a)
	}
	if a := stepActivityOf(h(1), iss, time.Time{}, "gone", "captain", threads, activity); !a.Released || !a.Last.Equal(h(3)) {
		t.Fatalf("released crew: %+v", a)
	}
	withAssignee := iss
	withAssignee.AssignedThreadID = "assignee"
	if a := stepActivityOf(h(1), withAssignee, time.Time{}, "gone", "captain", threads, activity); a.Released || !a.Last.Equal(h(7)) {
		t.Fatalf("the issue's live assignee still owns the work: %+v", a)
	}
	if a := stepActivityOf(h(1), withAssignee, time.Time{}, "", "captain", threads, activity); !a.Last.Equal(h(7)) || a.Released {
		t.Fatalf("assignee as crew: %+v", a)
	}
}

func TestParseFlowIdleAfter(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"":      DefaultFlowIdleAfter,
		"6h":    6 * time.Hour,
		"90m":   90 * time.Minute,
		"off":   0,
		"0":     0,
		"10s":   DefaultFlowIdleAfter, // under a minute: ignored
		"bogus": DefaultFlowIdleAfter,
	} {
		if got := ParseFlowIdleAfter(raw); got != want {
			t.Errorf("ParseFlowIdleAfter(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestFlowIdleNudgeDue(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	after := 12 * time.Hour
	nudged := now.Add(-20 * time.Hour)
	if !FlowIdleNudgeDue(nil, time.Time{}, now, after) {
		t.Fatal("never nudged in this window: due")
	}
	if !FlowIdleNudgeDue(nil, now.Add(-time.Minute), now, after) {
		t.Fatal("a recent human turn never blocks the first nudge")
	}
	if FlowIdleNudgeDue(&nudged, time.Time{}, now, after) {
		t.Fatal("already nudged, nobody talked since: not due")
	}
	if FlowIdleNudgeDue(&nudged, now.Add(-time.Hour), now, after) {
		t.Fatal("a human turn 1h ago re-arms, but only after another idle window")
	}
	if !FlowIdleNudgeDue(&nudged, now.Add(-13*time.Hour), now, after) {
		t.Fatal("a human turn 13h ago, step still idle: due again")
	}
}
