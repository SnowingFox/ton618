package turn

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// deliverCrewWakeLocal wakes a captain (or an integration thread) with a crew update on this server.
func (c *Coordinator) deliverCrewWakeLocal(botID, message string, source *protocol.MessageSource) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	bot, err := c.store.GetThread(ctx, botID)
	if err != nil {
		return
	}
	if bot.IntegrationBotID != "" && !bot.IsCaptain {
		// An integration thread: wake it while its captain auto-wakes on crew.
		if bot.Archived {
			return
		}
		cap, cErr := c.store.GetThread(ctx, bot.IntegrationBotID)
		if cErr != nil || !shouldAutoWakeBot(cap) {
			return
		}
	} else if !shouldAutoWakeBot(bot) {
		return
	}
	res, _ := c.SendOrSteer(ctx, botID, StartTurnInput{
		Message:  message,
		AutoWake: true,
		Source:   source,
	})
	if res.Queued != nil {
		c.crewWaker.refund(botID) // it did not wake the bot yet
	}
}

// refund takes back one counted wake: the cap is about turns the bot ran without a person, and this
// one is stored until a hold ends.
func (w *crewWakeCoalescer) refund(botID string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.consecutive[botID] > 0 {
		w.consecutive[botID]--
	}
	w.mu.Unlock()
}
