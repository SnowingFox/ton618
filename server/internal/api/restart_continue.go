package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/oldagent"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// deviceSettled is how long a device must be connected before a cut thread goes on there. Its daemon
// stops the agents of the old server when it meets the new one, which takes at most 5 seconds.
var deviceSettled = 15 * time.Second

// StartContinues lets the threads whose turns the last restart cut go on by themselves. Without this
// call (the operator switched it off) nothing does, also not what an earlier start planned.
func (s *Server) StartContinues(ctx context.Context, cut []string) {
	s.continues.Store(true)
	s.planContinues(ctx, cut)
	go s.stopOldAgents(ctx)
}

// PlanContinues is called with the running turns when the server stops, before it ends them.
func (s *Server) PlanContinues(ctx context.Context, active map[string]string) {
	if !s.continues.Load() {
		return
	}
	turns := make([]string, 0, len(active))
	for _, turnID := range active {
		turns = append(turns, turnID)
	}
	s.planContinues(ctx, turns)
}

func (s *Server) planContinues(ctx context.Context, turns []string) {
	n, err := s.db.PlanContinues(ctx, slices.DeleteFunc(turns, func(id string) bool { return id == "" }), automations.ContinueMessage, time.Now())
	if err != nil {
		log.Printf("restart: the cut threads do not go on by themselves: %v", err)
	} else if n > 0 {
		log.Printf("restart: %d cut thread(s) go on by themselves", n)
	}
}

// stopOldAgents stops the agents that outlived the old server right away, not only when it is their
// thread's turn: until then they would work on unseen. checkContinue looks again.
func (s *Server) stopOldAgents(ctx context.Context) {
	waiting, err := s.db.PendingContinues(ctx)
	if err != nil {
		log.Printf("restart: %v", err)
		return
	}
	var wg sync.WaitGroup
	for _, w := range waiting {
		th, err := s.db.GetThread(ctx, w.ThreadID)
		if err != nil {
			continue
		}
		cut, err := s.db.GetTurn(ctx, db.CutTurnID(w.ID))
		if err != nil || cut.ErrorCode != turn.ServerRestartedCode {
			continue
		}
		wg.Go(func() {
			if _, err := s.oldAgentGone(ctx, th, cut); err != nil {
				log.Printf("restart: %s does not go on by itself: %v", th.Code, err)
			}
		})
	}
	wg.Wait()
}

// checkContinue reports whether a cut thread can go on now. An error means that it does not go on by
// itself at all.
func (s *Server) checkContinue(ctx context.Context, th protocol.Thread, cut protocol.TurnRecord) (bool, error) {
	switch {
	case !s.continues.Load():
		return false, errors.New("Going on after a restart is switched off")
	case s.coordinator.TurnsHeld(ctx):
		return false, nil
	case s.coordinator.IsTurnActive(th.ID):
		return false, errors.New("The thread is busy")
	case th.IsCaptain && !s.coordinator.CanAutoWakeCaptain(ctx, th.ID):
		return false, errors.New("The captain is not woken automatically now")
	}
	if cut.UserID == "" && th.CreatedByUserID != "" { // it ran as the thread's owner
		if err := s.checkWakeupSender(ctx, db.WakeupRow{ThreadWakeup: protocol.ThreadWakeup{CreatedByUserID: th.CreatedByUserID}}, th); err != nil {
			return false, err
		}
	}
	if reason, err := s.outcomeThreadGate(ctx, th); err != nil {
		return false, err
	} else if reason != "" {
		return false, errors.New(reason)
	}
	return s.oldAgentGone(ctx, th, cut)
}

// oldAgentGone makes sure that the agent of a cut turn is gone: two agents must never work in one
// folder. False means not yet, an error that it can't be sure.
func (s *Server) oldAgentGone(ctx context.Context, th protocol.Thread, cut protocol.TurnRecord) (bool, error) {
	tgt, err := s.db.GetTarget(ctx, th.TargetID)
	if err != nil {
		return false, err
	}
	if tgt.Kind != protocol.TargetKindLocal || tgt.MachineID != "" || tgt.NodeID == "" {
		return false, errors.New("The server can't tell whether the old agent still runs there")
	}
	rt, ok := s.nodeHub.GetNode(tgt.NodeID)
	if !ok {
		return false, nil
	}
	switch n := rt.(type) {
	case *node.EmbeddedLocalNode:
		began, err := time.Parse(time.RFC3339Nano, cut.StartedAt)
		if err != nil {
			return false, err
		}
		command := map[protocol.HarnessID]string{protocol.HarnessClaudeCode: "claude", protocol.HarnessCodex: "codex", protocol.HarnessOpenCode: "opencode"}[cut.Harness]
		err = oldagent.Stop(oldagent.Agent{TurnID: cut.ID, APIURL: s.coordinator.AgentAPIURL(tgt), Command: command, Since: began}, target.DefaultGracePeriod)
		if err != nil {
			return false, fmt.Errorf("The old agent may still run: %w", err)
		}
		return true, nil
	case interface{ ConnectedSince() time.Time }:
		return time.Since(n.ConnectedSince()) >= deviceSettled, nil
	}
	return false, errors.New("The server can't tell whether the old agent still runs there")
}

func (s *Server) sendContinue(ctx context.Context, th protocol.Thread, in turn.StartTurnInput) (turn.SendResult, error) {
	if th.IsCaptain {
		s.coordinator.CountAutoWake(th.ID)
	}
	return s.coordinator.SendOrSteer(ctx, th.ID, in)
}
