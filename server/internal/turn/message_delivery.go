package turn

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A message is read once the agent's own session holds it, not when it was sent (TON-635). When a turn ends before that, its
// message goes back to the composer of whoever wrote it (TakeBack), or the thread's next turn takes it along (neverRead). What
// other agents and chats send into a turn that starts or runs is stored as a note of that turn, which frees it when it ends.

// deliveryStore is the optional Store extension (satisfied by *db.DB) that knows which messages an agent has.
type deliveryStore interface {
	MarkDelivered(ctx context.Context, sessionID string, turnIDs []string) error
	NeverReadTurns(ctx context.Context, threadID string, before int, kinds []string, limit int) ([]protocol.TurnRecord, error)
	WithdrawTurn(ctx context.Context, threadID, turnID, userID string) (bool, error)
}

const (
	// maxTakenAlong is how many messages that nobody read one turn takes along, the newest ones. The others wait for the turn
	// after it, as they do when the text gets longer than maxAlongRunes. The newest one always goes.
	maxTakenAlong = 20
	maxAlongRunes = 200_000
)

// reading is what is known about how far the agent of a turn has read.
type reading struct {
	mu       sync.Mutex
	taken    bool     // the agent has the prompt
	session  string   // the agent's session
	turns    []string // earlier turns whose messages are in the prompt
	notes    []string // notes in the prompt
	claimed  bool     // notes name this turn
	whenRead []func()
	stored   chan struct{} // closed once the first try to store it is over
}

func (r *reading) has() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.taken
}

// earlier are the turns whose messages the agent has read with that of its own.
func (r *reading) earlier() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.taken {
		return nil
	}
	return slices.Clone(r.turns)
}

func (r *reading) inSession(id string) {
	r.mu.Lock()
	r.session = id
	r.mu.Unlock()
}

func (r *reading) add(turns, notes []string) {
	r.mu.Lock()
	r.turns, r.notes = append(r.turns, turns...), append(r.notes, notes...)
	r.claimed = r.claimed || len(notes) > 0
	r.mu.Unlock()
}

// then runs f once the agent has the prompt.
func (r *reading) then(f func()) {
	r.mu.Lock()
	taken := r.taken
	if !taken {
		r.whenRead = append(r.whenRead, f)
	}
	r.mu.Unlock()
	if taken {
		f()
	}
}

// promptTaken: the agent has everything that is in the turn's prompt. Only the first call does something.
func (c *Coordinator) promptTaken(m *managedTurn) {
	r := &m.reading
	r.mu.Lock()
	if r.taken {
		r.mu.Unlock()
		return
	}
	r.taken, r.stored = true, make(chan struct{})
	session, turns, notes, whenRead, stored := r.session, append([]string{m.turnID}, r.turns...), r.notes, r.whenRead, r.stored
	r.mu.Unlock()
	go func() { // whoever reads the agent's output doesn't wait for the database
		defer close(stored)
		c.storeRead(m, session, turns, notes)
		for _, f := range whenRead {
			f()
		}
	}()
}

// waitStored lets the end of the turn come after what the agent has read is stored. While the database is away the end waits
// too, and keepTrying goes on.
func (r *reading) waitStored() {
	r.mu.Lock()
	stored := r.stored
	r.mu.Unlock()
	if stored != nil {
		<-stored
	}
}

func (c *Coordinator) storeRead(m *managedTurn, session string, turns, notes []string) {
	c.keepTrying(m, "that its message was read", func(ctx context.Context) error {
		if ds, ok := c.store.(deliveryStore); ok {
			if err := ds.MarkDelivered(ctx, session, turns); err != nil {
				return err
			}
		}
		if ns, ok := c.store.(NoteStore); ok && len(notes) > 0 {
			return ns.NotesRead(ctx, m.threadID, m.turnID, notes)
		}
		return nil
	})
}

