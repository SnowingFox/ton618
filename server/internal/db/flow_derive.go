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
//  2. any other override stands, unless it is stale: set by the captain or crew before the
//     linked issue closed (a person's pin, or one set after the close, always stands, TON-350);
//  3. a linked issue that is done or cancelled finishes the step, unless a crew still waits on a
//     person (needs_you) or runs (in_progress): live work is never hidden by an early close;
//  4. the linked issue's status, with needs_you when its crew waits on the owner (issue.NeedsYou);
//  5. the linked thread: running → in_progress, waiting on the owner or errored → needs_you,
//     released (archived) → done, idle → in_progress (started, between turns);
//  6. otherwise todo; Waiting marks a todo step whose predecessors are not all finished, and Ready
//     a gate step (nothing linked, no override) whose predecessors all are, in an active flow.
//
// facts (by step id) carry what links alone cannot say; nil means none known. flowFinishedTx and
// the sweep's candidates apply the same rules in SQL (repo_flow_step_facts.go).
func deriveFlowStatuses(f *protocol.Flow) { deriveFlowStatusesWith(f, nil) }

func deriveFlowStatusesWith(f *protocol.Flow, facts map[string]stepFacts) {
	byKey := make(map[string]*protocol.FlowStep, len(f.Steps))
	for i := range f.Steps {
		byKey[f.Steps[i].Key] = &f.Steps[i]
	}
	for _, idx := range topoOrder(f.Steps) {
		st := &f.Steps[idx]
		st.Status = deriveOneStep(st, facts[st.ID])
		st.Waiting, st.Ready = false, false
		if st.Status == protocol.IssueStatusTodo {
			preds := 0
			for _, k := range st.After {
				pred, ok := byKey[k]
				if !ok {
					continue
				}
				preds++
				if !isClosedIssueStatus(pred.Status) {
					st.Waiting = true
					break
				}
			}
			st.Ready = !st.Waiting && preds > 0 && isGateStep(*st) && f.State == protocol.FlowStateActive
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

func deriveOneStep(st *protocol.FlowStep, fx stepFacts) protocol.IssueStatus {
	ov := st.Override
	if isClosedIssueStatus(ov) || (ov != "" && !fx.pinStale) {
		return ov
	}
	if st.Issue != nil && isClosedIssueStatus(st.Issue.Status) {
		switch {
		case fx.waiting:
			return protocol.IssueStatusNeedsYou
		case fx.live:
			return protocol.IssueStatusInProgress
		}
		return st.Issue.Status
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

// isGateStep: a step with nothing linked and no manual status, such as "Review & ship". Its
// status cannot follow any work, so the captain moves it (TON-350).
func isGateStep(st protocol.FlowStep) bool {
	return st.Issue == nil && st.Thread == nil && st.Override == ""
}

// DefaultFlowIdleAfter is how long a step may sit in progress or needs-you with nothing moving
// before it counts as idle (TON-205); TON618_FLOW_STALE_AFTER overrides it.
const DefaultFlowIdleAfter = 12 * time.Hour

// DefaultFlowQuietAfter is the shorter window (TON-350) for a step whose crew finished its turn
// and nothing runs on it; TON618_FLOW_QUIET_AFTER overrides it.
const DefaultFlowQuietAfter = 2 * time.Hour

// DefaultFlowReadyAfter is how long a ready gate step may wait before its captain is nudged to
// start or settle it (TON-350); TON618_FLOW_READY_AFTER overrides it.
const DefaultFlowReadyAfter = time.Hour

// ParseFlowIdleAfter reads TON618_FLOW_STALE_AFTER: a Go duration ("12h", "90m"), at least a
// minute; "off" or "0" turns idle detection (and the nudge) off. Anything else is the default.
func ParseFlowIdleAfter(raw string) time.Duration {
	return parseFlowWindow(raw, DefaultFlowIdleAfter)
}

// parseFlowWindow reads one idle window: a Go duration of at least a minute, "off"/"0" for none,
// anything else the default.
func parseFlowWindow(raw string, def time.Duration) time.Duration {
	raw = strings.ToLower(strings.TrimSpace(raw))
	switch raw {
	case "":
		return def
	case "off", "0", "false", "no", "disabled":
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Minute {
		return def
	}
	return d
}

// FlowIdleWindows are the idle windows in use (TON-205, TON-350). Zero turns that kind off; an
// Idle of zero turns idle detection (and the nudge) off altogether.
type FlowIdleWindows struct {
	// Idle: a step in progress or needs-you with nothing moving, crew between turns or none.
	Idle time.Duration
	// Quiet: the same, but its crew finished its turn and sits idle; shorter, since nothing runs.
	Quiet time.Duration
	// Ready: a gate step whose predecessors are all finished.
	Ready time.Duration
}

// FlowIdleWindowsFromEnv reads TON618_FLOW_STALE_AFTER, TON618_FLOW_QUIET_AFTER and
// TON618_FLOW_READY_AFTER. The shorter windows never exceed the main one.
func FlowIdleWindowsFromEnv() FlowIdleWindows {
	return normalizeFlowWindows(FlowIdleWindows{
		Idle:  ParseFlowIdleAfter(os.Getenv("TON618_FLOW_STALE_AFTER")),
		Quiet: parseFlowWindow(os.Getenv("TON618_FLOW_QUIET_AFTER"), DefaultFlowQuietAfter),
		Ready: parseFlowWindow(os.Getenv("TON618_FLOW_READY_AFTER"), DefaultFlowReadyAfter),
	})
}

func normalizeFlowWindows(w FlowIdleWindows) FlowIdleWindows {
	if w.Idle <= 0 {
		return FlowIdleWindows{}
	}
	if w.Quiet > w.Idle {
		w.Quiet = w.Idle
	}
	if w.Ready > w.Idle {
		w.Ready = w.Idle
	}
	return w
}

// SetFlowIdleAfter overrides the main idle window and turns the shorter ones off (tests that
// pin one window). Zero turns idle detection off.
func (d *DB) SetFlowIdleAfter(after time.Duration) {
	d.SetFlowIdleWindows(FlowIdleWindows{Idle: after})
}

// SetFlowIdleWindows overrides every idle window (the environment at startup, tests).
func (d *DB) SetFlowIdleWindows(w FlowIdleWindows) {
	w = normalizeFlowWindows(w)
	d.flowIdleAfter.Store(int64(w.Idle))
	d.flowQuietAfter.Store(int64(w.Quiet))
	d.flowReadyAfter.Store(int64(w.Ready))
	d.flowIdleSet.Store(true)
}

// FlowIdleAfter is the main idle window in use.
func (d *DB) FlowIdleAfter() time.Duration { return d.FlowIdleWindows().Idle }

// FlowIdleWindows are the windows in use: SetFlowIdleWindows', else the environment's.
func (d *DB) FlowIdleWindows() FlowIdleWindows {
	if d.flowIdleSet.Load() {
		return FlowIdleWindows{
			Idle:  time.Duration(d.flowIdleAfter.Load()),
			Quiet: time.Duration(d.flowQuietAfter.Load()),
			Ready: time.Duration(d.flowReadyAfter.Load()),
		}
	}
	return FlowIdleWindowsFromEnv()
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
	// Quiet: the step has crew and every one sits idle (finished its turn, not waiting on the
	// owner), so the shorter window applies (TON-350).
	Quiet bool
}

// deriveStepIdle marks a step idle (TON-205) when its flow is active, no crew thread is live, and
// either it says work is going on (in_progress or needs_you) and nothing moved on it for the idle
// window (the quiet window when its crew finished its turn), or its crew was released; or it is a
// ready gate step left waiting for the ready window (TON-350). It only describes; the captain
// decides what the step becomes.
func deriveStepIdle(state protocol.FlowState, st protocol.FlowStep, act flowStepActivity, now time.Time, w FlowIdleWindows) *protocol.FlowStepIdle {
	if w.Idle <= 0 || state != protocol.FlowStateActive || act.Live {
		return nil
	}
	if st.Ready {
		if w.Ready <= 0 || now.Sub(act.Last) < w.Ready {
			return nil
		}
		return &protocol.FlowStepIdle{Since: formatTS(act.Last)}
	}
	if st.Status != protocol.IssueStatusInProgress && st.Status != protocol.IssueStatusNeedsYou {
		return nil
	}
	if act.Released {
		return &protocol.FlowStepIdle{Since: formatTS(act.Last), Released: true}
	}
	after, quiet := w.Idle, false
	if act.Quiet && w.Quiet > 0 && st.Status == protocol.IssueStatusInProgress {
		after, quiet = w.Quiet, true
	}
	if now.Sub(act.Last) < after {
		return nil
	}
	return &protocol.FlowStepIdle{Since: formatTS(act.Last), Quiet: quiet}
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
