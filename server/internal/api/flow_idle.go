package api

import (
	"context"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Idle flow steps (TON-205). A step's status follows its links, so it keeps saying "in progress"
// or "needs you" after its crew went quiet, was released, or the work was dropped. Every few
// minutes the scheduler leader looks for steps that sat still for the idle window and wakes
// their captain once, grouped by flow, to settle them. The server never changes a status itself.

// FlowIdleSweepInterval is how often the leader looks for idle steps.
const FlowIdleSweepInterval = 5 * time.Minute

// StartFlowIdleSweep runs the idle-step nudge until ctx ends (start it under watchCtx, so a
// draining generation stops on handover).
func (s *Server) StartFlowIdleSweep(ctx context.Context) {
	if s.db == nil {
		return
	}
	every := FlowIdleSweepInterval
	if d, err := time.ParseDuration(os.Getenv("TON618_FLOW_STALE_SWEEP_EVERY")); err == nil && d >= 5*time.Second {
		every = d // smoke tests
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				runGuarded("flows: idle sweep", func() { s.SweepIdleFlowSteps(ctx, time.Now()) })
			}
		}
	}()
}

// flowIdleWaker is what the sweep needs from the coordinator (a fake in tests).
type flowIdleWaker interface {
	CanAutoWakeCaptain(ctx context.Context, captainID string) bool
	ActiveTurnID(threadID string) string
	AutoWakeCaptain(ctx context.Context, captainID, message string, source *protocol.MessageSource, causedBy string) error
}

// idleNudge is one step the sweep wakes a captain about, or (close) a finished flow a person
// reopened, which only a person or the captain closes.
type idleNudge struct {
	flow  protocol.Flow
	step  protocol.FlowStep
	close bool
}

// closeNudgeDue: the flow awaits a person's close and has waited the ready window.
func closeNudgeDue(f protocol.Flow, now time.Time, readyAfter time.Duration) bool {
	if !f.AwaitingClose || readyAfter <= 0 {
		return false
	}
	since, err := time.Parse(time.RFC3339Nano, f.AwaitingCloseSince)
	return err == nil && now.Sub(since) >= readyAfter
}