// keepTrying stores something about a turn, also when the database is away for a while: the next turn would read again what
// this one has read.
func (c *Coordinator) keepTrying(m *managedTurn, what string, store func(context.Context) error) {
	try := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := store(ctx)
		if err != nil {
			log.Printf("turn %s (thread %s): %s is not stored yet: %s", m.turnID, m.threadID, what, errkind.Of(err))
		}
		return err == nil
	}
	if try() {
		return
	}
	go func() {
		for wait := time.Second; !try() && wait < 10*time.Minute; wait *= 2 {
			time.Sleep(wait)
		}
	}()
}

// agentSpoke: an agent that says or does something has read its prompt, also one that never confirms it.
func agentSpoke(ev protocol.StreamEvent) bool {
	switch ev.Type {
	case "text_delta", "thinking_delta":
		return ev.Delta != ""
	case "tool_call_started":
		return !strings.HasPrefix(ev.ToolName, "ton618_")
	case "task_started", "plan_proposed", "question_requested", "approval_requested":
		return true
	}
	return false
}

// lastingKinds are the messages that their sender believes to have been received: of another agent, of a chat, about somebody's
// work. What ton618 starts by itself on a schedule comes again, and a Stop means that it shall not run now.
var lastingKinds = []string{string(protocol.MessageSourceThread), string(protocol.MessageSourceCrewUpdate), string(protocol.MessageSourceConnector),
	string(protocol.MessageSourceIssueComment), string(protocol.MessageSourcePullRequest)}

func outlivesStop(src *protocol.MessageSource) bool {
	return src != nil && slices.Contains(lastingKinds, string(src.Kind))
}

// neverRead are the messages of earlier turns that ended before an agent read them, newest first, as far as this turn may take
// them. As with notes, that is what the person it acts for may read, and for a turn that started by itself only what has its
// cause (TON-107, TON-499).
func (c *Coordinator) neverRead(ctx context.Context, l turnLaunch) []protocol.TurnRecord {
	ds, ok := c.store.(deliveryStore)
	if !ok || harness.IsSlashCommand(l.input.Message) {
		return nil
	}
	turns, err := ds.NeverReadTurns(ctx, l.thread.ID, l.turnRecord.TurnIndex, lastingKinds, maxTakenAlong)
	if err != nil {
		log.Printf("thread %s: the messages that nobody has read can't be loaded: %s", l.thread.ID, errkind.Of(err))
		return nil
	}
	if len(turns) == 0 {
		return nil // as a rule: one look into an index
	}
	person, now := l.m.writtenByPerson(l.input), l.m.causeNow()
	confirmed := person && (l.m.needsPerson || c.hostNeedsPerson(ctx, l.thread))
	return slices.DeleteFunc(turns, func(t protocol.TurnRecord) bool {
		return harness.IsSlashCommand(t.UserMessage) || TurnActingUser(l.thread, t.UserID) != l.m.actingUser ||
			!person && strings.TrimSpace(t.CausedBy) != l.m.causedBy || confirmed && !t.Cause().Backs(now)
	})
}

// readTurns are the turns that a carried-over conversation shows. What went back to its writer was never said, and what nobody
// has read comes with takeAlong. Beside the thread there is no takeAlong, so there it stays.
func readTurns(turns []protocol.TurnRecord, reason string) []protocol.TurnRecord {
	beside := reason == carryoverReasonSideChat || reason == carryoverReasonSideThread
	return slices.DeleteFunc(slices.Clone(turns), func(t protocol.TurnRecord) bool {
		return t.Delivery == protocol.DeliveryWithdrawn || t.NeverRead() && !beside
	})
}

