package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A pause or a wake belongs to the server that began it (TON-362): the row says "pausing" or "resuming"
// and carries its claim (OpSeq). While it is open, no turn or shell gets in. When its answer is not clear,
// the state stays, and the next pass asks the provider and repeats the call, which is safe. An answer that
// comes after another server took over changes nothing.

// pauseClaim is longer than our own wait for the provider's answer to a pause.
const (
	pauseTimeout = 2 * time.Minute
	pauseClaim   = 3 * time.Minute
)

func durp(d time.Duration) *time.Duration { return &d }

func underway(r db.CloudSandboxRow) bool {
	return r.State == protocol.CloudSandboxPausing || r.State == protocol.CloudSandboxResuming
}

// unclear reports whether a failed provider call may still have taken effect.
func unclear(err error) bool {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.Status == 0 && errors.Is(pe.Kind, ErrRetryable) || pe.Status >= 500 && !errors.Is(pe.Kind, ErrUnsupported) && !errors.Is(pe.Kind, ErrNoRoom) && !errors.Is(pe.Kind, ErrImage)
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// finishPause asks the provider to pause r, whose claim this server holds, and writes how it ended. Without a clear
// answer the state stays: a pause that comes late must find nobody at work.
func (s *Service) finishPause(ctx context.Context, e *svcEntry, r db.CloudSandboxRow, actor Actor, reason, reqID string) (db.CloudSandboxRow, error) {
	ctx = context.WithoutCancel(ctx) // whoever asked may be gone, the answer still counts
	cctx, cancel := context.WithTimeout(ctx, pauseTimeout)
	pr, res, perr := e.driver.Pause(cctx, CallMeta{RequestID: reqID}, r.ProviderRef)
	cancel()
	if perr == nil {
		return s.markPausedBy(ctx, r, Info{PauseMode: pr.Mode}, actor, reason, reqID, res.ProviderRequestID)
	}
	s.recordCallFailure(ctx, e, perr)
	// It ran on after the save before this pause, or nobody knows for how long it did. Without this step the claim runs
	// out, and settleOperation takes it.
	cur, err := s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{LookAgain: true}, nil)
	if err != nil || cur.OpSeq != r.OpSeq {
		return r, errors.Join(perr, err)
	}
	r = cur
	// A conflict can mean that it is paused already: an earlier request worked, and its answer was lost.
	open, conflict := unclear(perr), errors.Is(perr, ErrConflict)
	if open || conflict {
		switch info, err := s.providerInfo(ctx, e, r); {
		case err == nil && (info.State == ProviderPaused || info.State == ProviderStopped):
			return s.markPausedBy(ctx, r, info, actor, reason, reqID, res.ProviderRequestID)
		case err == nil && info.State == ProviderGone:
			return s.markGone(ctx, r, r.StateVersion, protocol.CloudEndLost, "", perr)
		case err != nil || info.State == ProviderPausing:
			open = true
		}
	}
	if open {
		out, err := s.transition(ctx, r, "", db.CloudSandboxPatch{ClaimFor: durp(0), PauseError: strp(perr.Error())}, nil)
		if err != nil {
			s.logSandbox(r, "leave the pause open: %v", err)
			out = r
		}
		return out, fmt.Errorf("the pause has no clear answer yet: %w", perr)
	}
	r, err = s.backToRunning(ctx, r, perr.Error(), &db.CloudEventRow{Type: protocol.CloudEventPauseRefused, ActorKind: protocol.CloudActorProvider, RequestID: reqID,
		ProviderRequestID: firstNonEmpty(ProviderRequestIDOf(perr), res.ProviderRequestID), Data: map[string]any{"error": perr.Error()}})
	if errors.Is(err, db.ErrCloudStateConflict) {
		return r, fmt.Errorf("%w (%w)", perr, err)
	}
	return r, perr
}

func (s *Service) providerInfo(ctx context.Context, e *svcEntry, r db.CloudSandboxRow) (Info, error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return e.driver.Info(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
}

// settleOperation takes over a pause or a wake whose server is gone or got no clear answer. What the provider
// still runs is paused: nobody uses it.
func (s *Service) settleOperation(ctx context.Context, e *svcEntry, r db.CloudSandboxRow) error {
	// Nobody knows for how long it ran after the save before its pause.
	r, err := s.transition(ctx, r, "", db.CloudSandboxPatch{LookAgain: true, ClaimFor: durp(pauseClaim)}, nil)
	if err != nil {
		return err // another server took it
	}
	system := Actor{Kind: protocol.CloudActorSystem}
	info, err := s.providerInfo(ctx, e, r)
	if err == nil {
		switch info.State {
		case ProviderGone:
			_, err = s.markGone(ctx, r, r.StateVersion, protocol.CloudEndLost, "", nil)
			return err
		case ProviderPaused, ProviderStopped:
			_, err = s.markPausedBy(ctx, r, info, Actor{Kind: protocol.CloudActorProvider}, "idle", r.RequestID, "")
			return err
		}
		if !e.driver.Capabilities().Pause {
			_, err = s.backToRunning(ctx, r, ErrUnsupported.Error(), nil)
			return err
		}
		_, err = s.finishPause(ctx, e, r, system, "idle", r.RequestID)
		return err
	}
	s.recordCallFailure(ctx, e, err)
	_, _ = s.transition(ctx, r, "", db.CloudSandboxPatch{ClaimFor: durp(0)}, nil)
	return err
}

// waitForOperation returns the sandbox once no pause or wake is under way. A wake that its server left is
// returned as it is: waking it again is safe. What a copy left behind can have a pause under way, so that is settled first.
func (s *Service) waitForOperation(ctx context.Context, req StartRequest, e *svcEntry, r db.CloudSandboxRow) (db.CloudSandboxRow, error) {
	for told := false; underway(r); {
		if !r.OpOpen {
			if r.State == protocol.CloudSandboxResuming && !r.CopyLeft() {
				return r, nil
			}
			if err := s.settleOperation(ctx, e, r); err != nil && !errors.Is(err, db.ErrCloudStateConflict) {
				s.logSandbox(r, "settle a %s sandbox: %v", r.State, err)
			}
		} else if r.Copying() {
			s.stopCopies(ctx, r.ID) // nobody waits for a copy
		} else if !told {
			told = true
			req.progress(protocol.SandboxStageResuming, "Waiting for the sandbox to finish "+string(r.State), &r)
		}
		cur, err := s.db.GetCloudSandbox(ctx, r.ID)
		if err != nil {
			return r, err
		}
		if r = cur; !underway(r) {
			break
		}
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	switch {
	case r.State.Terminal():
		return r, db.ErrCloudStateConflict // look again
	case r.State == protocol.CloudSandboxKilling:
		return r, endingError{r.ID}
	}
	return r, nil
}
