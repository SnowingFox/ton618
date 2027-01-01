package turn

import (
	"context"
	"log"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ArchivedQueueStore is the optional Store extension (satisfied by *db.DB) behind the queue of an archived thread.
type ArchivedQueueStore interface {
	SettleArchivedQueue(ctx context.Context, threadID string) (db.UndeliveredMessages, error)
	ArchivedThreadsWithMessages(ctx context.Context) ([]string, error)
}

// SettleArchived gives the messages that still wait in an archived thread back to their senders (db.SettleArchivedQueue), and
// says how many there were. Call it after the thread is archived. When it fails or the server stops, the queue sweeper of the
// next one does it, and nobody hears the number.
func (c *Coordinator) SettleArchived(ctx context.Context, threadID string) int {
	as, ok := c.store.(ArchivedQueueStore)
	if !ok {
		return 0
	}
	ctx = context.WithoutCancel(ctx) // it is archived, whether or not somebody waits for the answer
	left, err := as.SettleArchivedQueue(ctx, threadID)
	if err != nil {
		log.Printf("thread %s: archived, its waiting messages are settled later: %s", threadID, errkind.Of(err))
		return 0
	}
	if !left.Changed {
		return 0
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return len(left.Messages)
	}
	c.broadcastQueue(ctx, thread)
	var chats []*protocol.MessageSource
	told := map[string]bool{}
	for _, q := range left.Messages {
		switch {
		case q.Source == nil:
		case q.Source.Kind == protocol.MessageSourceConnector:
			chats = append(chats, q.Source)
		case q.Source.Kind == protocol.MessageSourceThread && !told[q.Source.ThreadID]:
			told[q.Source.ThreadID] = true
			c.broadcastThreadSnapshot(ctx, q.Source.ThreadID) // its page shows what waits for its owner
		}
	}
	if len(chats) > 0 {
		go c.notifyMessagesDropped(thread, chats, true, db.ReasonThreadArchived) // a chat app can take its time
	}
	return len(left.Messages)
}

// settleArchivedQueues does what SettleArchived could not, also for threads that were archived before it existed.
func (c *Coordinator) settleArchivedQueues(ctx context.Context) {
	as, ok := c.store.(ArchivedQueueStore)
	if !ok {
		return
	}
	ids, err := as.ArchivedThreadsWithMessages(ctx)
	if err != nil {
		log.Printf("turns: %s", errkind.Of(err))
		return
	}
	for _, id := range ids {
		c.SettleArchived(ctx, id)
	}
}
