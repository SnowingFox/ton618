package automations

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// ContinueMessage is what the agent of a cut turn is told.
const ContinueMessage = `The ton618 server was restarted while you were working, so your last turn was cut off. Go on with it.

- First check what is already done. A command may have been cut in the middle: look at its state before you run it again.
- Don't repeat anything that changes something outside (a deploy, a merge, a push, a message, a migration) without looking whether it already happened.
- What you wrote or were asked in the last moments may be missing here. If you were waiting for an answer, ask again.
- If everything was already finished, say so in one line and stop.`

const unseenIntro = "You may not have seen the message that started that turn. It was:\n\n"

// Cut threads go on a few at a time, so a restart does not start every agent at once.
const (
	continuesAtOnce = 2
	continueGap     = 5 * time.Second
)

// continuePace lets continuesAtOnce through every continueGap.
type continuePace struct {
	since time.Time
	taken int
}

func (p *continuePace) take(now time.Time) bool {
	if d := now.Sub(p.since); d < 0 || d >= continueGap {
		p.since, p.taken = now, 0
	}
	if p.taken >= continuesAtOnce {
		return false
	}
	p.taken++
	return true
}

// deliverContinue lets the thread of a cut turn go on, or drops the wake-up with the reason. While the
// thread can't go on yet (its device is away, others go first) it stays.
func (s *Service) deliverContinue(ctx context.Context, w db.WakeupRow) {
	drop := func(reason string) {
		_ = s.db.SetWakeupResult(ctx, w.ID, "", reason)
		s.wakeupChanged(ctx, w)
	}
	th, cut, reason := s.cutThread(ctx, w)
	if reason != "" {
		drop(reason)
		return
	}
	if s.hooks.CheckContinue == nil || s.hooks.SendContinue == nil {
		drop("the runner is not available")
		return
	}
	if s.hooks.CheckWakeup != nil {
		if err := s.hooks.CheckWakeup(ctx, w, th); err != nil {
			drop(err.Error())
			return
		}
	}
	ready, err := s.hooks.CheckContinue(ctx, th, cut)
	if err != nil {
		drop(err.Error())
		return
	}
	if !ready || !s.pace.take(s.now()) {
		// Whole steps, so threads that wait together keep their order.
		at, _ := time.Parse(time.RFC3339Nano, w.FireAt)
		_ = s.db.PostponeWakeup(ctx, w.ID, at.Add(continueGap*(max(s.now().Sub(at), 0)/continueGap+1)))
		return
	}
	message, attachments := s.continueWith(ctx, cut)
	res, err := s.hooks.SendContinue(ctx, th, turn.StartTurnInput{
		Message: message, Attachments: attachments, UserID: w.CreatedByUserID, AutoWake: true,
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceRestart, WakeupID: w.ID},
	})
	if err != nil {
		drop(SendFailureReason(err))
		return
	}
	if res.Queued == nil { // else its turn links it after the hold
		_ = s.db.SetWakeupResult(ctx, w.ID, sentTurnID(res), "")
	}
	s.wakeupChanged(ctx, w)
}

// cutThread loads the thread and its cut turn, or says why it does not go on by itself (any more).
func (s *Service) cutThread(ctx context.Context, w db.WakeupRow) (th protocol.Thread, cut protocol.TurnRecord, reason string) {
	th, err := s.db.GetThread(ctx, w.ThreadID)
	if err != nil {
		return th, cut, "The thread is gone"
	}
	cut, err = s.db.GetTurn(ctx, db.CutTurnID(w.ID))
	active, _ := time.Parse(time.RFC3339Nano, th.LastActivityAt)
	switch {
	case err != nil || th.LastTurnID != cut.ID:
		return th, cut, "Someone has written since"
	case cut.Status != protocol.TurnStatusCancelled || cut.ErrorCode != turn.ServerRestartedCode:
		return th, cut, "The turn ended by itself"
	case th.Archived:
		return th, cut, "The thread is archived"
	case s.now().Sub(active) > db.ContinueWithin:
		return th, cut, "The restart is too long ago"
	}
	waiting, err := s.db.ListThreadQueuedMessages(ctx, th.ID)
	if err != nil || slices.ContainsFunc(waiting, func(q protocol.QueuedMessage) bool { return q.StartError == "" }) {
		return th, cut, "Messages wait to be sent"
	}
	return th, cut, ""
}

// continueWith is the message for the agent. When it never got going in the cut turn, the message that
// turn began with comes along.
func (s *Service) continueWith(ctx context.Context, cut protocol.TurnRecord) (string, []protocol.TurnAttachment) {
	if going, err := s.db.TurnGotGoing(ctx, cut.ThreadID, cut.ID); err == nil && going {
		return continueHeader + "\n" + ContinueMessage, nil
	}
	if strings.HasPrefix(cut.UserMessage, continueHeader) {
		return cut.UserMessage, cut.Attachments // cut again before it began: it holds all that
	}
	return continueHeader + "\n" + ContinueMessage + "\n\n" + unseenIntro + cut.UserMessage, cut.Attachments
}

// continueHeader marks the message for the app and for other agents, like the other wake headers.
const continueHeader = "[server restart]"
