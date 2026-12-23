package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A message can arrive while the clean-up deletes the thread's last sandbox (TON-362). The database has decided between the
// two: when the use came first, nothing is deleted. When the permit came first, nobody uses that disk any more, and until
// its service confirms that it is gone, it holds its place. Then the message waits, and gets a fresh sandbox.

// endingError: the start has to wait for the end of this sandbox.
type endingError struct{ id string }

func (e endingError) Error() string { return "the last sandbox of this thread is still being deleted" }

// wakeWait is how long a start waits that is no turn. A turn waits until somebody stops it.
const wakeWait = time.Minute

// Ensure returns a ready sandbox for the owner thread: its live one (resumed if paused) or a
// new one. Concurrent calls for the same thread ID (e.g. main + side thread cold-starting
// simultaneously) are serialized so they share one newly created sandbox and never race to
// create two.
func (s *Service) Ensure(ctx context.Context, req StartRequest) (*Started, error) {
	if req.Kind != protocol.CloudSandboxKindPrebuild { // QueuePrebuild and runBuild ask for a build
		if err := s.refuse(req.OwnerUserID); err != nil {
			return nil, err
		}
	}
	wctx := ctx
	if req.TurnID == "" {
		c, cancel := context.WithTimeout(ctx, wakeWait)
		defer cancel()
		wctx = c
	}
	for {
		st, err := s.ensure(ctx, req)
		var ending endingError
		if !errors.As(err, &ending) {
			return st, err
		}
		if werr := s.waitForEnd(wctx, req, ending.id); werr != nil {
			return nil, &GateError{Code: protocol.CloudErrUnavailable, SandboxID: ending.id, Err: err, transient: true}
		}
	}
}

// waitForEnd waits until the sandbox is no longer ending. It helps along, because the next pass can be a while away.
func (s *Service) waitForEnd(ctx context.Context, req StartRequest, id string) error {
	req.progress(protocol.SandboxStageRequesting, "Waiting for the old sandbox to end", nil)
	for wait := 100 * time.Millisecond; ; wait = min(2*wait, 5*time.Second) {
		r, err := s.db.GetCloudSandbox(ctx, id)
		if err == nil && r.State == protocol.CloudSandboxKilling {
			s.settleEnding(ctx, r)
			r, err = s.db.GetCloudSandbox(ctx, id)
		}
		if errors.Is(err, db.ErrNotFound) || (err == nil && r.State != protocol.CloudSandboxKilling) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// settleEnding goes on with a sandbox that is 'killing'. With a permit it is deleted. Without one, from an older server for
// example, that state proves nothing: an unused one ends, and any other is looked at and kept.
func (s *Service) settleEnding(ctx context.Context, r db.CloudSandboxRow) {
	system := Actor{Kind: protocol.CloudActorSystem}
	_, perr := PermitOf(r)
	switch e := s.entry(r.ServiceID); {
	case perr == nil || (r.ProviderRef == "" && r.EndPermit != ""):
		_, _ = s.finishEnd(ctx, r, system, r.RequestID)
	case r.UseCount == 0:
		_, _ = s.endAt(ctx, r.ID, r.StateVersion, db.CloudPermitUnused, db.CloudDiskUse{}, system, firstNonEmpty(r.EndReason, protocol.CloudEndRequest))
	case e != nil && e.driver != nil && s.reachable(e, s.now()):
		s.recoverUnpermitted(ctx, e, r)
	}
}