// SweepIdleFlowSteps nudges captains about idle steps once per step per idle window (a person
// talking to the captain re-arms it, see db.FlowIdleNudgeDue) and returns how many captains it
// woke. Only the scheduler leader sweeps, so one database gets one nudge even with a draining
// peer; the claim in ClaimFlowIdleNudges is atomic besides.
func (s *Server) SweepIdleFlowSteps(ctx context.Context, now time.Time) int {
	if s.db == nil || (s.automations != nil && !s.automations.IsLeader()) {
		return 0
	}
	waker := s.flowIdleWaker
	if waker == nil && s.coordinator != nil {
		waker = s.coordinator
	}
	if waker == nil {
		return 0
	}
	after := s.db.FlowIdleAfter()
	if after <= 0 {
		return 0
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	flows, err := s.db.ListActiveFlowsForIdleSweep(cctx, 500)
	if err != nil {
		log.Printf("flows: idle sweep: %s", errkind.Of(err))
		return 0
	}
	byCaptain := map[string][]protocol.Flow{}
	var captains []string
	readyAfter := s.db.FlowIdleWindows().Ready
	for _, f := range flows {
		if f.CaptainID == "" || (!hasIdleStep(f) && !closeNudgeDue(f, now, readyAfter)) {
			continue
		}
		if _, ok := byCaptain[f.CaptainID]; !ok {
			captains = append(captains, f.CaptainID)
		}
		byCaptain[f.CaptainID] = append(byCaptain[f.CaptainID], f)
	}
	sort.Strings(captains)
	sent := 0
	for _, captainID := range captains {
		// A captain mid-turn gets the nudge after it, not as a steer; a captain over the
		// auto-wake cap (or with auto-wake off) waits for a person. Nothing is claimed meanwhile.
		if waker.ActiveTurnID(captainID) != "" || !waker.CanAutoWakeCaptain(cctx, captainID) {
			continue
		}
		human, err := s.db.LastHumanTurnAt(cctx, captainID)
		if err != nil {
			continue
		}
		var nudges []idleNudge
		claimedAt := time.Now()
		claimedKeys := map[string][]string{}
		closeClaims := map[string]bool{} // flows whose close reminder this wake carries
		mine := byCaptain[captainID]
		sort.SliceStable(mine, func(i, j int) bool { return mine[i].Number < mine[j].Number })
		for _, f := range mine {
			var claims []db.FlowIdleClaim
			idle := map[string]protocol.FlowStep{}
			for _, st := range f.Steps {
				if st.Idle == nil {
					continue
				}
				since, err := time.Parse(time.RFC3339Nano, st.Idle.Since)
				if err != nil {
					continue
				}
				idle[st.Key] = st
				claims = append(claims, db.FlowIdleClaim{Key: st.Key, Since: since})
			}
			// A person-reopened flow whose steps are all finished: ask the captain to close it. Its
			// own claim (event kind close_nudge, never a step key), rechecked under the flow lock.
			if closeNudgeDue(f, now, readyAfter) {
				ok, err := s.db.ClaimFlowCloseNudge(cctx, f.ID, human, now, readyAfter, after)
				if err != nil {
					log.Printf("flows: close claim %s: %s", f.Code, errkind.Of(err))
				} else if ok {
					nudges = append(nudges, idleNudge{flow: f, close: true})
					closeClaims[f.ID] = true
				}
			}
			if len(claims) == 0 {
				continue
			}
			claimed, err := s.db.ClaimFlowIdleNudges(cctx, f.ID, claims, human, now, after)
			if err != nil {
				log.Printf("flows: idle claim %s: %s", f.Code, errkind.Of(err))
				continue
			}
			ok := make(map[string]bool, len(claimed))
			for _, k := range claimed {
				ok[k] = true
			}
			for _, st := range f.Steps {
				if ok[st.Key] {
					nudges = append(nudges, idleNudge{flow: f, step: idle[st.Key]})
					claimedKeys[f.ID] = append(claimedKeys[f.ID], st.Key)
				}
			}
		}
		if len(nudges) == 0 {
			continue
		}
		groups, err := s.nudgesByCause(cctx, captainID, nudges)
		for _, g := range groups {
			msg, src := formatFlowIdleWake(g.nudges, now)
			if err = waker.AutoWakeCaptain(cctx, captainID, msg, src, g.causedBy); err != nil {
				break
			}
		}
		if err != nil {
			log.Printf("flows: idle wake %s: %s", captainID, errkind.Of(err))
			continue
		}
		for flowID, keys := range claimedKeys {
			if err := s.db.MarkFlowIdleNudgesDelivered(cctx, flowID, keys, claimedAt.Add(-time.Second)); err != nil {
				log.Printf("flows: idle delivered %s: %s", flowID, errkind.Of(err))
			}
		}
		for flowID := range closeClaims {
			if err := s.db.MarkFlowCloseNudgeDelivered(cctx, flowID, claimedAt.Add(-time.Second)); err != nil {
				log.Printf("flows: close delivered %s: %s", flowID, errkind.Of(err))
			}
		}
		sent++
	}
	return sent
}

func hasIdleStep(f protocol.Flow) bool {
	for _, st := range f.Steps {
		if st.Idle != nil {
			return true
		}
	}
	return false
}

// formatFlowIdleWake is the captain's `[flow stale]` message: one line per idle step, then
// what to do with each. Flows go oldest first (FL number), steps in their flow's order.
func formatFlowIdleWake(nudges []idleNudge, now time.Time) (string, *protocol.MessageSource) {
	var codes []string
	seen := map[string]bool{}
	for _, n := range nudges {
		if !seen[n.flow.Code] {
			seen[n.flow.Code] = true
			codes = append(codes, n.flow.Code)
		}
	}
	var b strings.Builder
	b.WriteString("[flow stale] " + strings.Join(codes, ", "))
	for _, n := range nudges {
		if n.close {
			b.WriteString("\n- " + n.flow.Code + ": every step is finished, and a person reopened it, so ton618 will not close it. Close it with `ton flows close " +
				n.flow.Code + "` if it is done, or add the next step.")
			continue
		}
		b.WriteString("\n- " + n.flow.Code + " " + n.step.Key + ": " + idleStepLine(n.step, now))
	}
	ready, other := 0, 0
	var only idleNudge // the single non-ready step reminder, when there is exactly one
	for _, n := range nudges {
		if n.close {
			continue
		}
		if n.step.Ready {
			ready++
		} else {
			other++
			only = n
		}
	}
	if other == 1 && ready == 0 {
		n := only
		b.WriteString("\nUpdate it: done / cancelled / todo with a note + wake / keep needs_you with what you need (`ton flows step set " +
			n.flow.Code + " " + n.step.Key + " --status <s> --note '...'`).")
	} else if other > 0 {
		b.WriteString("\nUpdate each: done / cancelled / todo with a note + wake / keep needs_you with what you need (`ton flows step set <FL-n> <key> --status <s> --note '...'`).")
	}
	if ready > 0 {
		b.WriteString("\nReady steps: start them now (crew with `--flow <FL-n> --step <key>`), or mark them done if they already happened.")
	}
	b.WriteString("\nA step linked to an issue or crew follows it: prefer `--status auto` over a manual status.")
	return b.String(), &protocol.MessageSource{Kind: protocol.MessageSourceFlow, Title: strings.Join(codes, ", ")}
}

// idleStepLine: "needs you for 14h, no activity. Note: …" / "in progress for 2h, crew TH-12
// released." / "in progress for 2h, crew TH-12 finished its turn." / "ready for 1h: …" (TON-350).
func idleStepLine(st protocol.FlowStep, now time.Time) string {
	line := "in progress"
	switch {
	case st.Ready:
		line = "ready"
	case st.Status == protocol.IssueStatusNeedsYou:
		line = "needs you"
	}
	if since, err := time.Parse(time.RFC3339Nano, st.Idle.Since); err == nil {
		line += " for " + idleAgo(now.Sub(since))
	}
	crew := stepCrewCode(st)
	switch {
	case st.Ready:
		line += ": everything before it is finished and nothing is linked to it."
	case st.Idle.Released:
		line += ", crew " + strings.TrimSpace(crew+" released")
		if st.Issue != nil {
			line += " (" + st.Issue.Code + " still " + strings.ReplaceAll(string(st.Issue.Status), "_", " ") + ")"
		}
		line += "."
	case st.Idle.Quiet && crew != "":
		line += ", crew " + crew + " finished its turn, no activity."
	default:
		line += ", no activity."
	}
	if note := strings.Join(strings.Fields(st.Note), " "); note != "" {
		if r := []rune(note); len(r) > 100 {
			note = string(r[:100]) + "…"
		}
		line += " Note: " + note
	}
	return line
}

// stepCrewCode is the code of the thread working a step: its own, else its issue's assignee.
func stepCrewCode(st protocol.FlowStep) string {
	if st.Thread != nil && st.Thread.Code != "" {
		return st.Thread.Code
	}
	if st.Issue != nil && st.Issue.Assignee != nil {
		return st.Issue.Assignee.Code
	}
	return ""
}

// idleAgo is a coarse duration for the agent: 45m, 14h, 3d 2h.
func idleAgo(d time.Duration) string {
	switch {
	case d < time.Hour:
		m := int(d / time.Minute)
		if m < 1 {
			m = 1
		}
		return fmt.Sprintf("%dm", m)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		days := int(d / (24 * time.Hour))
		if h := int((d % (24 * time.Hour)) / time.Hour); h > 0 {
			return fmt.Sprintf("%dd %dh", days, h)
		}
		return fmt.Sprintf("%dd", days)
	}
}
