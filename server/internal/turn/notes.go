package turn

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Routine crew updates and messages to an idle captain wait for each other, so that one turn takes them all.
// One-way messages wait for a turn that starts anyway (TON-471). Both are in the database (thread_notes) until
// an agent has them in its prompt.

const (
	// DefaultMergeWindow is how long the first one waits. The ones after it don't make it longer.
	DefaultMergeWindow = 90 * time.Second
	// MergeWindowEnv overrides it (a Go duration, 0 = off).
	MergeWindowEnv = "TON618_CAPTAIN_MERGE_WINDOW"
	maxMergeWindow = 10 * time.Minute
	// sameEvent: a crew that wrote to its captain and then ended that turn is one event.
	sameEvent = 2 * time.Minute
	// NoReplyNote is the last line of a one-way message.
	NoReplyNote = "[ton618: for your information, no reply needed.]"
)

// TellRule says when a message may wait and when it may not. A captain's preamble has a short form of it.
const TellRule = "`ton threads tell --no-reply` for what needs no action (merged, live, in review, thanks, a heads-up): it wakes nobody. One fact, one sender. " +
	"A result the other waits for, or a HOLD: a plain `tell`. `--now` only for a leak, lost work, a HOLD on something being released, or when you can't start without the answer."

// NoteStore is the optional Store extension (satisfied by *db.DB) that keeps what waits.
type NoteStore interface {
	PutNote(ctx context.Context, n db.Note) (protocol.QueuedMessage, error)
	TakeNotes(ctx context.Context, threadID, turnID, actingUser string, cause *string, choice db.NoteChoice) ([]db.TakenNote, error)
	NotesRead(ctx context.Context, threadID, turnID string) error
	GiveNotesBack(ctx context.Context, threadID, turnID string) error
	ToldLately(ctx context.Context, threadID string, crewTurns []string, within time.Duration) (bool, error)
	ThreadsWithDueNotes(ctx context.Context) ([]string, error)
	QueueDueNote(ctx context.Context, threadID string) (queued, crewUpdate bool, err error)
	NoteAgain(ctx context.Context, threadID string, ids []string) (rest []string, err error)
	PutAside(ctx context.Context, threadID string, run []protocol.QueuedMessage, userID string, forOwner bool) error
	DropOldNotes(ctx context.Context) error
}

// MergeWindow reads the window from the environment.
func MergeWindow(getenv func(string) string) time.Duration {
	raw := strings.TrimSpace(getenv(MergeWindowEnv))
	if raw == "" {
		return DefaultMergeWindow
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 || d > maxMergeWindow {
		log.Printf("%s is not a duration from 0 to %s, using %s", MergeWindowEnv, maxMergeWindow, DefaultMergeWindow)
		return DefaultMergeWindow
	}
	return d
}

// SetMergeWindow turns waiting for captains on (0 = off).
func (c *Coordinator) SetMergeWindow(d time.Duration) { c.mergeWindow.Store(int64(d)) }

func (c *Coordinator) window() time.Duration { return time.Duration(c.mergeWindow.Load()) }

// TellMode is how a thread's message to another thread is delivered.
type TellMode int

const (
	TellRoutine TellMode = iota // an idle captain gets it with what else comes in within the window
	TellNow                     // it starts a turn at once
	TellNoReply                 // it never starts a turn: a running turn takes it, else the next one reads it
)

// Tell delivers a message of an agent thread, or of the server, to a thread.
func (c *Coordinator) Tell(ctx context.Context, threadID string, input StartTurnInput, mode TellMode) (SendResult, error) {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return SendResult{}, err
	}
	if uid := strings.TrimSpace(input.UserID); protocol.IsWorkstream(thread) && uid != "" && !protocol.IsWorkstreamMember(thread, uid) {
		return SendResult{}, ErrWorkstreamNotMember
	}
	if _, starts, err := c.WakeActsFor(ctx, thread, input.UserID); err != nil {
		return SendResult{}, err
	} else if !starts {
		return c.waitForOwner(ctx, thread, input, input.UserID, "")
	}
	ns, ok := c.store.(NoteStore)
	// A file is loaded when its turn starts, and one that is gone fails the start: such a message goes alone.
	if !ok || mode == TellNow || (mode == TellRoutine && (c.window() == 0 || len(input.Attachments) > 0)) {
		return c.SendOrSteer(ctx, threadID, input)
	}
	if mode == TellRoutine && !thread.IsCaptain {
		return c.SendOrSteer(ctx, threadID, input)
	}
	if strings.TrimSpace(input.Message) == "" {
		return SendResult{}, ErrMessageRequired
	}
	if err := c.checkSenderDevice(ctx, thread, input); err != nil {
		return SendResult{}, err
	}
	input.Source = sendSource(ctx, input)
	input = input.withoutTokens()
	res, stored, err := c.steerOrNote(ctx, ns, thread, input, mode == TellRoutine)
	if err != nil || stored || res.Steer != nil {
		return res, err
	}
	return c.SendOrSteer(ctx, threadID, input)
}