// takeAlong puts what nobody has read in front of the turn's message. It returns the text and what its files are.
func (c *Coordinator) takeAlong(ctx context.Context, l turnLaunch, input StartTurnInput) (text string, files []protocol.TurnAttachment) {
	var ids, texts []string
	runes := 0
	for _, t := range c.neverRead(ctx, l) {
		if n := utf8.RuneCountInString(t.UserMessage); len(ids) > 0 && runes+n > maxAlongRunes {
			break
		} else {
			runes += n
		}
		if err := c.letCauseJoin(ctx, l.m, t.Cause()); err != nil {
			continue
		}
		ids = append(ids, t.ID)
		added, err := c.addedTo(ctx, t)
		if err != nil {
			log.Printf("turn %s: the messages that were added to it can't be loaded: %s", t.ID, errkind.Of(err))
		}
		if len(added) == 0 && strings.TrimSpace(t.UserMessage) == strings.TrimSpace(input.Message) && len(t.Attachments) <= len(input.Attachments) {
			continue // the same message, sent again
		}
		text, atts := c.asSentBefore(ctx, l, t, added)
		texts, files = append(texts, text), append(atts, files...)
	}
	l.m.reading.add(ids, nil)
	if len(texts) == 0 {
		return "", nil
	}
	slices.Reverse(texts)
	return strings.Join(texts, "\n") + "\n[ton618: the new message follows. Where it says something else, it counts.]\n", files
}

// asSentBefore is the message of an earlier turn with what was added to it, as the next agent reads it.
func (c *Coordinator) asSentBefore(ctx context.Context, l turnLaunch, t protocol.TurnRecord, added []protocol.ChatBlock) (string, []protocol.TurnAttachment) {
	files, lost := c.stillThere(ctx, l, t.Attachments)
	msg, who := harness.MessageText(t.UserMessage), "the user"
	if agentWrote(t.Source) {
		msg = hiddentoken.Hide(msg)
	}
	if t.Source != nil {
		who = describeSource(t.Source)
	}
	msg = formatReplyPromptPrefix(t.ReplyTo) + msg
	for _, b := range added {
		more, gone := c.stillThere(ctx, l, b.Attachments)
		files, lost = append(files, more...), lost+gone
		msg += "\n\n" + harness.MessageText(firstNonEmptyStr(b.SteerText, b.Text))
	}
	msg = fmt.Sprintf("[ton618: sent before, %s (%s). The turn ended before you read it, so it comes now:]\n%s\n", whenSent(t), who, strings.TrimSpace(msg))
	if lost > 0 {
		msg += fmt.Sprintf("[ton618: %d of its files can't be loaded any more.]\n", lost)
	}
	return msg, files
}

func whenSent(t protocol.TurnRecord) string {
	at, err := time.Parse(time.RFC3339Nano, t.StartedAt)
	if err != nil {
		return "an earlier time"
	}
	return at.UTC().Format("2006-01-02 15:04 UTC")
}

// stillThere are the files that can be loaded for the turn's agent. One that is gone must not stop every turn after it.
func (c *Coordinator) stillThere(ctx context.Context, l turnLaunch, atts []protocol.TurnAttachment) (out []protocol.TurnAttachment, lost int) {
	for _, a := range atts {
		if strings.EqualFold(a.Kind, "file") && strings.TrimSpace(a.BlobID) != "" {
			a.Path = "" // the copy for the last agent is gone, this one gets its own
		}
		_, cleanup, err := c.hydrateAttachmentsForHarness(ctx, l.thread, l.m.actingUser, l.execTarget, []protocol.TurnAttachment{a})
		cleanup(context.WithoutCancel(ctx))
		if err != nil {
			lost++
			continue
		}
		out = append(out, a)
	}
	return out, lost
}

// holdForTurn stores a message that goes into m, so that it is not lost when the turn ends before the agent has read it.
func (c *Coordinator) holdForTurn(ctx context.Context, m *managedTurn, id, sender, text string, atts []protocol.TurnAttachment, src *protocol.MessageSource, cause protocol.Cause) (held bool, err error) {
	ns, ok := c.store.(NoteStore)
	if !ok || !outlivesStop(src) {
		return false, nil
	}
	thread, err := c.store.GetThread(ctx, m.threadID)
	if err != nil {
		return false, err
	}
	m.reading.mu.Lock()
	m.reading.claimed = true
	m.reading.mu.Unlock()
	return true, ns.PutNoteOfTurn(ctx, id, m.turnID, db.Note{ThreadID: m.threadID, WorkspaceID: thread.WorkspaceID, UserID: sender,
		CausedBy: cause.By, CausedVia: cause.Via, CausedDirectly: cause.Directly, Message: text, Attachments: atts, Source: src})
}

