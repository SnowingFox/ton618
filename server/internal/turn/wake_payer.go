package turn

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Who a wake acts for, and so who pays for it (TON-499). A person who writes to a captain acts for themselves. A
// wake follows from the work of an agent or of the server. Its captain works for its owner, so it runs on the
// owner's account, but only when the owner set it off. What somebody else set off waits in thread_notes until the
// owner writes: it never starts a turn, on nobody's account.

// WaitedNote is the last line of what waited for that reason.
const WaitedNote = db.WaitedNote

const filesLeftOutNote = "[ton618: its files are not part of this message any more.]"

// ErrWaitsWithoutFiles: a file of another person that can't be loaded would fail the owner's turn.
var ErrWaitsWithoutFiles = errors.New("this is read later, with a turn that somebody else starts, and such a message carries no files: send it again without them")

// WakeActsFor decides about a wake of thread that causedBy set off ("" = nobody, the clock for example). userID is
// who the turn acts for ("" = as without a sender). starts is false when no turn may start.
//   - A captain: only its owner's wakes start. They name the owner, or a turn that runs there for somebody else
//     would take them.
//   - A workstream belongs to all its members, and each uses it on their own account.
//   - A chat's thread: whoever wrote in it does so on their own account (TON-134), and so does the owner.
//
// Any other thread acts for whoever sends to it.
func (c *Coordinator) WakeActsFor(ctx context.Context, thread protocol.Thread, causedBy string) (userID string, starts bool, err error) {
	causedBy, owner := strings.TrimSpace(causedBy), strings.TrimSpace(thread.CreatedByUserID)
	switch {
	case causedBy == "" && thread.IsCaptain:
		return owner, true, nil
	case causedBy == "":
		return "", true, nil
	case protocol.IsWorkstream(thread):
		if protocol.IsWorkstreamMember(thread, causedBy) {
			return causedBy, true, nil
		}
		return "", false, nil
	case thread.IsCaptain && (owner == "" || causedBy == owner):
		return owner, true, nil
	case thread.IsCaptain:
		return "", false, nil
	case thread.IntegrationBotID != "" && causedBy != owner:
		turns, err := c.store.ListTurns(ctx, thread.ID)
		if err != nil {
			return "", false, err
		}
		if !slices.ContainsFunc(turns, func(t protocol.TurnRecord) bool { return strings.TrimSpace(t.UserID) == causedBy }) {
			return "", false, nil
		}
	}
	return causedBy, true, nil
}

// TurnCause is the person behind a turn of a crew thread: who is confirmed to have caused it, else whoever it acted
// for. A message that one crew sends to another keeps its person, so this holds for a chain of them too.
func (c *Coordinator) TurnCause(ctx context.Context, crew protocol.Thread, turnID string) (string, error) {
	who, _, err := c.turnCause(ctx, crew, turnID)
	return who, err
}

// turnCause is TurnCause with the confirmed cause of what follows from the turn apart.
func (c *Coordinator) turnCause(ctx context.Context, crew protocol.Thread, turnID string) (who string, confirmed protocol.Cause, err error) {
	rec, err := c.store.GetTurn(ctx, turnID)
	if err != nil {
		return "", protocol.Cause{}, err
	}
	return firstNonEmptyString(rec.CausedBy, TurnActingUser(crew, rec.UserID)), rec.Cause().Follows(), nil
}

// Wake sends input to a captain because of something that causedBy set off, or lets it wait (WakeActsFor). causedBy may
// be the server's best guess; only input.CausedBy says that it is confirmed.
func (c *Coordinator) Wake(ctx context.Context, threadID string, input StartTurnInput, causedBy string) (SendResult, error) {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return SendResult{}, err
	}
	userID, starts, err := c.WakeActsFor(ctx, thread, causedBy)
	if err != nil {
		return SendResult{}, err
	}
	if !starts {
		return c.waitForOwner(ctx, thread, input, causedBy, "")
	}
	if strings.TrimSpace(input.UserID) == "" {
		input.UserID = userID
	}
	return c.SendOrSteer(ctx, threadID, input)
}

// AutoWakeCaptain delivers a server-initiated nudge to a captain the way a crew update does
// (steers a live turn, else starts one) and counts it toward the auto-wake cap. In the queue it holds its
// slot and counts once its turn starts (takenWakes), and what waits for a person never does. causedBy: see Wake.
func (c *Coordinator) AutoWakeCaptain(ctx context.Context, captainID, message string, source *protocol.MessageSource, causedBy string) error {
	res, err := c.Wake(ctx, captainID, StartTurnInput{Message: message, AutoWake: true, CountsAsWake: true, Source: source}, causedBy)
	if err != nil || res.Queued == nil {
		c.crewWaker.count(captainID)
	}
	return err
}

