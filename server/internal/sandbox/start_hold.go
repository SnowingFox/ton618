package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrStartsHeld: an operator holds new work while an update is installed (TON-386). Nothing changed.
var ErrStartsHeld = errors.New("updates are being installed, try again in a few minutes")

// SetStartHold wires whether starts are held. A turn that was there before the hold still gets its
// sandbox; a shell, a desktop, a preview or a snapshot build waits.
func (s *Service) SetStartHold(held func(context.Context) bool) {
	s.mu.Lock()
	s.startHold = held
	s.mu.Unlock()
}

func (s *Service) startsHeld(ctx context.Context) bool {
	s.mu.Lock()
	held := s.startHold
	s.mu.Unlock()
	return held != nil && held(ctx)
}

func (s *Service) refuseHeldStart(ctx context.Context, req StartRequest) error {
	if req.TurnID != "" || !s.startsHeld(ctx) {
		return nil
	}
	return &GateError{Code: protocol.CloudErrUnavailable, Err: ErrStartsHeld, transient: true}
}

// waitForStartHold blocks a snapshot build until starts are free again.
func (s *Service) waitForStartHold(ctx context.Context) {
	for s.startsHeld(ctx) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(startHoldPoll):
		}
	}
}

const startHoldPoll = 2 * time.Second
