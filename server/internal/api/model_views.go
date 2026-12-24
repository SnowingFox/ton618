package api

import (
	"context"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Apply only to response copies, after authorization and launch decisions.
func (s *Server) hidePersonalRoutes(ctx context.Context, viewer string, threads []protocol.Thread, turns []protocol.TurnRecord, usage *protocol.ThreadUsageSummary) *protocol.ThreadUsageSummary {
	var ids []string
	for _, th := range threads {
		ids = th.AppendRouteIDs(ids)
	}
	for _, tr := range turns {
		ids = append(ids, tr.RouteID)
	}
	if usage != nil {
		for _, row := range usage.ByModel {
			ids = append(ids, row.RouteID)
		}
	}
	owners := s.db.PersonalRouteOwners(ctx, ids)
	for i, th := range threads {
		threads[i] = owners.ThreadFor(viewer, th)
	}
	for i := range turns {
		tr := &turns[i]
		owners.HideModel(viewer, &tr.RouteID, &tr.ModelKey)
	}
	return owners.UsageFor(viewer, usage)
}

func (s *Server) threadsForViewer(r *http.Request, threads []protocol.Thread) []protocol.Thread {
	s.hidePersonalRoutes(r.Context(), s.callerUserID(r), threads, nil, nil)
	return threads
}

func (s *Server) threadForViewer(r *http.Request, thread protocol.Thread) protocol.Thread {
	return s.threadsForViewer(r, []protocol.Thread{thread})[0]
}

func (s *Server) turnForViewer(r *http.Request, tr *protocol.TurnRecord) *protocol.TurnRecord {
	if tr == nil {
		return nil
	}
	turns := []protocol.TurnRecord{*tr}
	s.hidePersonalRoutes(r.Context(), s.callerUserID(r), nil, turns, nil)
	return &turns[0]
}

func (s *Server) allowCaptainRoutes(w http.ResponseWriter, r *http.Request, routeID string, cfg *protocol.BotConfig) bool {
	ws := s.callerWorkspaceID(r)
	return s.refuseForeignPersonalRoute(w, r, ws, routeID) &&
		(cfg == nil || s.refuseForeignPersonalRoute(w, r, ws, cfg.CrewRouteID))
}

func (s *Server) hideProjectRoutes(r *http.Request, projects []protocol.Project) {
	ids := make([]string, len(projects))
	for i := range projects {
		ids[i] = projects[i].DefaultRouteID
	}
	owners := s.db.PersonalRouteOwners(r.Context(), ids)
	for i := range projects {
		owners.HideModel(s.callerUserID(r), &projects[i].DefaultRouteID, &projects[i].DefaultModelKey)
	}
}

func (s *Server) automationsForViewer(r *http.Request, items []protocol.Automation) []protocol.Automation {
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].RouteID
	}
	owners := s.db.PersonalRouteOwners(r.Context(), ids)
	for i := range items {
		owners.HideModel(s.callerUserID(r), &items[i].RouteID, &items[i].ModelKey)
	}
	return items
}
