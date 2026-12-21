package api

import (
	"context"
	"log"
	"time"
)

// RunWorkstreamIssueBackfill stays off the migration and readiness paths.
// Revisit missed rows after lock contention, restores and rolling upgrades
// where a previous generation can still create an untracked Workstream.
func (s *Server) RunWorkstreamIssueBackfill(ctx context.Context) {
	after := ""
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ids, err := s.db.MissingWorkstreamTrackers(pageCtx, after)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("list untracked workstreams: %v", err)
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
					log.Printf("backfill workstream %s: %v", id, err)
				} else if issue != nil {
					s.broadcastIssueEventContext(writeCtx, "issue.created", issue.ID, issue)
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
