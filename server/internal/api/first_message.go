package api

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// sendFirstMessage starts the message a thread was created with, or stores it to wait (TON-543). When neither works the
// thread is taken back, so its sender has no empty thread and still has the text; the request is answered then, and ok is
// false. issue is the one the thread was linked to, as it was before. input gets the attachments bound to the thread.
func (s *Server) sendFirstMessage(w http.ResponseWriter, r *http.Request, created protocol.Thread, issue *protocol.Issue,
	atts []protocol.TurnAttachment, input func(bound []protocol.TurnAttachment) turn.StartTurnInput) (_ protocol.Thread, _ *protocol.FirstMessage, ok bool) {
	ctx := context.WithoutCancel(r.Context()) // the thread is there: its message goes in too, whoever leaves
	bound, status, code, msg := s.resolveUploadedAttachments(ctx, r, created.ID, atts)
	if status != 0 {
		s.takeBackThread(ctx, r, created, issue)
		writeError(w, status, code, msg)
		return created, nil, false
	}
	res, offline, err := s.coordinator.StartOrKeep(ctx, created.ID, input(bound))
	if err != nil {
		log.Printf("thread %s: its first message is not stored: %s", created.ID, errkind.Of(err))
		if !errors.Is(err, db.ErrCommitUnknown) { // else it may be: the thread stays, to look
			s.takeBackThread(ctx, r, created, issue)
		}
		writeSendTurnError(w, err)
		return created, nil, false
	}
	if fresh, err := s.db.GetThread(ctx, created.ID); err == nil {
		created = fresh
	}
	return created, firstMessageOf(res, offline), true
}

func firstMessageOf(res turn.SendResult, offline bool) *protocol.FirstMessage {
	out := &protocol.FirstMessage{Stored: true}
	switch {
	case res.Queued == nil:
	case offline:
		out.Waits = "its computer is offline"
	case res.Queued.Waits == protocol.QueuedWaitsNextTurn:
		out.Waits = "it is read with the next message a person writes there"
	default:
		out.Waits = "new turns are on hold for a moment"
	}
	return out
}

// takeBackThread undoes the creation of a thread whose first message can't be stored. Uploads go back to their sender,
// whose draft still names them, and the issue to where it was.
func (s *Server) takeBackThread(ctx context.Context, r *http.Request, created protocol.Thread, issue *protocol.Issue) {
	if err := s.db.ReleaseThreadUploads(ctx, created.ID); err != nil {
		log.Printf("thread %s: its uploads were not given back, so it stays: %s", created.ID, errkind.Of(err))
		return
	}
	if issue != nil {
		back, err := s.db.UpdateIssueWith(context.WithoutCancel(s.issueActorContext(r)), created.WorkspaceID, issue.ID, func(cur protocol.Issue) db.IssuePatch {
			if cur.AssignedThreadID != created.ID {
				return db.IssuePatch{}
			}
			return db.IssuePatch{AssignedThreadID: &issue.AssignedThreadID, CaptainID: &issue.CaptainID, Status: &issue.Status}
		})
		if err == nil {
			s.broadcastIssueEvent("issue.updated", back.ID, &back)
		}
	}
	gone, err := s.db.DeleteThreadTree(ctx, created.ID, nil)
	if err != nil {
		log.Printf("thread %s: not taken back: %s", created.ID, errkind.Of(err))
		return
	}
	if ev := (protocol.WorkspaceEvent{WorkspaceID: created.WorkspaceID, Type: "thread.deleted", ThreadID: created.ID}); s.realtimeHub != nil && ev.ScopeToThread(created) {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
	s.cleanupOrphanDriveBlobs(ctx, gone.DriveBlobKeys)
}
