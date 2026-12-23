package api

import (
	"context"
	"log"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// followSharingChange runs after the people who may see a thread changed: its side threads get the
// same sharing (TON-163), and whoever lost the thread hears it for the thread and each side thread,
// which are visible to exactly the people who see their parent (TON-360).
func (s *Server) followSharingChange(ctx context.Context, before, after protocol.Thread) {
	s.notifyLostThreadAccess(before, after, after.ID)
	go s.recheckCloudWSThread(after.ID)
	sides, err := s.db.SyncSideThreadSharing(ctx, after)
	if err != nil {
		log.Printf("thread %s: sync side thread sharing: %s", after.ID, errkind.Of(err))
	}
	for _, id := range sides {
		s.notifyLostThreadAccess(before, after, id)
		go s.recheckCloudWSThread(id)
	}
}

// notifyLostThreadAccess tells the people who could see before but cannot see after (everybody but
// the people named on it, when a thread goes private; removed editors of a private thread) that
// they lost threadID, and ends their live sockets on it. The event carries only the id: their pages
// drop the thread and read again. People who keep access are left out, or their page would drop it
// for a moment too.
func (s *Server) notifyLostThreadAccess(before, after protocol.Thread, threadID string) {
	if s.realtimeHub == nil {
		return
	}
	prev, next := protocol.ThreadAudience(before), protocol.ThreadAudience(after)
	if next == nil {
		return // workspace-visible now: nobody lost access
	}
	ev := protocol.WorkspaceEvent{WorkspaceID: after.WorkspaceID, Type: "thread.updated", ThreadID: threadID}
	if prev == nil {
		ev.ExceptUserIDs = next
	} else {
		keep := make(map[string]bool, len(next))
		for _, id := range next {
			keep[id] = true
		}
		for _, id := range prev {
			if !keep[id] {
				ev.OnlyUserIDs = append(ev.OnlyUserIDs, id)
			}
		}
		if len(ev.OnlyUserIDs) == 0 {
			return
		}
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
	go s.realtimeHub.ReauthorizeThread(threadID)
}
