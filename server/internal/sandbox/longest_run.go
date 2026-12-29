package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// How long a sandbox runs without a pause (TON-418). At the limit every server ends the turns it runs there, with a
// reason they can read. Then the sandbox is saved and paused like an idle one, and the next message wakes it.

// RunLimit is the limit a sandbox has reached.
type RunLimit struct {
	Max  time.Duration
	Free bool // it is the one for people who have only the free time
	// Unpaid is why nothing pays for it any more, down to the floor: protocol.CloudErrOutOfCredits, ...MemberCap or
	// ...OrganizationCap (TON-621). "": it has reached Max.
	Unpaid string
}

// TurnEnder ends the turns that this server runs on a sandbox's node. It doesn't wait for them, and may be called again.
type TurnEnder interface {
	EndTurns(nodeID string, limit RunLimit)
}

// FreeTimeBilling is implemented by a Billing that gives people free time.
type FreeTimeBilling interface {
	// OnFreeTime reports whether nothing else pays for the workspace's sandboxes.
	OnFreeTime(ctx context.Context, workspaceID string) (bool, error)
}

// endTurnsGrace is how long the turns have to end and push their branch. After it the sandbox is paused under them: their
// server may be gone, or too old to know this limit.
const endTurnsGrace = 5 * time.Minute

// SetTurnEnder wires what ends the turns of a sandbox that has run for too long.
func (s *Service) SetTurnEnder(t TurnEnder) {
	s.mu.Lock()
	s.ender = t
	s.mu.Unlock()
}

// onFreeTime is false when billing can't say it: nobody's work is stopped for that. It is asked again soon.
func (s *Service) onFreeTime(ctx context.Context, r db.CloudSandboxRow) bool {
	b, ok := s.billing.(FreeTimeBilling)
	if !ok || r.Kind != string(protocol.CloudSandboxKindThread) {
		return false
	}
	free, err := b.OnFreeTime(ctx, r.WorkspaceID)
	if err != nil {
		s.logSandbox(r, "is it on free time: %v", err)
	}
	return err == nil && free
}

// longestRun is the limit for this sandbox (Max 0 = none).
func (s *Service) longestRun(ctx context.Context, r db.CloudSandboxRow) RunLimit {
	free := s.cfg.Person.FreeMaxRun
	if free > 0 && (s.cfg.MaxRun <= 0 || free < s.cfg.MaxRun) && s.onFreeTime(ctx, r) {
		return RunLimit{Max: free, Free: true}
	}
	return RunLimit{Max: s.cfg.MaxRun}
}

// ranTooLong reports whether it has reached its limit. over is for how long.
func (s *Service) ranTooLong(ctx context.Context, r db.CloudSandboxRow, now time.Time) (limit RunLimit, over time.Duration, yes bool) {
	if r.LastRunningAt == nil || r.State != protocol.CloudSandboxRunning {
		return RunLimit{}, 0, false
	}
	ran := now.Sub(*r.LastRunningAt)
	if (s.cfg.MaxRun <= 0 || ran < s.cfg.MaxRun) && (s.cfg.Person.FreeMaxRun <= 0 || ran < s.cfg.Person.FreeMaxRun) {
		return RunLimit{}, 0, false // the usual case doesn't ask billing
	}
	limit = s.longestRun(ctx, r)
	return limit, ran - limit.Max, limit.Max > 0 && ran >= limit.Max
}

func (s *Service) canPause(r db.CloudSandboxRow) bool {
	e := s.entry(r.ServiceID)
	return e != nil && e.driver != nil && e.driver.Capabilities().Pause
}

// endLongTurns is called for every sandbox that a turn of this server holds, once per heartbeat.
func (s *Service) endLongTurns(ctx context.Context, r db.CloudSandboxRow) {
	s.mu.Lock()
	ender := s.ender
	s.mu.Unlock()
	if ender == nil || !s.canPause(r) {
		return
	}
	limit, _, yes := s.ranTooLong(ctx, r, s.now())
	if !yes {
		var why string
		if why, yes = s.unpaid(ctx, r); yes {
			limit = RunLimit{Unpaid: why}
		}
	}
	if yes {
		go ender.EndTurns(NodeIDFor(r.ID), limit) // a turn that ends needs the lock that the heartbeat has
	}
}

// restBeforeTurn pauses a sandbox that has run for too long before a new turn uses it: the turn would be ended within a
// minute. While turns there are still ending, it waits for them. The caller wakes it again.
func (s *Service) restBeforeTurn(ctx context.Context, req StartRequest, r db.CloudSandboxRow) (db.CloudSandboxRow, error) {
	for told := false; s.canPause(r); {
		if _, _, yes := s.ranTooLong(ctx, r, s.now()); !yes {
			break
		}
		if !told {
			told = true
			req.progress(protocol.SandboxStageResuming, "Pausing the sandbox after its longest run", &r)
		}
		if r.BusyHolder == "" && !s.Busy(r.ID) {
			out, err := s.pauseSandbox(ctx, r.ID, r.StateVersion, Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndMaxRun, false)
			if err == nil {
				return out, nil
			}
			if !errors.Is(err, db.ErrCloudStateConflict) && !errors.Is(err, db.ErrConflict) {
				return r, &GateError{Code: protocol.CloudErrSandboxStartFailed, RequestID: r.RequestID, SandboxID: r.ID, transient: true,
					Err: fmt.Errorf("it has to pause after its longest run, and that failed: %w", err)}
			}
		}
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		cur, err := s.db.GetCloudSandbox(ctx, r.ID)
		if err != nil {
			return r, err
		}
		r = cur
	}
	return r, nil
}
