package api

import (
	"context"
	"log"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// linkedIssueState is the issue a new thread was linked to, before and right after the link.
type linkedIssueState struct{ before, linked *protocol.Issue }

// sendFirstMessage starts the message a thread was created with, or stores it to wait (TON-543). When neither works the
// thread is taken back, so its sender has no empty thread and still has the text; the request is answered then, and ok is
// false. input gets the attachments bound to the thread.
func (s *Server) sendFirstMessage(w http.ResponseWriter, r *http.Request, created protocol.Thread, issue linkedIssueState,
	atts []protocol.TurnAttachment, input func(bound []protocol.TurnAttachment) turn.StartTurnInput) (_ protocol.Thread, _ *protocol.FirstMessage, ok bool) {
	ctx := context.WithoutCancel(r.Context()) // the thread is there: its message goes in too, whoever leaves
	bound, status, code, msg := s.resolveUploadedAttachments(ctx, r, created.ID, atts)
	if status != 0 {
		s.takeBackThread(ctx, r, created, issue)
		writeError(w, status, code, msg)
		return created, nil, false
	}
	res, why, err := s.coordinator.StartOrKeep(ctx, created.ID, input(bound))
	if err != nil {
		log.Printf("thread %s: its first message is not stored: %s", created.ID, errkind.Of(err))
		s.takeBackThread(ctx, r, created, issue) // stays if the message is stored after all (db.ErrCommitUnknown)
		writeSendTurnError(w, err)
		return created, nil, false
	}
	if fresh, err := s.db.GetThread(ctx, created.ID); err == nil {
		created = fresh
	}
	return created, firstMessageOf(res, why), true
}

func firstMessageOf(res turn.SendResult, why turn.Kept) *protocol.FirstMessage {
	out := &protocol.FirstMessage{Stored: true}
	switch {
	case res.Queued == nil:
	case why == turn.KeptOffline:
		out.Waits = "its computer is offline"
	case why == turn.KeptBehind:
		out.Waits = "another message was there first"
	case res.Queued.Waits == protocol.QueuedWaitsNextTurn:
		out.Waits = "it is read with the next message a person writes there"
	default:
		out.Waits = "new turns are on hold for a moment"
	}
	return out
}

// takeBackThread undoes the creation of a thread whose first message can't be stored, unless somebody has used it already.
// Uploads go back to their sender, whose draft still names them. Of the issue it was linked to goes back what the link
// changed and nobody has changed since.
func (s *Server) takeBackThread(ctx context.Context, r *http.Request, created protocol.Thread, issue linkedIssueState) {
	gone, err := s.db.TakeBackThread(ctx, created.ID)
	if err != nil {
		log.Printf("thread %s: not taken back: %s", created.ID, errkind.Of(err))
		return
	}
	if ev := (protocol.WorkspaceEvent{WorkspaceID: created.WorkspaceID, Type: "thread.deleted", ThreadID: created.ID}); s.realtimeHub != nil && ev.ScopeToThread(created) {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
	s.cleanupOrphanDriveBlobs(ctx, gone.DriveBlobKeys)
	if s.cloud != nil && len(gone.Sandboxes) > 0 {
		s.cloud.EndDeletedThreads(ctx, gone.Sandboxes)
	}
	if issue.before == nil || issue.linked == nil {
		return
	}
	back, err := s.db.UpdateIssueWith(context.WithoutCancel(s.issueActorContext(r)), created.WorkspaceID, issue.before.ID, func(cur protocol.Issue) db.IssuePatch {
		var p db.IssuePatch
		if cur.AssignedThreadID == "" { // it went with the thread
			p.AssignedThreadID = &issue.before.AssignedThreadID
		}
		if cur.CaptainID == issue.linked.CaptainID {
			p.CaptainID = &issue.before.CaptainID
		}
		if cur.Status == issue.linked.Status {
			p.Status = &issue.before.Status
		}
		return p
	})
	if err != nil {
		log.Printf("issue %s: not put back after a refused create: %s", issue.before.ID, errkind.Of(err))
		return
	}
	s.broadcastIssueEvent("issue.updated", back.ID, &back)
}