// letGo removes a held message that the turn did not take, or that was taken back.
func (c *Coordinator) letGo(ctx context.Context, m *managedTurn, id string) {
	if ns, ok := c.store.(NoteStore); ok {
		c.keepTrying(m, "that a message is not in it", func(ctx context.Context) error { return ns.DropNote(ctx, m.threadID, id) })
	}
}

// steersRead: the agent has taken these messages while it worked.
func (c *Coordinator) steersRead(m *managedTurn, ids ...string) {
	ns, ok := c.store.(NoteStore)
	m.reading.mu.Lock()
	claimed := m.reading.claimed
	m.reading.mu.Unlock()
	if !ok || !claimed {
		return
	}
	c.keepTrying(m, "that a message was read", func(ctx context.Context) error { return ns.NotesRead(ctx, m.threadID, m.turnID, ids) })
}

// notesUnread: the turn has ended, and what its agent never read waits for the next one, or starts one when this ended well.
// When the server stops, it starts a turn on the next server if it was to start one here.
func (c *Coordinator) notesUnread(m *managedTurn, endedWell bool) {
	ns, ok := c.store.(NoteStore)
	m.reading.mu.Lock()
	claimed := m.reading.claimed
	m.reading.mu.Unlock()
	if !ok || !claimed || m.shutdown.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ns.GiveNotesBack(ctx, m.threadID, m.turnID, endedWell); err != nil {
		log.Printf("thread %s: %s", m.threadID, errkind.Of(err)) // the end of the turn frees them too
	}
}

// ErrMessageRead: an agent has the message, or a newer turn takes it along, so it can't be taken back.
var ErrMessageRead = fmt.Errorf("the agent already has this message")

// TakeBack gives the message of the thread's last turn back to whoever wrote it, when the turn ended before an agent read it.
// It succeeds once: two open pages must not both have it.
func (c *Coordinator) TakeBack(ctx context.Context, threadID, turnID, userID string) (protocol.RewindTurnResult, error) {
	ds, ok := c.store.(deliveryStore)
	if !ok {
		return protocol.RewindTurnResult{}, ErrMessageRead
	}
	t, err := c.store.GetTurn(ctx, turnID)
	if err != nil {
		return protocol.RewindTurnResult{}, err
	}
	if t.ThreadID != threadID {
		return protocol.RewindTurnResult{}, ErrTurnNotFound
	}
	if t.Source != nil {
		return protocol.RewindTurnResult{}, ErrMessageRead
	}
	added, err := c.addedTo(ctx, t)
	if err != nil {
		return protocol.RewindTurnResult{}, err
	}
	if back, err := ds.WithdrawTurn(ctx, threadID, turnID, userID); err != nil {
		return protocol.RewindTurnResult{}, err
	} else if !back {
		return protocol.RewindTurnResult{}, ErrMessageRead
	}
	out := protocol.RewindTurnResult{ThreadID: threadID, TurnID: turnID, UserMessage: t.UserMessage, Attachments: RewoundAttachments(t.Attachments),
		PlanMode: t.PlanMode, Intent: t.Intent, ReplyTo: cloneTurnReplyRef(t.ReplyTo)}
	for _, b := range added {
		if b.Source != nil {
			continue
		}
		out.UserMessage = strings.TrimRight(out.UserMessage, "\n") + "\n\n" + firstNonEmptyStr(b.SteerText, b.Text)
		out.Attachments = append(out.Attachments, RewoundAttachments(b.Attachments)...)
	}
	c.broadcastThreadSnapshot(ctx, threadID)
	return out, nil
}

// replacedByEdit: the running turn ends because its message was edited or sent again, so nobody takes the old one along.
func (c *Coordinator) replacedByEdit(ctx context.Context, threadID string) {
	ds, ok := c.store.(deliveryStore)
	if !ok {
		return
	}
	c.mu.RLock()
	m := c.active[threadID]
	c.mu.RUnlock()
	if m != nil && m.turnID != "" {
		_ = ds.MarkDelivered(ctx, "", []string{m.turnID}) // the turn is deleted right after
	}
}
