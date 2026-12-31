package turn

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// RouteNeedsPerson is a property of a model route: it serves a turn only when the person that the turn acts for (userID)
// is confirmed to have caused it (TurnRecord.CausedBy, TON-499). It is asked before each turn starts, so it must be quick.
type RouteNeedsPerson func(ctx context.Context, workspaceID, userID, routeID, modelKey string) bool

// SetRouteNeedsPerson says which routes do. While it isn't set none does, and the rest of this file changes nothing.
//   - What has another cause, or none that is known, starts no turn on such a route. It is kept until the person takes it
//     in with "Read now". Their other messages take only what is harmless along (harmless_notes.go).
//   - Nor does it join a running turn there. It waits behind the turn, and then the first rule holds.
//   - News of a pull request is not kept as a message, because it goes stale. It stays untold until the thread is on
//     another route.
func (c *Coordinator) SetRouteNeedsPerson(fn RouteNeedsPerson) {
	c.cfgMu.Lock()
	c.needsPersonFn = fn
	c.cfgMu.Unlock()
}

// ErrNeedsPerson: the route refuses the cause of a turn, and what should start it can't wait (canWaitUnread).
var ErrNeedsPerson = errors.New("this model runs only what a person started themselves, and nobody is confirmed to have started this")

// UnconfirmedNote is the last line of what waited for that reason.
const UnconfirmedNote = "[ton618: it is not known which person set this off, and the model of this thread needs that. So it started no turn and waited for this one.]"

func (c *Coordinator) needsPersonSet() bool {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.needsPersonFn != nil
}

// routeNeedsPerson asks about the route that a turn of input would run on.
func (c *Coordinator) routeNeedsPerson(ctx context.Context, thread protocol.Thread, input StartTurnInput) bool {
	c.cfgMu.RLock()
	fn := c.needsPersonFn
	c.cfgMu.RUnlock()
	return fn != nil && fn(ctx, thread.WorkspaceID, TurnActingUser(thread, input.UserID),
		firstNonEmptyString(input.RouteID, thread.RouteID), firstNonEmptyString(input.ModelKey, thread.ModelKey))
}

// canWaitUnread: a later turn can read input as one message among others.
// A first brief can wait for a person to read it. A later tell --issue
// (an automatic wake) must start a separate turn, like a plan or command.
func canWaitUnread(input StartTurnInput) bool {
	dispatch := input.AutoWake && isCaptainDispatch(input.Source)
	return !isPlanInput(input) && !dispatch && !harness.IsSlashCommand(input.Message)
}

// waitForPerson keeps input that its route refused.
func (c *Coordinator) waitForPerson(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	ns, ok := c.store.(NoteStore)
	if !ok || !canWaitUnread(input) {
		return SendResult{}, ErrNeedsPerson
	}
	input = input.withoutTokens()
	if slices.ContainsFunc(input.Attachments, needsHydration) {
		return SendResult{}, ErrWaitsWithoutFiles
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return SendResult{}, err
	}
	q, err := ns.PutNote(ctx, db.Note{ThreadID: thread.ID, WorkspaceID: thread.WorkspaceID, UserID: firstNonEmptyString(input.UserID, waitsFor(thread)), CausedBy: input.CausedBy, CausedVia: input.CausedVia, CausedDirectly: input.CausedDirectly,
		Message: input.Message + "\n" + UnconfirmedNote, Attachments: c.withTypedMentions(ctx, thread, input.UserID, input.Message, input.Attachments), Source: sendSource(ctx, input)})
	if err != nil {
		return SendResult{}, err
	}
	q.Waits = protocol.QueuedWaitsNextTurn
	c.showWaiting(ctx, thread, input.UserID)
	return SendResult{Queued: &q}, nil
}

// NotStartedNote is the last line of a job from the captain that could not start a turn.
const NotStartedNote = "[ton618: this could not start a turn of its own, so it waited for this one.]"

// putAside keeps what is in the queue as notes for a later turn. why is their last line.
func (c *Coordinator) putAside(ctx context.Context, thread protocol.Thread, run []protocol.QueuedMessage, why string) error {
	ns, ok := c.store.(NoteStore)
	if !ok {
		return ErrQueueUnavailable
	}
	if err := ns.PutAside(ctx, thread.ID, asWaited(run, why), firstNonEmptyString(run[0].SenderUserID, waitsFor(thread)), false); err != nil {
		return err
	}
	c.showWaiting(ctx, thread, run[0].SenderUserID)
	return nil
}

// writtenByPerson: the turn is a message that the person it acts for wrote, here, in a chat or on an issue. Any other
// turn started by itself.
func (m *managedTurn) writtenByPerson(input StartTurnInput) bool {
	if input.AutoWake || m.causedBy == "" || m.causedBy != m.actingUser {
		return false
	}
	return input.Source == nil || input.Source.Kind == protocol.MessageSourceConnector || input.Source.Kind == protocol.MessageSourceIssueComment
}

// causeJoins reports whether input that causedBy is confirmed to have caused ("" = not known) may join m.
func (m *managedTurn) causeJoins(causedBy string) bool {
	return m == nil || !m.needsPerson || m.causedBy == strings.TrimSpace(causedBy)
}

// checkTurnJoin is checkTurnInput for input that becomes part of threadID's live turn. It is refused like the input of
// another person, so it waits behind the turn.
func (c *Coordinator) checkTurnJoin(threadID, sender, causedBy string) error {
	if err := c.checkTurnInput(threadID, sender); err != nil {
		return err
	}
	c.mu.RLock()
	m := c.active[threadID]
	c.mu.RUnlock()
	if !m.causeJoins(causedBy) {
		return ErrTurnOwnerOnly
	}
	return nil
}

// mayPass: the running turn acts for the sender, and what waits could not join it. That needs a turn of its own anyway,
// so the sender can go on adding to this one. A person also passes a job that their captain sent, with what no person
// wrote after it: "stop" must not wait for the end of the turn (TON-638).
func (c *Coordinator) mayPass(threadID string, input StartTurnInput, waiting []protocol.QueuedMessage) bool {
	sender := strings.TrimSpace(input.UserID)
	if job := slices.IndexFunc(waiting, func(q protocol.QueuedMessage) bool { return isCaptainDispatch(q.Source) }); job >= 0 && personWrote(input) {
		behind := slices.DeleteFunc(slices.Clone(waiting[job:]), func(q protocol.QueuedMessage) bool {
			return !q.Source.FromPerson() && !(q.Source.Kind == protocol.MessageSourceIssueComment && strings.EqualFold(q.Source.AuthorKind, string(protocol.IssueActorUser)))
		})
		waiting = append(slices.Clone(waiting[:job]), behind...)
	}
	c.mu.RLock()
	m := c.active[threadID]
	c.mu.RUnlock()
	return sender != "" && c.turnActsAs(threadID, sender) && !slices.ContainsFunc(waiting, func(q protocol.QueuedMessage) bool {
		return (q.SenderUserID == sender || q.SenderUserID == "") && m.causeJoins(q.CausedBy)
	})
}

// personWrote: a person wrote input, here, in a chat or on an issue.
func personWrote(input StartTurnInput) bool {
	return !input.AutoWake && (input.Source.FromPerson() || input.Source.Kind == protocol.MessageSourceIssueComment)
}
