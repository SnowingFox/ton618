package turn

import (
	"context"
	"log"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// cutCrewWait leaves a cut thread time to go on by itself, or with a timer or a message, before its captain hears of it.
	cutCrewWait = time.Minute

	crewStatusInterrupted = "interrupted"
	cutCrewSummary        = "Cut when the server stopped, and it did not go on by itself. Send it a message to go on."
)

// cutCrewStore is the optional Store extension (satisfied by *db.DB) that knows the crew turns a server stop, a crash or
// a reboot cut.
type cutCrewStore interface {
	CutCrewLeft(ctx context.Context, age time.Duration) ([]db.CutCrewTurn, error)
	CutCrewTold(ctx context.Context, turnID string) error
}

// TellCutCrew tells each captain in one message which of its crew were cut and did not go on (TON-514). From then on it
// is a crew update like any other: stored until the captain has it.
func (c *Coordinator) TellCutCrew(ctx context.Context) error { return c.tellCutCrew(ctx, cutCrewWait) }

func (c *Coordinator) tellCutCrew(ctx context.Context, wait time.Duration) error {
	cs, ok := c.store.(cutCrewStore)
	if !ok || c.crewWakeForwardSet() {
		return nil
	}
	left, err := cs.CutCrewLeft(ctx, wait)
	if err != nil {
		return err
	}
	type news struct {
		captainID string
		event     crewWakeEvent
	}
	var all []news
	for _, cut := range left {
		u, err := c.storeCrewUpdate(ctx, turnEnd{threadID: cut.ThreadID, turnID: cut.TurnID, turnIndex: cut.TurnIndex, tell: crewStatusInterrupted, summary: cutCrewSummary})
		if err == nil {
			err = cs.CutCrewTold(ctx, cut.TurnID)
		}
		if err != nil {
			log.Printf("thread %s: its captain is not told yet that it was cut: %s", cut.ThreadID, errkind.Of(err))
			continue
		}
		if u == nil {
			continue // it has no captain that wants to hear of its crew
		}
		if thread, err := c.store.GetThread(ctx, u.ThreadID); err == nil {
			all = append(all, news{u.BotID, c.aboutCrew(ctx, thread, updateEvent(*u))})
		}
	}
	for _, n := range all { // at once: what comes later would be a second message
		c.crewWaker.Enqueue(n.captainID, n.event)
	}
	return nil
}

// keepCutCrew stores what the cap on wakes holds back about cut crew as one note: it starts no turn, and the captain's
// next one reads it. rest is what may be dropped. After an error the news is still in crew_updates.
func (c *Coordinator) keepCutCrew(ctx context.Context, bot protocol.Thread, part crewWakePart) (rest *protocol.MessageSource, err error) {
	ns, ok := c.store.(NoteStore)
	if !ok || part.source == nil {
		return part.source, nil
	}
	cut, other := *part.source, *part.source
	cut.Items, other.Items = nil, nil
	for _, item := range part.source.Items {
		if item.Status == crewStatusInterrupted {
			cut.Items = append(cut.Items, item)
		} else {
			other.Items = append(other.Items, item)
		}
	}
	news, err := c.withoutDelivered(ctx, &cut)
	if err != nil || len(news.Items) == 0 {
		return &other, err
	}
	news.Report = crewReport(news.Items, []string{""}) // never the end of a batch
	_, err = ns.PutNote(ctx, db.Note{ThreadID: bot.ID, WorkspaceID: bot.WorkspaceID, UserID: waitsFor(bot), CausedBy: part.cause.By, CausedVia: part.cause.Via, Message: formatCrewWakeMessage(crewWakeEvents(news)), Source: c.markNames(ctx, news, part.cause.By, nil)})
	if err == nil {
		c.showWaiting(ctx, bot, "")
	}
	return &other, err
}
