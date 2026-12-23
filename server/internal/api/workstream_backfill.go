package api

import (
	"context"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"log"
	"time"
)

// PrepareWorkstreamTracking closes the write path before either HTTP listener
// starts. The returned worker must start only after the listener handoff. Both
// explicit creation and backfill publish live issues visible to older readers.
func (s *Server) PrepareWorkstreamTracking(ctx context.Context, waitForReaders func(context.Context) error) func() {
	ready := make(chan struct{})
	s.workstreamTrackingReady = ready
	return func() {
		if err := waitForReaders(ctx); err != nil || ctx.Err() != nil {
			return
		}
		close(ready)
		// TON-342: one status reconciler (its first sweep is the boot pass) beside the backfill.
		go s.runWorkstreamReconciler(ctx)
		s.runWorkstreamIssueBackfill(ctx)
	}
}

func (s *Server) workstreamTrackingAvailable() bool {
	if s.workstreamTrackingReady == nil {
		return true // Standalone servers have no inherited listeners.
	}
	select {
	case <-s.workstreamTrackingReady:
		return true
	default:
		return false
	}
}

// runWorkstreamIssueBackfill stays off the migration and readiness paths.
// Revisit missed rows after lock contention, restores and rolling upgrades
// where a previous generation can still create an untracked Workstream.
func (s *Server) runWorkstreamIssueBackfill(ctx context.Context) {
	after := ""
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ids, err := s.db.MissingWorkstreamTrackers(pageCtx, after)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("list untracked workstreams: %s", errkind.Of(err))
		}
		delay := time.Minute * 5
		if len(ids) > 0 {
			for _, id := range ids {
				if ctx.Err() != nil {
					return
				}
				after = id
				writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				issue, err := s.db.BackfillWorkstreamIssue(writeCtx, id)
				if err != nil {
					log.Printf("backfill workstream %s: %s", id, errkind.Of(err))
				} else if issue != nil {
					s.broadcastIssueEventContext(writeCtx, "issue.created", issue.ID, issue)
					s.markWorkstreamDirty(id) // TON-342: a quiet legacy room gets its status now
				}
				cancel()
			}
			delay = 250 * time.Millisecond
		} else {
			after = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
