package api

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Workstream tracking issue status (TON-342): every trigger (thread status snapshots from the
// turn coordinator, archive/restore, PR links) funnels into syncWorkstreamIssue, which applies
// db.SyncWorkstreamIssueStatus and broadcasts the change to the room's audience.

const workstreamStatusSyncTimeout = 5 * time.Second

// syncWorkstreamIssueFor syncs the Workstream th belongs to: th itself when it is one, or the
// captain of a crew thread (a no-op unless that captain is a Workstream). It never blocks.
func (s *Server) syncWorkstreamIssueFor(th protocol.Thread) {
	if s.db == nil {
		return
	}
	id := ""
	switch {
	case protocol.IsWorkstream(th):
		id = th.ID
	case strings.TrimSpace(th.CaptainID) != "" && strings.TrimSpace(th.ParentThreadID) == "":
		id = strings.TrimSpace(th.CaptainID)
	}
	if id == "" {
		return
	}
	go s.syncWorkstreamIssue(context.Background(), id)
}

// syncWorkstreamIssueForIssue syncs the Workstream that owns iss (its tracking issue or one of
// its crew issues), for example after a PR was linked.
func (s *Server) syncWorkstreamIssueForIssue(iss protocol.Issue) {
	if s.db == nil {
		return
	}
	id := strings.TrimSpace(iss.WorkstreamID)
	if id == "" {
		id = strings.TrimSpace(iss.CaptainID)
	}
	if id == "" {
		return
	}
	go s.syncWorkstreamIssue(context.Background(), id)
}

func (s *Server) syncWorkstreamIssue(ctx context.Context, workstreamID string) {
	if !s.workstreamTrackingAvailable() {
		return // the boot pass covers rooms touched before the listener handoff
	}
	ctx, cancel := context.WithTimeout(ctx, workstreamStatusSyncTimeout)
	defer cancel()
	updated, err := s.db.SyncWorkstreamIssueStatus(ctx, workstreamID)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("workstream %s: sync tracking issue status: %v", workstreamID, err)
		}
		return
	}
	if updated != nil {
		s.broadcastIssueEventContext(ctx, "issue.updated", updated.ID, updated)
	}
}

// runWorkstreamStatusPass brings every Workstream's tracking issue status in line once per
// boot (legacy rooms stuck in Todo, archived rooms still open). It repeats harmlessly.
func (s *Server) runWorkstreamStatusPass(ctx context.Context) {
	after := ""
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, workstreamStatusSyncTimeout)
		ids, err := s.db.WorkstreamIDsPage(pageCtx, after, 32)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("workstream status pass: %v", err)
			}
			return
		}
		if len(ids) == 0 {
			return
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			s.syncWorkstreamIssue(ctx, id)
		}
		after = ids[len(ids)-1]
	}
}
