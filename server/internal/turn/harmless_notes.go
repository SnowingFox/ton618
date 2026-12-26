package turn

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A person's own message takes along what waits for the thread (takeNotes). Harmless notes leave it their own message, with
// the sign-in it was sent with (TON-541). Any other note weakens the cause of the turn that reads it, and where a route or
// a Git host needs a confirmed person it stays behind until that person takes it in themselves ("Read now").
//
// The cause is a fact about one turn. Known limit: text that an earlier turn has read is still in the conversation, and a
// later turn of the same person counts as theirs again. An editor's message and a pull request's comments are no different.
// Whoever needs more than that has to look at the thread itself. Nor is it known who chose the name of a thread that had
// an editor or another owner once and has none any more.

// harmlessTexts are the reminders without a word of anybody else in them. A new one isn't harmless until it is listed here.
// The reminder about idle steps of a flow is not: whoever edits the flow writes the notes and the keys of its steps.
var harmlessTexts = map[protocol.ServerText]bool{
	protocol.ServerTextBudget: true,
}

// harmless reports whether a turn of cause is still what it was after it has read the note.
func harmless(n db.NoteFacts, cause protocol.Cause) bool {
	return harmlessTexts[n.ServerText] || !n.ForOwner && n.NoOthers && n.Cause.Backs(cause)
}

// crewNoteText is a crew update as a note has it: without branches. Whoever works in the same folder can choose their names,
// without any right in the thread (gitwatch writes what is checked out there). The page has them from the source.
func crewNoteText(source *protocol.MessageSource) string {
	evs := crewWakeEvents(source)
	for i := range evs {
		evs[i].Branch = ""
	}
	return formatCrewWakeMessage(evs)
}

// markNames is source as it is stored with a note of this text that person caused. The server puts names into the text of a
// message between threads and of a crew update, and whoever can write in a thread can choose its name.
func (c *Coordinator) markNames(ctx context.Context, text string, source *protocol.MessageSource, person string, atts []protocol.TurnAttachment) *protocol.MessageSource {
	if source == nil {
		return nil
	}
	marked := *source
	marked.NoOthers = len(atts) == 0 && c.noOthersNames(ctx, text, source, strings.TrimSpace(person)) // a mention has the name of what it is about
	return &marked
}

func (c *Coordinator) noOthersNames(ctx context.Context, text string, source *protocol.MessageSource, person string) bool {
	switch source.Kind {
	case protocol.MessageSourceThread:
		return c.onlyWritableBy(ctx, source.ThreadID, person)
	case protocol.MessageSourceCrewUpdate:
		if text != crewNoteText(source) {
			return false
		}
		for _, ev := range crewWakeEvents(source) {
			if crewStackNote(ev) != "" || !c.onlyWritableBy(ctx, ev.ThreadID, person) { // the note names branches of other threads
				return false
			}
		}
		return len(source.Items) > 0
	}
	return false
}

// onlyWritableBy reports whether nobody but person can write in the thread, or has its captain do it. In work for a chat
// the people there have their say too, and a side thread belongs to whoever can write in its parent.
func (c *Coordinator) onlyWritableBy(ctx context.Context, threadID, person string) bool {
	for range 2 { // the thread, and its captain
		th, err := c.store.GetThread(ctx, threadID)
		if err != nil || person == "" || th.CreatedByUserID != person || len(th.EditorUserIDs) > 0 || th.IntegrationBotID != "" || th.OriginThreadID != "" || th.ParentThreadID != "" {
			return false
		}
		if threadID = strings.TrimSpace(th.CaptainID); threadID == "" {
			break
		}
	}
	return threadID == "" // not with a captain that has one itself
}

// HostNeedsPerson reports whether a Git host of the thread's project serves only what a person is confirmed to have caused
// (githost.Capabilities.NeedsPerson). When it can't be found out, the answer is yes.
type HostNeedsPerson func(ctx context.Context, thread protocol.Thread) bool

// SetHostNeedsPerson is SetRouteNeedsPerson for Git hosts. It decides only what comes along with a person's own message:
// the host itself refuses a turn that it doesn't serve.
func (c *Coordinator) SetHostNeedsPerson(fn HostNeedsPerson) {
	c.cfgMu.Lock()
	c.hostNeedsPersonFn = fn
	c.cfgMu.Unlock()
}

func (c *Coordinator) hostNeedsPerson(ctx context.Context, thread protocol.Thread) bool {
	c.cfgMu.RLock()
	fn := c.hostNeedsPersonFn
	c.cfgMu.RUnlock()
	return fn != nil && fn(ctx, thread)
}

// StaysBehind reports what a message that userID writes in the thread now, with this cause, would leave behind. nil: it
// takes everything along.
func (c *Coordinator) StaysBehind(ctx context.Context, thread protocol.Thread, userID string, cause protocol.Cause) func(db.NoteFacts) bool {
	if !c.routeNeedsPerson(ctx, thread, StartTurnInput{UserID: userID}) && !c.hostNeedsPerson(ctx, thread) {
		return nil
	}
	return notHarmlessFor(cause)
}

func notHarmlessFor(cause protocol.Cause) func(db.NoteFacts) bool {
	return func(n db.NoteFacts) bool { return !harmless(n, cause) }
}

// offered is what the page offers to read now (api.waitsForReader), where stays is what their other messages leave behind.
func offered(stays func(db.NoteFacts) bool) func(db.NoteFacts) bool {
	return func(n db.NoteFacts) bool { return !n.Due && (n.ForOwner || stays != nil && stays(n)) }
}

// showWaiting has open pages read the thread again when a note may stay behind there: they show what does.
func (c *Coordinator) showWaiting(ctx context.Context, thread protocol.Thread, userID string) {
	if c.StaysBehind(ctx, thread, userID, protocol.Cause{}) != nil {
		c.broadcastThreadSnapshot(ctx, thread.ID)
	}
}

// refusesReadNow: "Read now" gets a turn of its own, because a running one has already taken its notes.
func (c *Coordinator) refusesReadNow(threadID string, intent protocol.TurnIntent) bool {
	if intent != protocol.TurnIntentReadWaiting {
		return false
	}
	c.mu.RLock()
	m := c.active[threadID]
	c.mu.RUnlock()
	return m != nil || c.peerOwnsTurn(threadID)
}
