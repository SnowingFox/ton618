package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// While new turns are held for an update (TON-386), no sandbox is started or woken for anything but a turn
// that is already there: a shell, a desktop, a preview, a snapshot build and a connection test are
// refused. The database decides, in the transaction that admits the start (db.AdmitCreateCloudSandbox,
// db.AdmitResumeCloudSandbox, db.BeginCloudStart), so a hold that begins meanwhile either refuses the
// start or sees it.

// ErrStartsHeld: an operator holds new work while an update is installed. Nothing changed.
var ErrStartsHeld = errors.New("updates are being installed, try again in a few minutes")

// heldStart is what the caller of a start gets for err: ErrStartsHeld when the hold refused it.
func heldStart(err error, r db.CloudSandboxRow) error {
	if !errors.Is(err, db.ErrTurnsHeld) {
		return err
	}
	return &GateError{Code: protocol.CloudErrUnavailable, RequestID: r.RequestID, SandboxID: r.ID, Err: ErrStartsHeld, transient: true}
}

// beginStart admits a provider call that can start or wake a sandbox without its row showing that: a
// connect to one that should be running (the provider may have paused it), or a test sandbox. The
// caller calls done when the call is over.
func (s *Service) beginStart(ctx context.Context, r db.CloudSandboxRow) (done func(), err error) {
	id := NewRequestID()
	if err := s.db.BeginCloudStart(ctx, id); err != nil {
		return nil, heldStart(err, r)
	}
	return func() {
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.db.EndCloudStart(ectx, id); err != nil {
			s.logf("cloud: %v", err)
		}
	}, nil
}

// waitForStartHold blocks a snapshot build until starts are free again.
func (s *Service) waitForStartHold(ctx context.Context) {
	for {
		h, err := s.db.GetTurnHold(ctx)
		if err == nil && !h.Active {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(startHoldPoll):
		}
	}
}

const startHoldPoll = 2 * time.Second