// waitForOwner stores input until the thread's owner writes. crewID: it is an update about that crew thread,
// and the newest one says it all.
func (c *Coordinator) waitForOwner(ctx context.Context, thread protocol.Thread, input StartTurnInput, causedBy, crewID string) (SendResult, error) {
	ns, ok := c.store.(NoteStore)
	if !ok {
		return SendResult{}, ErrQueueUnavailable
	}
	input.Source = sendSource(ctx, input)
	input = input.withoutTokens()
	if strings.TrimSpace(input.Message) == "" {
		return SendResult{}, ErrMessageRequired
	}
	if slices.ContainsFunc(input.Attachments, needsHydration) {
		return SendResult{}, ErrWaitsWithoutFiles
	}
	q, err := ns.PutNote(ctx, db.Note{ThreadID: thread.ID, WorkspaceID: thread.WorkspaceID, UserID: waitsFor(thread), CausedBy: input.CausedBy, CausedVia: input.CausedVia, CausedDirectly: input.CausedDirectly, ForOwner: true, Message: input.Message + "\n" + WaitedNote,
		// What it mentions is looked up with the access of the person behind it: the sender gets the answer to see.
		Attachments: c.withTypedMentions(ctx, thread, causedBy, input.Message, input.Attachments), Source: sendSource(ctx, input), CrewThreadID: crewID})
	if err != nil {
		return SendResult{}, err
	}
	c.broadcastThreadSnapshot(ctx, thread.ID) // its owner's page reads what waits (protocol.WaitsForOwner)
	q.SenderUserID, q.Waits = causedBy, protocol.QueuedWaitsNextTurn
	return SendResult{Queued: &q}, nil
}

// waitsFor is the person whose turn reads what waits ("" = whoever's turn comes next).
func waitsFor(thread protocol.Thread) string {
	if thread.IsCaptain && !protocol.IsWorkstream(thread) {
		return thread.CreatedByUserID
	}
	return ""
}

// putAsideForOwner looks once more at a queued wake that is about to start: a server without this rule may have
// queued it, or scheduled it in thread_notes. One that must not start waits for the owner instead (aside). Else
// input gets the person it acts for. In a batch of several people the owner's part still starts it.
func (c *Coordinator) putAsideForOwner(ctx context.Context, thread protocol.Thread, run []protocol.QueuedMessage, input *StartTurnInput) (aside bool, err error) {
	ns, ok := c.store.(NoteStore)
	if !ok || input.Source == nil {
		return false, nil
	}
	starts := true
	switch input.Source.Kind {
	case protocol.MessageSourceThread:
		if !protocol.IsWorkstream(thread) { // there its members are checked, and nobody else's messages run
			_, starts, err = c.WakeActsFor(ctx, thread, input.UserID)
		}
	case protocol.MessageSourceCrewUpdate:
		var parts []crewWakePart
		if parts, err = c.crewWakeParts(ctx, thread, input.Source); err == nil {
			last := parts[len(parts)-1] // those that start come last
			if starts = last.starts; starts && strings.TrimSpace(input.UserID) == "" {
				input.UserID = last.userID
				if !slices.ContainsFunc(parts, func(p crewWakePart) bool { return p.cause.By != last.cause.By }) {
					cause := last.cause // of all of it, or it is not known
					for _, p := range parts {
						cause = cause.With(p.cause)
					}
					*input = input.CausedAs(cause)
				}
			}
		}
	}
	if err != nil || starts {
		return false, err
	}
	if err := ns.PutAside(ctx, thread.ID, asWaited(run, WaitedNote), waitsFor(thread), true); err != nil {
		return true, err
	}
	c.broadcastThreadSnapshot(ctx, thread.ID)
	return true, nil
}

// asWaited is run as a later turn reads it: with why it waited, and without files, which that turn could not load.
func asWaited(run []protocol.QueuedMessage, why string) []protocol.QueuedMessage {
	run = slices.Clone(run)
	for i, q := range run {
		kept := slices.DeleteFunc(slices.Clone(q.Attachments), needsHydration)
		if len(kept) < len(q.Attachments) {
			run[i].Message += "\n" + filesLeftOutNote
		}
		run[i].Attachments, run[i].Message = kept, run[i].Message+"\n"+why
	}
	return run
}

// crewWakePart are the updates of a batch that act for the same person.
type crewWakePart struct {
	source *protocol.MessageSource
	userID string
	cause  protocol.Cause // what is confirmed for all of them
	starts bool
}

