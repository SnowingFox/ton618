package api

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// newestEvents are the newest events of a sandbox, or those before the event `before`, and the cursor for the ones before them.
func (s *Server) newestEvents(ctx context.Context, c cloudCaller, row db.CloudSandboxRow, before int64, limit int) (views []protocol.CloudSandboxEvent, older string, err error) {
	events, more, err := s.db.NewestCloudSandboxEvents(ctx, row.ID, before, limit)
	if err != nil {
		return nil, "", err
	}
	if more {
		older = strconv.FormatInt(events[0].ID, 10)
	}
	return s.eventViews(ctx, c, row, events), older, nil
}

// writeEventsBefore answers events?before=<event id>, with 0 for the newest of all.
func (s *Server) writeEventsBefore(w http.ResponseWriter, r *http.Request, c cloudCaller, row db.CloudSandboxRow, limit int) {
	before, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("before")), 10, 64)
	if err != nil || before < 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "before must be the id of an event, or 0")
		return
	}
	events, older, err := s.newestEvents(r.Context(), c, row, before, limit)
	if err != nil {
		handleDBError(w, err, "could not list events")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Events []protocol.CloudSandboxEvent `json:"events"`
		Older  string                       `json:"older,omitempty"`
	}{events, older})
}

// numberTurns fills in which turn of their sandbox the events belong to. A page of events can't be counted by itself.
func (s *Server) numberTurns(ctx context.Context, events []protocol.CloudSandboxEvent) {
	for _, e := range events {
		if e.TurnID == "" {
			continue
		}
		numbers, err := s.db.CloudSandboxTurnNumbers(ctx, e.SandboxID)
		if err != nil {
			log.Printf("cloud: sandbox=%s: the numbers of its turns: %s", e.SandboxID, errkind.Of(err))
			return
		}
		for i := range events {
			events[i].TurnNo = numbers[events[i].TurnID]
		}
		return
	}
}

// eventViews is a sandbox's events for a reader, with the thread of each turn that they can open.
func (s *Server) eventViews(ctx context.Context, c cloudCaller, row db.CloudSandboxRow, events []db.CloudEventRow) []protocol.CloudSandboxEvent {
	out := make([]protocol.CloudSandboxEvent, 0, len(events))
	refs := map[string]*protocol.CloudThreadRef{}
	for _, e := range events {
		v := eventView(e, s.ownsSandbox(c.p, row.OwnerUserID))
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
	s.numberTurns(ctx, out)
	return out
}
