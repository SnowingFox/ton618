package turn

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// takenWakes is how many automatic wakes of a captain are used up since a person last wrote: the turns that started, and
// what waits in its queue and will count when it starts (StartTurnInput.CountsAsWake). So a waiting reminder holds its
// slot, also after a restart, and gives it back when it leaves the queue without a turn (TON-499). A message that starts
// leaves the queue and is counted under the lock taken here, so it is never seen twice or not at all.
func (c *Coordinator) takenWakes(botID string) (int, error) {
	qs, ok := c.queueStore()
	if !ok {
		return c.crewWaker.ConsecutiveCount(botID), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	unlock, err := lockThreadQueue(ctx, botID)
	if err != nil {
		return 0, err
	}
	defer unlock()
	waiting, err := waitingMessages(ctx, qs, botID)
	if err != nil {
		return 0, err
	}
	n := c.crewWaker.ConsecutiveCount(botID)
	for len(waiting) > 0 {
		run := db.QueuedRun(waiting) // it becomes one turn
		if queuedRunInput(run).CountsAsWake {
			n++
		}
		waiting = waiting[len(run):]
	}
	return n, nil
}