// crewWakeParts splits the updates of a batch by who they act for, those that only wait first: a turn that the
// others start then takes them along.
func (c *Coordinator) crewWakeParts(ctx context.Context, bot protocol.Thread, source *protocol.MessageSource) ([]crewWakePart, error) {
	if source == nil || len(source.Items) == 0 {
		return []crewWakePart{{source: source, starts: true}}, nil
	}
	var parts []crewWakePart
	apart := c.routeNeedsPerson(ctx, bot, StartTurnInput{})
	for _, item := range source.Items {
		cause, confirmed, err := c.crewItemCause(ctx, &item)
		userID, starts := "", false // the turn is gone: nobody is known to have set it off
		if err == nil {
			userID, starts, err = c.WakeActsFor(ctx, bot, cause)
		} else if errors.Is(err, db.ErrNotFound) || errors.Is(err, ErrTurnNotFound) {
			err = nil
		}
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(parts, func(p crewWakePart) bool {
			return p.starts == starts && p.userID == userID && (!starts || p.cause.By == confirmed.By || !apart)
		})
		if i < 0 {
			part := *source
			part.Items = nil
			i = len(parts)
			parts = append(parts, crewWakePart{source: &part, userID: userID, cause: confirmed, starts: starts})
		}
		parts[i].source.Items = append(parts[i].source.Items, item)
		if parts[i].cause = parts[i].cause.With(confirmed); parts[i].cause.By != confirmed.By {
			parts[i].cause = protocol.Cause{}
		}
	}
	slices.SortStableFunc(parts, func(a, b crewWakePart) int {
		if a.starts == b.starts {
			return 0
		}
		if b.starts {
			return -1
		}
		return 1
	})
	return parts, nil
}

// crewItemCause is the person behind the crew turn that an update is about. An older server that hands over during
// an update names no turn for a question or an approval: then it is the thread's last one, and item gets it.
func (c *Coordinator) crewItemCause(ctx context.Context, item *protocol.MessageSourceItem) (who string, confirmed protocol.Cause, err error) {
	crew, err := c.store.GetThread(ctx, item.ThreadID)
	if err != nil {
		return "", protocol.Cause{}, err
	}
	if item.UpdateID == "" && item.TurnID == "" {
		item.TurnID = crew.LastTurnID
	}
	return c.turnCause(ctx, crew, firstNonEmptyString(item.UpdateID, item.TurnID))
}

// dropCrewUpdates gives up on what the cap on wakes holds back. What starts no turn anyway is no wake: it waits for
// the owner. News of cut crew waits too, for the next turn: nobody says it again. When that can't be decided now, all of
// it stays in crew_updates and is tried again.
func (c *Coordinator) dropCrewUpdates(botID string, source *protocol.MessageSource) {
	ctx, cancel := context.WithTimeout(context.Background(), crewDeliveryTimeout)
	defer cancel()
	bot, err := c.store.GetThread(ctx, botID)
	var parts []crewWakePart
	if err == nil {
		parts, err = c.crewWakeParts(ctx, bot, source)
	}
	for _, p := range parts {
		if p.starts {
			rest, noteErr := c.keepCutCrew(ctx, bot, p)
			if noteErr != nil {
				err = noteErr
			}
			c.settleCrewUpdates(storedUpdateIDs(rest))
		} else if noteErr := c.noteCrewUpdates(ctx, bot, p.source); noteErr != nil {
			err = noteErr
		}
	}
	if err != nil {
		log.Printf("thread %s: crew update not delivered yet: %s", botID, errkind.Of(err))
	}
}

// noteCrewUpdates lets updates wait that another person set off. A turn that somebody stopped is no news. What
// can't be stored now stays in crew_updates and is tried again.
func (c *Coordinator) noteCrewUpdates(ctx context.Context, bot protocol.Thread, source *protocol.MessageSource) error {
	for _, item := range source.Items {
		one := *source
		one.Items = []protocol.MessageSourceItem{item}
		if item.Status == crewStatusCancelled {
			c.settleCrewUpdates(storedUpdateIDs(&one))
			continue
		}
		one.Report = crewReport(one.Items, []string{""}) // never the end of a batch: its owner set off none of it
		_, err := c.waitForOwner(ctx, bot, StartTurnInput{Message: formatCrewWakeMessage(crewWakeEvents(&one)), Source: &one}, "", item.ThreadID)
		if err != nil && !errors.Is(err, db.ErrCrewUpdateGone) {
			return err
		}
	}
	return nil
}
