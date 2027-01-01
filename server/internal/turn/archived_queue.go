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

// ArchivedQueueStore is the optional Store extension (satisfied by *db.DB) behind the queue of an archived thread.
type ArchivedQueueStore interface {
	SettleArchivedQueue(ctx context.Context, threadID string) (db.UndeliveredMessages, error)
	ArchivedThreadsWithMessages(ctx context.Context, after time.Duration) ([]string, error)
}

// archivedSettleAfter leaves the one who archives a thread the time to settle it themselves.
const archivedSettleAfter = 30 * time.Second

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
			chats = withChatMessage(chats, q.Source)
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

// withChatMessage adds src to the chats to answer. A chat with several messages gets one answer, to the last of them.
func withChatMessage(chats []*protocol.MessageSource, src *protocol.MessageSource) []*protocol.MessageSource {
	one := *src
	if i := slices.IndexFunc(chats, func(c *protocol.MessageSource) bool { return c.ConversationID == src.ConversationID }); i >= 0 {
		one.MergedMessageIDs = slices.Concat(chats[i].MergedMessageIDs, []string{chats[i].ExternalMessageID}, src.MergedMessageIDs)
		chats = slices.Delete(chats, i, i+1)
	}
	return append(chats, &one)
}

// settleArchivedQueues does what SettleArchived could not, also for threads that were archived before it existed.
func (c *Coordinator) settleArchivedQueues(ctx context.Context) {
	as, ok := c.store.(ArchivedQueueStore)
	if !ok {
		return
	}
	ids, err := as.ArchivedThreadsWithMessages(ctx, archivedSettleAfter)
	if err != nil {
		log.Printf("turns: %s", errkind.Of(err))
		return
	}
	for _, id := range ids {
		c.SettleArchived(ctx, id)
	}
}
