package db

import (
	"os"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// deriveFlowStatuses fills each step's effective issue Status (and Waiting) and the flow's
// Progress and Complete from stored overrides, linked issues and threads, and the edges.
// Steps must already carry their Override, Issue, Thread and After fields.
//
// A step reads exactly like an issue. First match wins:
//  1. a finished override (done, cancelled) stands;
//  2. a linked issue that is done or cancelled finishes the step, so a stale override never
//     outlives the work;
//  3. any other override stands;
//  4. the linked issue's status, with needs_you when its crew waits on the owner (issue.NeedsYou);
//  5. the linked thread: running → in_progress, waiting on the owner or errored → needs_you,
//     released (archived) → done, idle → in_progress (started, between turns);
//  6. otherwise todo; Waiting marks a todo step whose predecessors are not all finished.
func deriveFlowStatuses(f *protocol.Flow) {
	byKey := make(map[string]*protocol.FlowStep, len(f.Steps))
	for i := range f.Steps {
		byKey[f.Steps[i].Key] = &f.Steps[i]
	}
	for _, idx := range topoOrder(f.Steps) {
		st := &f.Steps[idx]
		st.Status = deriveOneStep(st)
		st.Waiting = false
		if st.Status == protocol.IssueStatusTodo {
			for _, k := range st.After {
				if pred, ok := byKey[k]; ok && !isClosedIssueStatus(pred.Status) {
					st.Waiting = true
					break
				}
			}
		}
	}
	var p protocol.FlowProgress
	for _, st := range f.Steps {
		p.Total++
		switch st.Status {
		case protocol.IssueStatusDone:
			p.Done++
		case protocol.IssueStatusCancelled:
			p.Cancelled++
		case protocol.IssueStatusInProgress:
			p.InProgress++
		case protocol.IssueStatusInReview:
			p.InReview++
		case protocol.IssueStatusNeedsYou:
			p.NeedsYou++
		default:
			p.Todo++
		}
	}
	f.Progress = p
	f.Complete = p.Total > 0 && p.Done+p.Cancelled == p.Total
}

func deriveOneStep(st *protocol.FlowStep) protocol.IssueStatus {
	ov := st.Override
	if isClosedIssueStatus(ov) {
		return ov
	}
	if st.Issue != nil && isClosedIssueStatus(st.Issue.Status) {
		return st.Issue.Status
	}
	if ov != "" {
		return ov
	}
	// The crew thread waiting on the owner (or crashed) needs the owner whatever the issue says.
	if st.Thread != nil && !st.Thread.Archived &&
		(isAwaitingOwnerThreadStatus(string(st.Thread.Status)) || st.Thread.Status == protocol.ThreadStatusError) {
		return protocol.IssueStatusNeedsYou
	}
	if st.Issue != nil {
		if st.Issue.NeedsYou {
			return protocol.IssueStatusNeedsYou
		}
		if st.Issue.Status != protocol.IssueStatusTodo || st.Thread == nil {
			return st.Issue.Status
		}
	}
	if st.Thread != nil {
		switch {
		case st.Thread.Archived:
			return protocol.IssueStatusDone
		case isAwaitingOwnerThreadStatus(string(st.Thread.Status)), st.Thread.Status == protocol.ThreadStatusError:
			return protocol.IssueStatusNeedsYou
		default:
			return protocol.IssueStatusInProgress
		}
	}
	return protocol.IssueStatusTodo
}

// DefaultFlowIdleAfter is how long a step may sit in progress or needs-you with nothing moving
// before it counts as idle (TON-205); GALAXIA_FLOW_STALE_AFTER overrides it.
const DefaultFlowIdleAfter = 12 * time.Hour

// ParseFlowIdleAfter reads GALAXIA_FLOW_STALE_AFTER: a Go duration ("12h", "90m"), at least a
// minute; "off" or "0" turns idle detection (and the nudge) off. Anything else is the default.
func ParseFlowIdleAfter(raw string) time.Duration {
	raw = strings.ToLower(strings.TrimSpace(raw))
	switch raw {
	case "":
		return DefaultFlowIdleAfter
	case "off", "0", "false", "no", "disabled":
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Minute {
		return DefaultFlowIdleAfter
	}
	return d
}

// SetFlowIdleAfter overrides the idle window (GALAXIA_FLOW_STALE_AFTER at startup, tests).
// Zero turns idle detection off.
func (d *DB) SetFlowIdleAfter(after time.Duration) {
	d.flowIdleAfter.Store(int64(after))
	d.flowIdleSet.Store(true)
}

// FlowIdleAfter is the idle window in use: SetFlowIdleAfter's, else GALAXIA_FLOW_STALE_AFTER.
func (d *DB) FlowIdleAfter() time.Duration {
	if d.flowIdleSet.Load() {
		return time.Duration(d.flowIdleAfter.Load())
	}
	return ParseFlowIdleAfter(os.Getenv("GALAXIA_FLOW_STALE_AFTER"))
}

// flowStepActivity is what decides whether a step sits idle.
type flowStepActivity struct {
	// Last is the latest change on the step, its issue (fields, comments, links) or its crew
	// thread(s). The captain's own activity never counts: it runs for many reasons.
	Last time.Time
	// Live: a crew thread is running right now.
	Live bool
	// Released: the step has crew threads and every one was released (archived), while the step
	// still says work is going on. Its owner is gone, so it is idle at once.
	Released bool
}

// deriveStepIdle marks a step idle (TON-205) when its flow is active, it says work is going on
// (in_progress or needs_you), no crew thread is live, and nothing moved on it for `after`, or its
// crew was released. It only describes; the captain decides what the step becomes.
func deriveStepIdle(state protocol.FlowState, st protocol.FlowStep, act flowStepActivity, now time.Time, after time.Duration) *protocol.FlowStepIdle {
	if after <= 0 || state != protocol.FlowStateActive {
		return nil
	}
	if st.Status != protocol.IssueStatusInProgress && st.Status != protocol.IssueStatusNeedsYou {
		return nil
	}
	if act.Live {
		return nil
	}
	if !act.Released && now.Sub(act.Last) < after {
		return nil
	}
	return &protocol.FlowStepIdle{Since: formatTS(act.Last), Released: act.Released}
}

// isLiveCrewStatus: the crew thread is working. A thread waiting on the owner is not: after the
// idle window its captain is nudged too (it may remind the owner, or move the step).
func isLiveCrewStatus(status protocol.ThreadStatus) bool {
	return status == protocol.ThreadStatusRunning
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
