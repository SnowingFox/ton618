package db

import (
	"sort"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// deriveFlowStatuses fills each step's effective Status, Live flag and the flow's Progress and
// Complete fields from the stored overrides, the linked issues and threads, and the edges.
// Steps must already carry their Override, Issue, Thread and After fields.
//
// Rules, first match wins:
//  1. a terminal override (done, skipped, failed) stands;
//  2. a linked issue that is done or cancelled finishes the step (done / skipped), so a stale
//     "blocked" override never outlives the work;
//  3. any other override stands (todo is re-derived as ready/waiting from the predecessors);
//  4. the linked issue: needs you → needs_you, in_review → review, in_progress → working;
//  5. the linked thread: running → working, waiting on the owner → needs_you, error → failed,
//     archived (released crew) → done, idle → working (started, not live);
//  6. otherwise ready when every predecessor is done or skipped, else waiting.
func deriveFlowStatuses(f *protocol.Flow) {
	byKey := make(map[string]*protocol.FlowStep, len(f.Steps))
	for i := range f.Steps {
		byKey[f.Steps[i].Key] = &f.Steps[i]
	}
	// Resolve in topological order so "ready" sees its predecessors' final status.
	order := topoOrder(f.Steps)
	for _, idx := range order {
		st := &f.Steps[idx]
		st.Status = deriveOneStep(st, byKey)
	}
	var p protocol.FlowProgress
	for _, st := range f.Steps {
		p.Total++
		switch st.Status {
		case protocol.FlowStepDone:
			p.Done++
		case protocol.FlowStepSkipped:
			p.Skipped++
		case protocol.FlowStepWorking:
			p.Working++
		case protocol.FlowStepReview:
			p.Review++
		case protocol.FlowStepNeedsYou:
			p.NeedsYou++
		case protocol.FlowStepBlocked:
			p.Blocked++
		case protocol.FlowStepFailed:
			p.Failed++
		}
	}
	f.Progress = p
	f.Complete = p.Total > 0 && p.Done+p.Skipped == p.Total
}

func deriveOneStep(st *protocol.FlowStep, byKey map[string]*protocol.FlowStep) protocol.FlowStepStatus {
	ov := st.Override
	switch ov {
	case protocol.FlowStepDone, protocol.FlowStepSkipped, protocol.FlowStepFailed:
		return ov
	}
	if st.Issue != nil {
		switch st.Issue.Status {
		case protocol.IssueStatusDone:
			return protocol.FlowStepDone
		case protocol.IssueStatusCancelled:
			return protocol.FlowStepSkipped
		}
	}
	if ov != "" && ov != protocol.FlowStepTodo {
		return ov
	}
	if ov == "" {
		if st.Issue != nil {
			switch {
			case st.Issue.Status == protocol.IssueStatusNeedsYou || st.Issue.NeedsYou:
				return protocol.FlowStepNeedsYou
			case st.Issue.Status == protocol.IssueStatusInReview:
				return protocol.FlowStepReview
			case st.Issue.Status == protocol.IssueStatusInProgress:
				if st.Thread != nil && st.Thread.Status == protocol.ThreadStatusError {
					return protocol.FlowStepFailed
				}
				return protocol.FlowStepWorking
			}
		}
		if st.Thread != nil {
			switch {
			case st.Thread.Archived:
				return protocol.FlowStepDone
			case st.Thread.Status == protocol.ThreadStatusRunning:
				return protocol.FlowStepWorking
			case isAwaitingOwnerThreadStatus(string(st.Thread.Status)):
				return protocol.FlowStepNeedsYou
			case st.Thread.Status == protocol.ThreadStatusError:
				return protocol.FlowStepFailed
			default:
				return protocol.FlowStepWorking
			}
		}
	}
	for _, k := range st.After {
		pred, ok := byKey[k]
		if !ok {
			continue
		}
		if pred.Status != protocol.FlowStepDone && pred.Status != protocol.FlowStepSkipped {
			return protocol.FlowStepWaiting
		}
	}
	return protocol.FlowStepReady
}

// topoOrder returns step indexes so every step comes after its predecessors; ties (and any
// steps caught in a cycle, which writes reject) keep position order.
func topoOrder(steps []protocol.FlowStep) []int {
	idx := make(map[string]int, len(steps))
	for i, st := range steps {
		idx[st.Key] = i
	}
	indeg := make([]int, len(steps))
	next := make([][]int, len(steps))
	for i, st := range steps {
		for _, k := range st.After {
			j, ok := idx[k]
			if !ok || j == i {
				continue
			}
			indeg[i]++
			next[j] = append(next[j], i)
		}
	}
	less := func(a, b int) bool {
		if steps[a].Position != steps[b].Position {
			return steps[a].Position < steps[b].Position
		}
		return steps[a].Key < steps[b].Key
	}
	var ready []int
	for i := range steps {
		if indeg[i] == 0 {
			ready = append(ready, i)
		}
	}
	out := make([]int, 0, len(steps))
	seen := make([]bool, len(steps))
	for len(ready) > 0 {
		sort.SliceStable(ready, func(a, b int) bool { return less(ready[a], ready[b]) })
		cur := ready[0]
		ready = ready[1:]
		out = append(out, cur)
		seen[cur] = true
		for _, n := range next[cur] {
			indeg[n]--
			if indeg[n] == 0 {
				ready = append(ready, n)
			}
		}
	}
	if len(out) < len(steps) {
		rest := make([]int, 0, len(steps)-len(out))
		for i := range steps {
			if !seen[i] {
				rest = append(rest, i)
			}
		}
		sort.SliceStable(rest, func(a, b int) bool { return less(rest[a], rest[b]) })
		out = append(out, rest...)
	}
	return out
}

// flowHasCycle reports a dependency cycle among steps (keyed by step key), naming one step on it.
func flowHasCycle(after map[string][]string) (string, bool) {
	const (
		unvisited = 0
		active    = 1
		finished  = 2
	)
	state := make(map[string]int, len(after))
	var visit func(k string) (string, bool)
	visit = func(k string) (string, bool) {
		switch state[k] {
		case active:
			return k, true
		case finished:
			return "", false
		}
		state[k] = active
		for _, p := range after[k] {
			if at, found := visit(p); found {
				return at, true
			}
		}
		state[k] = finished
		return "", false
	}
	keys := make([]string, 0, len(after))
	for k := range after {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if at, found := visit(k); found {
			return at, true
		}
	}
	return "", false
}

// NormalizeFlowStepKey canonicalizes a step key: lowercase ASCII letters, digits, '-' and '_',
// at most 32 characters. Returns "" when nothing usable is left.
func NormalizeFlowStepKey(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == ' ' || r == '.' || r == '/' || r == ':':
			if b.Len() > 0 && !lastDash {
				b.WriteRune('-')
				lastDash = true
			}
		}
		if b.Len() >= 32 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}
