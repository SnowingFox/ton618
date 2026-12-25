package turn

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The owner's captain chat shows what the captain writes for the owner, not its talk with crew (TON-357).
// Only the server knows whether a crew message is news for the owner, so it says so on the message.

// crewStatusCancelled: somebody stopped the crew's turn.
const crewStatusCancelled = "cancelled"

// The captain reads these at the end of a message, so it knows what its owner sees of the turn.
const (
	OwnReminderNote  = "[ton618: you set this reminder yourself, so your owner doesn't see this turn. If it is for them, run `ton threads for-owner` first.]"
	crewBatchEndNote = "No crew of yours is working any more. Your owner sees your last message in this turn, but not your earlier answers to crew at work: sum up what they did. `[no-reply]` only if you did so after a job was reported done, or if you start more crew now."
	CrewDoneNote     = "[ton618: this job is done. Your owner sees your last message in this turn.]"
)

// CrewAtWorkStore is the optional Store extension (satisfied by *db.DB) that knows which crew work.
type CrewAtWorkStore interface {
	CrewAtWork(ctx context.Context, botID string) ([]db.CrewAtWork, error)
}

// workingCrew are the crew threads that run a turn and report to botID, all of them but those that another person
// set to work: their end wakes nobody (TON-499). known is false when that can't be read.
func (c *Coordinator) workingCrew(ctx context.Context, botID string) (ids []string, known bool) {
	store, ok := c.store.(CrewAtWorkStore)
	if !ok {
		return nil, false
	}
	bot, err := c.store.GetThread(ctx, botID)
	var crew []db.CrewAtWork
	if err == nil {
		crew, err = store.CrewAtWork(ctx, botID)
	}
	// This server doesn't see the turns of the one that replaces it. Else a crash leaves the status behind.
	replaced := c.crewWakeForwardSet()
	for _, w := range crew {
		if err != nil {
			break
		}
		if !replaced && !c.IsTurnActive(w.ThreadID) {
			continue
		}
		var wakes bool
		if _, wakes, err = c.WakeActsFor(ctx, bot, w.ActsFor); wakes {
			ids = append(ids, w.ThreadID)
		}
	}
	if err != nil {
		log.Printf("thread %s: its crew can't be read: %s", botID, errkind.Of(err))
		return nil, false
	}
	return ids, true
}

// noCrewWorks lets the end of a batch past the cap on wakes without a person.
func (c *Coordinator) noCrewWorks(botID string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	working, known := c.workingCrew(ctx, botID)
	return known && len(working) == 0
}

// reportCrewWake says on a crew update whether it is news for the owner, and in its text when no crew works
// any more. A turn that somebody stopped is news only then: else it is settled and left out.
func (c *Coordinator) reportCrewWake(ctx context.Context, botID string, source *protocol.MessageSource) (*protocol.MessageSource, string) {
	bot, err := c.store.GetThread(ctx, botID)
	if err != nil {
		return source, formatCrewWakeMessage(crewWakeEvents(source))
	}
	working, known := c.workingCrew(ctx, botID)
	out := *source
	if known && len(working) > 0 {
		var stopped protocol.MessageSource
		out.Items = nil
		for _, item := range source.Items {
			if item.Status == crewStatusCancelled {
				stopped.Items = append(stopped.Items, item)
			} else {
				out.Items = append(out.Items, item)
			}
		}
		c.settleCrewUpdates(storedUpdateIDs(&stopped))
	}
	message := formatCrewWakeMessage(crewWakeEvents(&out))
	if known {
		out.Report = crewReport(out.Items, working)
		if len(working) == 0 && out.Report == protocol.CrewReportDone && bot.IsCaptain {
			message += "\n" + crewBatchEndNote
		}
	}
	return &out, message
}

// crewReport: a crew that stopped because it failed is news, and so is the end of a batch. Where a crew asks
// for something it stays open, and the chat shows it. The rest is routine.
func crewReport(items []protocol.MessageSourceItem, working []string) protocol.CrewReport {
	report := protocol.CrewReportRoutine
	if len(working) == 0 {
		report = protocol.CrewReportDone
	}
	for _, item := range items {
		switch item.Status {
		case "completed", crewStatusCancelled:
		case "failed":
			if !slices.Contains(working, item.ThreadID) {
				return protocol.CrewReportDone
			}
		default:
			report = ""
		}
	}
	return report
}

// queuedReport is the mark of messages that become one turn: done when one of them is, routine when all are.
func queuedReport(run []protocol.QueuedMessage) protocol.CrewReport {
	report := protocol.CrewReportRoutine
	for _, q := range run {
		switch {
		case q.Source == nil || q.Source.Report == "":
			report = ""
		case q.Source.Report == protocol.CrewReportDone:
			return protocol.CrewReportDone
		}
	}
	return report
}
