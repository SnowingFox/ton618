package db

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func step(key string, after ...string) protocol.FlowStep {
	if after == nil {
		after = []string{}
	}
	return protocol.FlowStep{Key: key, Title: key, After: after}
}

func TestDeriveFlowStatusesUseIssueStatuses(t *testing.T) {
	repro := step("repro")
	repro.Thread = &protocol.FlowStepThreadRef{ID: "t1", Status: protocol.ThreadStatusIdle, Archived: true}
	fix := step("fix", "repro")
	fix.Issue = &protocol.FlowStepIssueRef{ID: "i1", Status: protocol.IssueStatusInProgress}
	fix.Thread = &protocol.FlowStepThreadRef{ID: "t2", Status: protocol.ThreadStatusRunning}
	cookies := step("cookies", "repro")
	cookies.Issue = &protocol.FlowStepIssueRef{ID: "i2", Status: protocol.IssueStatusInReview}
	private := step("private", "repro")
	private.Thread = &protocol.FlowStepThreadRef{ID: "t3", Status: protocol.ThreadStatusAwaitingQuestion}
	docs := step("docs", "repro")
	docs.Override = protocol.IssueStatusNeedsYou
	land := step("land", "fix", "cookies", "private")
	notes := step("notes", "repro")
	f := protocol.Flow{Steps: []protocol.FlowStep{land, notes, docs, private, cookies, fix, repro}}
	deriveFlowStatuses(&f)

	want := map[string]protocol.IssueStatus{
		"repro":   protocol.IssueStatusDone,
		"fix":     protocol.IssueStatusInProgress,
		"cookies": protocol.IssueStatusInReview,
		"private": protocol.IssueStatusNeedsYou,
		"docs":    protocol.IssueStatusNeedsYou,
		"land":    protocol.IssueStatusTodo,
		"notes":   protocol.IssueStatusTodo,
	}
	for _, st := range f.Steps {
		if st.Status != want[st.Key] {
			t.Errorf("%s: status %q, want %q", st.Key, st.Status, want[st.Key])
		}
		if st.Key == "land" && !st.Waiting {
			t.Error("land waits on unfinished steps")
		}
		if st.Key == "notes" && st.Waiting {
			t.Error("notes' only predecessor is done: not waiting")
		}
	}
	p := f.Progress
	if p.Total != 7 || p.Done != 1 || p.InProgress != 1 || p.InReview != 1 || p.NeedsYou != 2 || p.Todo != 2 {
		t.Errorf("progress = %+v", p)
	}
	if f.Complete {
		t.Error("flow with open steps reported complete")
	}
}

// TON-350 review: a closed issue beats only a stale pin (the captain's or crew's, set before the
// close); a fresh pin, or a person's, stands; live or waiting crew keeps a closed issue's step open.
func TestDeriveIssueDoneBeatsOnlyStaleOverride(t *testing.T) {
	stale := step("stale")
	stale.ID = "stale"
	stale.Override = protocol.IssueStatusNeedsYou
	stale.Issue = &protocol.FlowStepIssueRef{Status: protocol.IssueStatusDone}
	fresh := step("fresh")
	fresh.ID = "fresh"
	fresh.Override = protocol.IssueStatusNeedsYou
	fresh.Issue = &protocol.FlowStepIssueRef{Status: protocol.IssueStatusDone}
	live := step("live")
	live.ID = "live"
	live.Issue = &protocol.FlowStepIssueRef{Status: protocol.IssueStatusDone}
	asking := step("asking")
	asking.ID = "asking"
	asking.Issue = &protocol.FlowStepIssueRef{Status: protocol.IssueStatusCancelled}
	b := step("b", "stale")
	b.Override = protocol.IssueStatusCancelled
	f := protocol.Flow{Steps: []protocol.FlowStep{stale, fresh, live, asking, b}}
	deriveFlowStatusesWith(&f, map[string]stepFacts{"stale": {pinStale: true}, "live": {live: true}, "asking": {waiting: true}})
	got := map[string]protocol.IssueStatus{}
	for _, s := range f.Steps {
		got[s.Key] = s.Status
	}
	want := map[string]protocol.IssueStatus{
		"stale": protocol.IssueStatusDone, "fresh": protocol.IssueStatusNeedsYou, "live": protocol.IssueStatusInProgress,
		"asking": protocol.IssueStatusNeedsYou, "b": protocol.IssueStatusCancelled,
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %q, want %q", k, got[k], w)
		}
	}
	if f.Complete {
		t.Error("a fresh pin and live crew keep the flow incomplete")
	}
}

