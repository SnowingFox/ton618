package turn

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Who a wake acts for, and so who pays for it (TON-499). A person who writes to a captain acts for themselves. A
// wake follows from the work of an agent or of the server. Its captain works for its owner, so it runs on the
// owner's account, but only when the owner set it off. What somebody else set off waits in thread_notes and is
// read with the next turn of the owner: it never starts a turn, on nobody's account.

// WaitedNote is the last line of what waited for that reason.
const WaitedNote = "[ton618: another person set this off, not your owner. So it started no turn and waited for this one.]"

// ErrWaitsWithoutFiles: a file of another person that can't be loaded would fail the owner's turn.
var ErrWaitsWithoutFiles = errors.New("the captain reads this later, with a turn of its owner, and such a message carries no files: send it again without them")

// WakeActsFor decides about a wake of thread that causedBy set off ("" = nobody, the clock for example). userID is
// who the turn acts for ("" = as without a sender: the thread's owner). starts is false when no turn may start.
//   - A captain: only its owner's wakes start.
//   - A workstream belongs to all its members, and each uses it on their own account.
//   - A chat's thread: whoever wrote in it does so on their own account (TON-134), and so does the owner.
//
// Any other thread acts for whoever sends to it.
func (c *Coordinator) WakeActsFor(ctx context.Context, thread protocol.Thread, causedBy string) (userID string, starts bool, err error) {
	causedBy, owner := strings.TrimSpace(causedBy), strings.TrimSpace(thread.CreatedByUserID)
	switch {
	case causedBy == "":
		return "", true, nil
	case protocol.IsWorkstream(thread):
		if protocol.IsWorkstreamMember(thread, causedBy) {
			return causedBy, true, nil
		}
		return "", false, nil
	case thread.IsCaptain:
		return "", owner == "" || causedBy == owner, nil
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

// TurnCause is the person behind a turn of a crew thread: whoever it acted for. A message that one crew sends to
// another keeps its person, so this holds for a chain of them too.
func (c *Coordinator) TurnCause(ctx context.Context, crew protocol.Thread, turnID string) (string, error) {
	rec, err := c.store.GetTurn(ctx, turnID)
	if err != nil {
		return "", err
	}
	return TurnActingUser(crew, rec.UserID), nil
}

// Wake sends input to a captain because of something that causedBy set off, or lets it wait (WakeActsFor).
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
// (steers a live turn, else starts one) and counts it toward the auto-wake cap. causedBy: see Wake.
func (c *Coordinator) AutoWakeCaptain(ctx context.Context, captainID, message string, source *protocol.MessageSource, causedBy string) error {
	res, err := c.Wake(ctx, captainID, StartTurnInput{Message: message, AutoWake: true, Source: source}, causedBy)
	if err != nil || res.Queued == nil || res.Queued.Waits == "" {
		c.crewWaker.count(captainID)
	}
	return err
}

// waitForOwner stores input for the next turn of the thread's owner. crewID: it is an update about that crew thread,
// and the newest one says it all.
func (c *Coordinator) waitForOwner(ctx context.Context, thread protocol.Thread, input StartTurnInput, causedBy, crewID string) (SendResult, error) {
	ns, ok := c.store.(NoteStore)
	if !ok {
		return SendResult{}, ErrQueueUnavailable
	}
	if strings.TrimSpace(input.Message) == "" {
		return SendResult{}, ErrMessageRequired
	}
	if slices.ContainsFunc(input.Attachments, needsHydration) {
		return SendResult{}, ErrWaitsWithoutFiles
	}
	reader := ""
	if thread.IsCaptain && !protocol.IsWorkstream(thread) {
		reader = thread.CreatedByUserID
	}
	q, err := ns.PutNote(ctx, db.Note{ThreadID: thread.ID, WorkspaceID: thread.WorkspaceID, UserID: reader, Message: input.Message + "\n" + WaitedNote,
		// What it mentions is looked up with the access of the person behind it: the sender gets the answer to see.
		Attachments: c.withTypedMentions(ctx, thread, causedBy, input.Message, input.Attachments), Source: sendSource(ctx, input), CrewThreadID: crewID})
	if err != nil {
		return SendResult{}, err
	}
	q.SenderUserID, q.Waits = causedBy, protocol.QueuedWaitsNextTurn
	return SendResult{Queued: &q}, nil
}

// crewWakePart are the updates of a batch that act for the same person.
type crewWakePart struct {
	source *protocol.MessageSource
	userID string
	starts bool
}

// crewWakeParts splits the updates of a batch by who they act for, those that only wait first: a turn that the
// others start then takes them along.
func (c *Coordinator) crewWakeParts(ctx context.Context, bot protocol.Thread, source *protocol.MessageSource) ([]crewWakePart, error) {
	if source == nil || len(source.Items) == 0 {
		return []crewWakePart{{source: source, starts: true}}, nil
	}
	var parts []crewWakePart
	for _, item := range source.Items {
		cause, err := c.crewItemCause(ctx, item)
		userID, starts := "", false // the turn is gone: nobody is known to have set it off
		if err == nil {
			userID, starts, err = c.WakeActsFor(ctx, bot, cause)
		} else if errors.Is(err, db.ErrNotFound) || errors.Is(err, ErrTurnNotFound) {
			err = nil
		}
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(parts, func(p crewWakePart) bool { return p.starts == starts && p.userID == userID })
		if i < 0 {
			part := *source
			part.Items = nil
			i = len(parts)
			parts = append(parts, crewWakePart{source: &part, userID: userID, starts: starts})
		}
		parts[i].source.Items = append(parts[i].source.Items, item)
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
// an update names no turn for a question or an approval: then it is the thread's last one.
func (c *Coordinator) crewItemCause(ctx context.Context, item protocol.MessageSourceItem) (string, error) {
	crew, err := c.store.GetThread(ctx, item.ThreadID)
	if err != nil {
		return "", err
	}
	return c.TurnCause(ctx, crew, firstNonEmptyString(item.UpdateID, item.TurnID, crew.LastTurnID))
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