// steerOrNote stores a message for later. A one-way message goes into the running turn when that takes it. A
// routine one is left to the caller (stored false) unless the thread is idle and nothing waits there.
func (c *Coordinator) steerOrNote(ctx context.Context, ns NoteStore, thread protocol.Thread, input StartTurnInput, wakes bool) (res SendResult, stored bool, err error) {
	unlock, err := lockThreadQueue(ctx, thread.ID)
	if err != nil {
		return res, false, err
	}
	defer unlock()
	idle, err := c.idleAndEmpty(ctx, thread.ID)
	if err != nil || (wakes && !idle) {
		return res, false, err
	}
	if !idle {
		res, err = c.steerActiveOnly(ctx, thread.ID, input)
		if err == nil || (!threadBusy(err) && !errors.Is(err, ErrNoActiveTurn)) {
			return res, false, err
		}
	}
	res, err = c.putNote(ctx, ns, thread, input, wakes)
	return res, err == nil, err
}

func (c *Coordinator) putNote(ctx context.Context, ns NoteStore, thread protocol.Thread, input StartTurnInput, wakes bool) (SendResult, error) {
	atts := c.withTypedMentions(ctx, thread, input.UserID, input.Message, input.Attachments)
	q, err := ns.PutNote(ctx, db.Note{ThreadID: thread.ID, WorkspaceID: thread.WorkspaceID, UserID: input.UserID, CausedBy: input.CausedBy, CausedVia: input.CausedVia, CausedDirectly: input.CausedDirectly, Message: input.Message,
		Attachments: atts, Source: c.markNames(ctx, input.Message, input.Source, input.CausedBy, atts), Wakes: wakes, Within: c.window()})
	if err != nil {
		return SendResult{}, err
	}
	if q.Waits = protocol.QueuedWaitsNextTurn; wakes {
		q.Waits = protocol.QueuedWaitsWindow
	} else {
		c.showWaiting(ctx, thread, input.UserID)
	}
	return SendResult{Queued: &q}, nil
}

// idleAndEmpty: no server runs a turn of the thread, no message waits there, and new turns are not held.
func (c *Coordinator) idleAndEmpty(ctx context.Context, threadID string) (bool, error) {
	if c.IsTurnActive(threadID) || c.peerOwnsTurn(threadID) {
		return false, nil
	}
	if wait, err := c.mustWait(ctx, threadID); err != nil || wait {
		return false, err
	}
	qs, ok := c.queueStore()
	if !ok {
		return true, nil
	}
	waiting, err := waitingMessages(ctx, qs, threadID)
	return err == nil && len(waiting) == 0, err
}

// holdCrewUpdate lets a routine crew update wait for others. held is false when it has to go out now: news for
// the owner, a failure, a question or an approval, and a captain that is at work.
func (c *Coordinator) holdCrewUpdate(ctx context.Context, botID string, source *protocol.MessageSource, part crewWakePart) (held bool, err error) {
	ns, ok := c.store.(NoteStore)
	if !ok || c.window() == 0 || source == nil || source.Report != protocol.CrewReportRoutine ||
		slices.ContainsFunc(source.Items, func(it protocol.MessageSourceItem) bool { return it.Status == "failed" }) {
		return false, nil
	}
	bot, err := c.store.GetThread(ctx, botID)
	if err != nil || !bot.IsCaptain {
		return false, err
	}
	unlock, err := lockThreadQueue(ctx, botID)
	if err != nil {
		return false, err
	}
	defer unlock()
	if idle, err := c.idleAndEmpty(ctx, botID); err != nil || !idle {
		return false, err
	}
	// The captain has heard of it from the crew itself: the update waits for that message, or for the next turn.
	told := false
	if ids := storedUpdateIDs(source); len(ids) == len(source.Items) {
		if told, err = ns.ToldLately(ctx, botID, ids, sameEvent); err != nil {
			return false, err
		}
	}
	_, err = c.putNote(ctx, ns, bot, StartTurnInput{Message: crewNoteText(source), UserID: part.userID, Source: source}.CausedAs(part.cause), !told)
	return err == nil, err
}