func TestDeriveIssueNeedsYouAndThreads(t *testing.T) {
	a := step("a")
	a.Issue = &protocol.FlowStepIssueRef{Status: protocol.IssueStatusInProgress, NeedsYou: true}
	b := step("b")
	b.Issue = &protocol.FlowStepIssueRef{Status: protocol.IssueStatusInProgress}
	b.Thread = &protocol.FlowStepThreadRef{Status: protocol.ThreadStatusError}
	c := step("c")
	c.Thread = &protocol.FlowStepThreadRef{Status: protocol.ThreadStatusIdle}
	d := step("d")
	d.Issue = &protocol.FlowStepIssueRef{Status: protocol.IssueStatusTodo}
	d.Thread = &protocol.FlowStepThreadRef{Status: protocol.ThreadStatusRunning}
	f := protocol.Flow{Steps: []protocol.FlowStep{a, b, c, d}}
	deriveFlowStatuses(&f)
	got := []protocol.IssueStatus{f.Steps[0].Status, f.Steps[1].Status, f.Steps[2].Status, f.Steps[3].Status}
	want := []protocol.IssueStatus{protocol.IssueStatusNeedsYou, protocol.IssueStatusNeedsYou, protocol.IssueStatusInProgress, protocol.IssueStatusInProgress}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("step %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestNormalizeFlowStepStatusFoldsToIssueStatuses(t *testing.T) {
	cases := map[string]protocol.IssueStatus{
		"":            "",
		"auto":        "",
		"working":     protocol.IssueStatusInProgress,
		"in-progress": protocol.IssueStatusInProgress,
		"review":      protocol.IssueStatusInReview,
		"blocked":     protocol.IssueStatusNeedsYou,
		"failed":      protocol.IssueStatusNeedsYou,
		"skipped":     protocol.IssueStatusCancelled,
		"done":        protocol.IssueStatusDone,
		"todo":        protocol.IssueStatusTodo,
	}
	for in, want := range cases {
		if got := protocol.NormalizeFlowStepStatus(in); got != want {
			t.Errorf("NormalizeFlowStepStatus(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFlowHasCycle(t *testing.T) {
	if _, cyc := flowHasCycle(map[string][]string{"a": nil, "b": {"a"}, "c": {"a", "b"}}); cyc {
		t.Fatal("DAG reported as cycle")
	}
	if _, cyc := flowHasCycle(map[string][]string{"a": {"c"}, "b": {"a"}, "c": {"b"}}); !cyc {
		t.Fatal("cycle not detected")
	}
}

func TestNormalizeFlowStepKey(t *testing.T) {
	cases := map[string]string{
		"Repro":              "repro",
		"Restore return URL": "restore-return-url",
		"  --fix--  ":        "fix",
		"a/b.c:d":            "a-b-c-d",
		"修复":                 "",
		"this-is-a-very-long-step-key-that-goes-on": "this-is-a-very-long-step-key-tha",
	}
	for in, want := range cases {
		if got := NormalizeFlowStepKey(in); got != want {
			t.Errorf("NormalizeFlowStepKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTopoOrderKeepsPositionForTies(t *testing.T) {
	steps := []protocol.FlowStep{
		{Key: "land", Position: 4, After: []string{"b", "c"}},
		{Key: "c", Position: 3, After: []string{"a"}},
		{Key: "b", Position: 2, After: []string{"a"}},
		{Key: "a", Position: 1, After: []string{}},
	}
	order := topoOrder(steps)
	var keys []string
	for _, i := range order {
		keys = append(keys, steps[i].Key)
	}
	if got := keys[0] + keys[1] + keys[2] + keys[3]; got != "abcland" {
		t.Fatalf("order = %v", keys)
	}
}

// TON-205: a released (archived) crew thread on a step whose issue is still open keeps deriving
// from the issue; the step only counts as idle at once (see TestStepActivityOf).
func TestDeriveReleasedCrewWithOpenIssueFollowsIssue(t *testing.T) {
	s := step("fix")
	s.Issue = &protocol.FlowStepIssueRef{ID: "i1", Status: protocol.IssueStatusInProgress}
	s.Thread = &protocol.FlowStepThreadRef{ID: "t1", Status: protocol.ThreadStatusIdle, Archived: true}
	f := protocol.Flow{Steps: []protocol.FlowStep{s}}
	deriveFlowStatuses(&f)
	if got := f.Steps[0].Status; got != protocol.IssueStatusInProgress {
		t.Fatalf("released crew + open issue = %s, want in_progress (from the issue)", got)
	}
}
