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

func TestDeriveFlowStatuses(t *testing.T) {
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
	docs.Override = protocol.FlowStepBlocked
	land := step("land", "fix", "cookies", "private")
	notes := step("notes", "repro")
	f := protocol.Flow{Steps: []protocol.FlowStep{land, notes, docs, private, cookies, fix, repro}}
	deriveFlowStatuses(&f)

	want := map[string]protocol.FlowStepStatus{
		"repro":   protocol.FlowStepDone,
		"fix":     protocol.FlowStepWorking,
		"cookies": protocol.FlowStepReview,
		"private": protocol.FlowStepNeedsYou,
		"docs":    protocol.FlowStepBlocked,
		"land":    protocol.FlowStepWaiting,
		"notes":   protocol.FlowStepReady,
	}
	for _, st := range f.Steps {
		if st.Status != want[st.Key] {
			t.Errorf("%s: status %q, want %q", st.Key, st.Status, want[st.Key])
		}
	}
	p := f.Progress
	if p.Total != 7 || p.Done != 1 || p.Working != 1 || p.Review != 1 || p.NeedsYou != 1 || p.Blocked != 1 {
		t.Errorf("progress = %+v", p)
	}
	if f.Complete {
		t.Error("flow with open steps reported complete")
	}
}

func TestDeriveStepIssueDoneBeatsStaleOverride(t *testing.T) {
	a := step("a")
	a.Override = protocol.FlowStepBlocked
	a.Issue = &protocol.FlowStepIssueRef{Status: protocol.IssueStatusDone}
	b := step("b", "a")
	b.Override = protocol.FlowStepSkipped
	f := protocol.Flow{Steps: []protocol.FlowStep{a, b}}
	deriveFlowStatuses(&f)
	if f.Steps[0].Status != protocol.FlowStepDone || f.Steps[1].Status != protocol.FlowStepSkipped {
		t.Fatalf("got %q, %q", f.Steps[0].Status, f.Steps[1].Status)
	}
	if !f.Complete {
		t.Error("done + skipped should be complete")
	}
}

func TestDeriveTodoOverrideStillWaitsOnPredecessors(t *testing.T) {
	a := step("a")
	a.Override = protocol.FlowStepWorking
	b := step("b", "a")
	b.Override = protocol.FlowStepTodo
	f := protocol.Flow{Steps: []protocol.FlowStep{a, b}}
	deriveFlowStatuses(&f)
	if f.Steps[1].Status != protocol.FlowStepWaiting {
		t.Fatalf("todo after a working step = %q, want waiting", f.Steps[1].Status)
	}
}

func TestDeriveFailedThreadAndIdleThread(t *testing.T) {
	a := step("a")
	a.Thread = &protocol.FlowStepThreadRef{Status: protocol.ThreadStatusError}
	b := step("b")
	b.Thread = &protocol.FlowStepThreadRef{Status: protocol.ThreadStatusIdle}
	f := protocol.Flow{Steps: []protocol.FlowStep{a, b}}
	deriveFlowStatuses(&f)
	if f.Steps[0].Status != protocol.FlowStepFailed {
		t.Errorf("error thread = %q", f.Steps[0].Status)
	}
	if f.Steps[1].Status != protocol.FlowStepWorking {
		t.Errorf("idle linked thread = %q, want working (started, between turns)", f.Steps[1].Status)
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
	got := keys[0] + keys[1] + keys[2] + keys[3]
	if got != "abcland" {
		t.Fatalf("order = %v", keys)
	}
}
