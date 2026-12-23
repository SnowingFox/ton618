package sandbox

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// MayChange is called before somebody changes something in a running sandbox without a use, as a preview can: its app
// writes when a person clicks there. What the last save found then says nothing any more (TON-451).
func (s *Service) MayChange(ctx context.Context, r db.CloudSandboxRow) error {
	if r.SaveOutcome != db.CloudSaveSaved && r.SaveOutcome != db.CloudSaveRefused && !r.SaveRuns {
		return nil
	}
	return s.db.LookAtCloudWorkAgain(ctx, r.ID)
}

// lookedAtOldSaves sets back what servers before TON-451 stored, before this server's first pass.
func (s *Service) lookedAtOldSaves(ctx context.Context) bool {
	s.mu.Lock()
	done := s.oldSavesSeen
	s.mu.Unlock()
	if done {
		return true
	}
	n, err := s.db.LookAgainAfterOlderServers(ctx)
	if err != nil {
		s.logf("cloud: %v", err)
		return false
	}
	if n > 0 {
		s.logf("cloud: %d sandboxes were awake after their last save, so another one runs before their end", n)
	}
	s.mu.Lock()
	s.oldSavesSeen = true
	s.mu.Unlock()
	return true
}
