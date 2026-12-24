package api

import (
	"context"
	"log"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// What a page says about the threads of a shared sandbox (TON-430). It depends on who reads: a thread they can't open is
// only counted. So it is read for each answer and never sent with an event.

// opensThread reports whether a reader can open a thread.
type opensThread func(protocol.Thread) bool

// sharedThreads reads who else works in sandboxes, or left work there. rows were read before: a thread that joins after that
// may be missing in them, never the other way round, so nobody ends work that they were not told about.
func (s *Server) sharedThreads(ctx context.Context, rows []db.CloudSandboxRow, opens opensThread) (map[string]protocol.CloudSharedThreads, error) {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	members, err := s.db.MembersOfCloudSandboxes(ctx, ids)
	if err != nil || len(members) == 0 {
		return nil, err
	}
	var threadIDs []string
	for _, r := range rows {
		for _, m := range members[r.ID] {
			threadIDs = append(threadIDs, m.ThreadID)
		}
	}
	threads, err := s.db.ListThreadsByIDs(ctx, threadIDs)
	if err != nil {
		return nil, err
	}
	byID := map[string]protocol.Thread{}
	for _, th := range threads {
		byID[th.ID] = th
	}
	out := map[string]protocol.CloudSharedThreads{}
	for _, r := range rows {
		all := members[r.ID]
		if len(all) == 0 {
			continue
		}
		shared := protocol.CloudSharedThreads{WasShared: true, NoThread: r.ThreadID == ""}
		for _, m := range all {
			th, known := byID[m.ThreadID]
			shared.SharedClosed = shared.SharedClosed || m.DeletedAt != nil || !known
			var names *[]protocol.CloudThreadRef
			var more *int
			switch {
			case m.LeftAt == nil && m.ThreadID != r.ThreadID:
				names, more = &shared.SharedWith, &shared.SharedHidden
			case m.LeftAt != nil && m.SavedAt == nil:
				names, more = &shared.LeftUnsaved, &shared.LeftUnsavedHidden
			default:
				continue
			}
			if known && opens(th) {
				*names = append(*names, protocol.CloudThreadRef{ID: th.ID, Code: th.Code, Title: th.Title})
			} else {
				*more++
			}
		}
		if !shared.SharedClosed && r.ThreadID != "" && !r.State.Terminal() {
			fits, err := s.db.CloudDiskFits(ctx, r.ID, r.ThreadID)
			if err != nil {
				return nil, err
			}
			shared.SharedClosed = !fits
		}
		out[r.ID] = shared
	}
	return out, nil
}

// withSharedThreads adds it to one answer. When it can't be read, the answer is refused: a page must not offer to end a
// sandbox without knowing whose work is in it.
func (s *Server) withSharedThreads(ctx context.Context, c cloudCaller, row db.CloudSandboxRow, v protocol.CloudSandbox) (protocol.CloudSandbox, error) {
	shared, err := s.sharedThreads(ctx, []db.CloudSandboxRow{row}, func(th protocol.Thread) bool { return s.canAccessThread(c.p, th) })
	if err != nil {
		return v, err
	}
	v.CloudSharedThreads = shared[row.ID]
	return v, nil
}

// operatorOpens says which threads an operator may open: the same question as operatorSees, for the other threads.
func (s *Server) operatorOpens(r *http.Request) opensThread {
	p := auth.FromContext(r.Context())
	threads := s.threadsForReader(r)
	return func(th protocol.Thread) bool {
		if threads == nil {
			return false
		}
		named, err := threads(r.Context(), []string{th.ID})
		if err != nil {
			return false
		}
		_, ok := named[th.ID]
		if ok && th.ProjectID != "" {
			proj, err := s.db.GetProject(r.Context(), th.ProjectID)
			ok = err == nil && s.maySeeOnly(p, proj.OnlyUserID)
		}
		return ok
	}
}

// eventViews is a sandbox's events for a reader, with the thread of each turn that they can open.
func (s *Server) eventViews(ctx context.Context, c cloudCaller, events []db.CloudEventRow) []protocol.CloudSandboxEvent {
	out := make([]protocol.CloudSandboxEvent, 0, len(events))
	refs := map[string]*protocol.CloudThreadRef{}
	for _, e := range events {
		v := sandbox.EventView(e)
		if e.TurnID != "" && e.Type == protocol.CloudEventTurnStarted {
			if tr, err := s.db.GetTurn(ctx, e.TurnID); err == nil {
				ref, known := refs[tr.ThreadID]
				if !known {
					if th, err := s.db.GetThread(ctx, tr.ThreadID); err == nil && s.canAccessThread(c.p, th) {
						ref = &protocol.CloudThreadRef{ID: th.ID, Code: th.Code, Title: th.Title}
					}
					refs[tr.ThreadID] = ref
				}
				v.Thread = ref
			}
		}
		out = append(out, v)
	}
	return out
}

// tellOtherThreads sends the change of a shared sandbox to the readers of its other threads, and of one that has just left:
// only that something changed, so their page reads that thread's sandbox again. Not for a heartbeat or a meter.
func (s *Server) tellOtherThreads(ctx context.Context, sb protocol.CloudSandbox) {
	members, err := s.db.CloudSandboxMembers(ctx, sb.ID)
	if err != nil {
		log.Printf("cloud: sandbox=%s: its threads: %s", sb.ID, errkind.Of(err))
		return
	}
	state := string(sb.State) + map[bool]string{true: " working"}[sb.Busy] + " " + sb.ThreadID
	for _, m := range members {
		if m.LeftAt == nil {
			state += " " + m.ThreadID
		}
	}
	if last, _ := s.sharedStates.Swap(sb.ID, state); len(members) == 0 || last == state {
		if len(members) == 0 {
			s.sharedStates.Delete(sb.ID)
		}
		return
	}
	for _, m := range members {
		if m.ThreadID == sb.ThreadID || m.DeletedAt != nil {
			continue
		}
		th, err := s.db.GetThread(ctx, m.ThreadID)
		if err != nil {
			continue
		}
		ev := protocol.WorkspaceEvent{WorkspaceID: sb.WorkspaceID, Type: protocol.CloudSandboxUpdatedEvent, ThreadID: th.ID}
		if !ev.ScopeToThread(th) {
			continue
		}
		s.onlyWithCloud(ctx, &ev)
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}
