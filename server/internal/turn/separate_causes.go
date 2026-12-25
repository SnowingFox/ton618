package turn

import (
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A turn stores who is confirmed to have caused it, and its token says so (TON-499). Whoever serves only what a person
// caused themselves has to know that this stays true while the turn runs, but by default news that nobody is known to
// have caused joins a running turn, as it always did. A server that needs it turns SetSeparateCauses on.

// SetSeparateCauses: into a turn that a person is confirmed to have caused goes only what the same person is confirmed
// to have caused. Everything else waits and gets a turn of its own. Off by default. What waits for the owner's next
// turn (WakeActsFor) or needs no reply is still read with it: it could start none.
func (c *Coordinator) SetSeparateCauses(on bool) { c.separateCauses.Store(on) }

// causeJoins reports whether input that causedBy is confirmed to have caused ("" = not known) may join m.
func (c *Coordinator) causeJoins(m *managedTurn, causedBy string) bool {
	return m == nil || m.causedBy == "" || m.causedBy == strings.TrimSpace(causedBy) || !c.separateCauses.Load()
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
	if !c.causeJoins(m, causedBy) {
		return ErrTurnOwnerOnly
	}
	return nil
}

// mayPass: the running turn acts for the sender, and what waits could not join it. That needs a turn of its own anyway,
// so the sender can go on adding to this one.
func (c *Coordinator) mayPass(threadID, sender string, waiting []protocol.QueuedMessage) bool {
	sender = strings.TrimSpace(sender)
	c.mu.RLock()
	m := c.active[threadID]
	c.mu.RUnlock()
	return sender != "" && c.turnActsAs(threadID, sender) && !slices.ContainsFunc(waiting, func(q protocol.QueuedMessage) bool {
		return (q.SenderUserID == sender || q.SenderUserID == "") && c.causeJoins(m, q.CausedBy)
	})
}
