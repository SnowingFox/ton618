package sandbox

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// takeOver is for whoever is about to use r. A sandbox that a copy left running is nobody's run (TON-497): its person needs a
// place for it and credits, as for the wake of one that sleeps, and pays from here on. Any other sandbox stays as it is, and so
// does this one when either is missing. The error of a missing place is a refusal that a turn can wait for.
func (s *Service) takeOver(ctx context.Context, r db.CloudSandboxRow) (db.CloudSandboxRow, error) {
	if !r.AwakeAfterCopy() {
		return r, nil
	}
	if err := s.admitUse(ctx, r); err != nil {
		return r, err
	}
	out, full, err := s.db.TakeOverCloudCopy(ctx, r.ID, s.limitsFor(r.OwnerUserID))
	if err != nil {
		return r, err
	}
	if full != nil {
		return r, placeErr(full, r)
	}
	s.logSandbox(out, "its person takes it over after a copy")
	s.emit(out)
	return out, nil
}