// queueDueNotes makes turns of what has waited long enough: the queue sweeper starts them. A turn with a crew
// update in it counts once toward the cap on wakes without a person, however many it has.
func (c *Coordinator) queueDueNotes(ctx context.Context) {
	ns, ok := c.store.(NoteStore)
	if !ok {
		return
	}
	ids, err := ns.ThreadsWithDueNotes(ctx)
	if err != nil {
		log.Printf("turns: %s", errkind.Of(err))
		return
	}
	for _, id := range ids {
		if c.IsTurnActive(id) || c.peerOwnsTurn(id) {
			continue // a turn that still starts takes them along
		}
		if _, _, err := ns.QueueDueNote(ctx, id); err != nil {
			log.Printf("thread %s: its waiting messages don't start yet: %s", id, errkind.Of(err))
		}
	}
}

// takeNotes adds what waits for the thread to a turn whose agent is about to start, each with its sender. A message that
// a person writes takes all of it along, except what stays behind there (StaysBehind) until they press "Read now". A turn
// that started by itself takes only what has its cause: the rest waits on (TON-499). A command stays alone: its text is all
// that the agent may get.
func (c *Coordinator) takeNotes(ctx context.Context, l turnLaunch, input *StartTurnInput) {
	ns, ok := c.store.(NoteStore)
	if !ok || harness.IsSlashCommand(input.Message) {
		return
	}
	var cause *string
	var choice db.NoteChoice
	now := l.m.causeNow()
	if !l.m.writtenByPerson(l.input) {
		cause = &l.m.causedBy
	} else {
		if l.m.needsPerson || c.hostNeedsPerson(ctx, l.thread) {
			choice.Stays = notHarmlessFor(now)
		}
		if l.input.Intent == protocol.TurnIntentReadWaiting {
			choice = db.NoteChoice{First: offered(choice.Stays)}
		}
	}
	notes, err := ns.TakeNotes(ctx, l.thread.ID, l.turnRecord.ID, l.m.actingUser, cause, choice)
	if err != nil {
		log.Printf("thread %s: its waiting messages can't be read: %s", l.thread.ID, errkind.Of(err))
		return
	}
	if len(notes) == 0 {
		return
	}
	l.m.tookNotes.Store(true)
	for _, q := range notes {
		if cause == nil && harmless(q.Facts(), now) {
			continue
		}
		if err := c.letCauseJoin(ctx, l.m, q.Cause()); err != nil {
			c.notesUnread(l) // a later turn reads them
			l.m.tookNotes.Store(false)
			return
		}
	}
	if cause == nil {
		c.broadcastThreadSnapshot(ctx, l.thread.ID) // what it has taken waits no more
	}
	sends := make([]pendingSend, len(notes))
	for i, q := range notes {
		sends[i] = pendingSend{steerID: q.ID, text: q.Message, attachments: q.Attachments, source: q.Source}
		l.m.rememberSteerSource(q.ID, q.Source)
	}
	foldPending(context.WithoutCancel(ctx), l.norm, l.turnRecord.ID, input, sends)
}

// notesRead: the agent has them. It is tried until it is stored, or the next turn would read them again.
func (c *Coordinator) notesRead(l turnLaunch) {
	ns, ok := c.store.(NoteStore)
	if !ok || !l.m.tookNotes.Load() {
		return
	}
	mark := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := ns.NotesRead(ctx, l.thread.ID, l.turnRecord.ID)
		if err != nil {
			log.Printf("turn %s (thread %s): the messages it has read are not marked yet: %s", l.turnRecord.ID, l.thread.ID, errkind.Of(err))
		}
		return err == nil
	}
	if mark() {
		return
	}
	go func() {
		for wait := time.Second; !mark() && wait < 10*time.Minute; wait *= 2 {
			time.Sleep(wait)
		}
	}()
}

// notesUnread: the turn ended before its agent started. When the server stops, they start a turn on the next one.
func (c *Coordinator) notesUnread(l turnLaunch) {
	ns, ok := c.store.(NoteStore)
	if !ok || !l.m.tookNotes.Load() || l.m.shutdown.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ns.GiveNotesBack(ctx, l.thread.ID, l.turnRecord.ID); err != nil {
		log.Printf("thread %s: %s", l.thread.ID, errkind.Of(err)) // the end of the turn frees them too
	}
}
