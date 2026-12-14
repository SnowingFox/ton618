package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The captain's Integrations view (TON-75): each Lark conversation the captain answers in an
// integration thread, with its state, crew and issues.

// GET /api/bots/{id}/integrations
func (s *Server) handleGetBotIntegrations(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if !bot.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return
	}
	out, err := s.buildBotIntegrations(r.Context(), bot)
	if err != nil {
		handleDBError(w, err, "list integrations failed")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) buildBotIntegrations(ctx context.Context, bot protocol.Thread) (protocol.BotIntegrations, error) {
	out := protocol.BotIntegrations{BotID: bot.ID, Providers: []protocol.IntegrationProviderSummary{}, Conversations: []protocol.IntegrationConversation{}}
	conns, err := s.db.ListConnectors(ctx, bot.WorkspaceID)
	if err != nil {
		return out, err
	}
	var mine []protocol.Connector
	for _, c := range conns {
		if c.BotID == bot.ID && c.Kind == protocol.ConnectorKindLark {
			mine = append(mine, c)
		}
	}
	if len(mine) == 0 {
		return out, nil
	}
	convs, err := s.db.ListExternalConversations(ctx, db.ExternalConversationFilter{WorkspaceID: bot.WorkspaceID, BotID: bot.ID, Limit: 200})
	if err != nil {
		return out, err
	}
	rows, err := s.integrationRows(ctx, bot, convs)
	if err != nil {
		return out, err
	}
	out.Conversations = rows
	today := startOfDay(time.Now())
	for _, c := range mine {
		p := protocol.IntegrationProviderSummary{Kind: c.Kind, Label: larkCloudLabel(c), ConnectorID: c.ID, Status: c.Status}
		for _, row := range rows {
			if row.ConnectorID != c.ID {
				continue
			}
			if row.Kind == protocol.IntegrationKindDM {
				p.DMs++
			} else {
				p.Groups++
			}
			if row.Status == protocol.IntegrationStatusRunning || row.ActiveCrewCount > 0 {
				p.Active++
			}
			if row.Status == protocol.IntegrationStatusNeedsYou && !row.Muted {
				p.NeedsYou++
			}
			if row.Unread {
				p.Unread++
			}
			p.IssuesToday += row.IssuesToday
		}
		_ = today
		out.Providers = append(out.Providers, p)
	}
	return out, nil
}

func larkCloudLabel(c protocol.Connector) string {
	if c.Lark != nil && c.Lark.Domain == "lark" {
		return "Lark"
	}
	return "Feishu"
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// integrationRows turns conversations into Integrations view rows (thread state, last message,
// crew and issue counts), most recently active first.
func (s *Server) integrationRows(ctx context.Context, bot protocol.Thread, convs []protocol.ExternalConversation) ([]protocol.IntegrationConversation, error) {
	ids := make([]string, 0, len(convs))
	for _, c := range convs {
		ids = append(ids, c.ID)
	}
	last, err := s.db.LastConversationMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	issues, err := s.db.ConversationIssueIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	threads, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: bot.WorkspaceID, IntegrationBotID: bot.ID, IncludeArchived: true, Limit: 500})
	if err != nil {
		return nil, err
	}
	byID := make(map[string]protocol.Thread, len(threads))
	for _, t := range threads {
		byID[t.ID] = t
	}
	crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: bot.WorkspaceID, CaptainID: bot.ID, Limit: 500})
	if err != nil {
		return nil, err
	}
	crewByOrigin := map[string][]protocol.Thread{}
	for _, t := range crew {
		if t.OriginThreadID != "" {
			crewByOrigin[t.OriginThreadID] = append(crewByOrigin[t.OriginThreadID], t)
		}
	}
	today := startOfDay(time.Now())
	out := make([]protocol.IntegrationConversation, 0, len(convs))
	for _, c := range convs {
		row := protocol.IntegrationConversation{ExternalConversation: c, Kind: connectors.LarkConversationKind(c.Meta, c.ExternalKey)}
		row.Name = integrationName(c, row.Kind)
		if m, ok := last[c.ID]; ok {
			mm := m
			row.LastMessage = &mm
		}
		th, hasThread := byID[c.ThreadID]
		if hasThread {
			row.ThreadCode = th.Code
			row.ThreadStatus = th.Status
			if s.coordinator != nil && s.coordinator.IsTurnActive(th.ID) && th.Status == protocol.ThreadStatusIdle {
				row.ThreadStatus = protocol.ThreadStatusRunning
			}
		}
		for _, t := range crewByOrigin[c.ThreadID] {
			row.CrewCount++
			if t.Status == protocol.ThreadStatusRunning || threadNeedsAttention(t.Status) {
				row.ActiveCrewCount++
			}
		}
		for _, iss := range issues[c.ID] {
			row.IssueCount++
			if !iss.CreatedAt.Before(today) {
				row.IssuesToday++
			}
		}
		crewNeeds := false
		for _, t := range crewByOrigin[c.ThreadID] {
			if threadNeedsAttention(t.Status) {
				crewNeeds = true
			}
		}
		row.Status = integrationStatus(c, row.ThreadStatus, crewNeeds)
		row.Unread = conversationUnread(c, row.LastMessage)
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool { return lastActivity(out[i]).After(lastActivity(out[j])) })
	return out, nil
}

// integrationStatus: paused wins, then needs you (the thread or its crew wait on the owner), then
// running, else idle.
func integrationStatus(c protocol.ExternalConversation, threadStatus protocol.ThreadStatus, crewNeedsYou bool) string {
	switch {
	case c.Paused:
		return protocol.IntegrationStatusPaused
	case threadNeedsAttention(threadStatus) || crewNeedsYou:
		return protocol.IntegrationStatusNeedsYou
	case threadStatus == protocol.ThreadStatusRunning:
		return protocol.IntegrationStatusRunning
	default:
		return protocol.IntegrationStatusIdle
	}
}

// conversationUnread: an inbound line newer than the read mark (never for muted conversations).
func conversationUnread(c protocol.ExternalConversation, last *protocol.ConversationMessage) bool {
	if c.Muted || last == nil || last.Direction != "in" {
		return false
	}
	if c.ReadAt == "" {
		return true
	}
	readAt, err1 := time.Parse(time.RFC3339Nano, c.ReadAt)
	at, err2 := time.Parse(time.RFC3339Nano, last.CreatedAt)
	if err1 != nil || err2 != nil {
		return false
	}
	return at.After(readAt)
}

func lastActivity(r protocol.IntegrationConversation) time.Time {
	ts := r.UpdatedAt
	if r.LastMessage != nil && r.LastMessage.CreatedAt > ts {
		ts = r.LastMessage.CreatedAt
	}
	t, _ := time.Parse(time.RFC3339Nano, ts)
	return t
}

// integrationName is the person (DM) or chat (group) name, falling back to what is known.
func integrationName(c protocol.ExternalConversation, kind string) string {
	if n := strings.TrimSpace(c.DisplayName); n != "" {
		if kind == protocol.IntegrationKindTopic {
			return n + " · topic"
		}
		return n
	}
	switch kind {
	case protocol.IntegrationKindDM:
		if c.Meta.Sender != "" {
			return c.Meta.Sender
		}
		return "Direct message"
	case protocol.IntegrationKindTopic:
		return "Group topic"
	default:
		return "Group chat"
	}
}

// GET /api/connectors/conversations/{id}/detail
func (s *Server) handleGetConversationDetail(w http.ResponseWriter, r *http.Request) {
	conv, bot, ok := s.loadConversationForCaller(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	rows, err := s.integrationRows(ctx, bot, []protocol.ExternalConversation{conv})
	if err != nil || len(rows) == 0 {
		handleDBError(w, err, "load conversation failed")
		return
	}
	detail := protocol.IntegrationConversationDetail{Conversation: rows[0], Crew: []protocol.Thread{}, Issues: []protocol.Issue{}}
	if detail.Messages, err = s.db.ListConversationMessages(ctx, conv.ID, 100); err != nil {
		handleDBError(w, err, "load messages failed")
		return
	}
	if conv.ThreadID != "" {
		if th, err := s.db.GetThread(ctx, conv.ThreadID); err == nil {
			if s.coordinator != nil && s.coordinator.IsTurnActive(th.ID) && th.Status == protocol.ThreadStatusIdle {
				th.Status = protocol.ThreadStatusRunning
			}
			detail.Thread = &th
			if previews, err := s.db.ListLatestThreadPreviews(ctx, th.WorkspaceID); err == nil {
				detail.ThreadPreview = truncatePreview(previews[th.ID], 280)
			}
			if crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: th.WorkspaceID, OriginThreadID: th.ID, Limit: 100}); err == nil {
				detail.Crew = crew
			}
		}
	}
	if refs, err := s.db.ConversationIssueIDs(ctx, []string{conv.ID}); err == nil {
		for _, ref := range refs[conv.ID] {
			if iss, err := s.db.GetIssue(ctx, bot.WorkspaceID, ref.ID); err == nil {
				detail.Issues = append(detail.Issues, iss)
			}
		}
	}
	writeJSON(w, http.StatusOK, detail)
}

// PATCH /api/connectors/conversations/{id}: mute, pause, mark read.
func (s *Server) handleUpdateConversation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Muted  *bool `json:"muted"`
		Paused *bool `json:"paused"`
		Read   bool  `json:"read"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	conv, _, ok := s.loadConversationForCaller(w, r)
	if !ok {
		return
	}
	updated, err := s.db.UpdateConversationFlags(r.Context(), conv.ID, in.Muted, in.Paused, in.Read)
	if err != nil {
		handleDBError(w, err, "update conversation failed")
		return
	}
	if s.realtimeHub != nil {
		if c, err := s.db.GetConnector(r.Context(), conv.ConnectorID); err == nil {
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{WorkspaceID: c.WorkspaceID, Type: protocol.ConnectorsUpdatedEvent})
		}
	}
	writeJSON(w, http.StatusOK, updated)
}

// loadConversationForCaller loads conversation {id} and its captain, 404 unless the caller may
// see that captain.
func (s *Server) loadConversationForCaller(w http.ResponseWriter, r *http.Request) (protocol.ExternalConversation, protocol.Thread, bool) {
	conv, err := s.db.GetExternalConversation(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		handleDBError(w, err, "conversation not found")
		return protocol.ExternalConversation{}, protocol.Thread{}, false
	}
	c, err := s.db.GetConnector(r.Context(), conv.ConnectorID)
	if err != nil || c.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "conversation not found")
		return protocol.ExternalConversation{}, protocol.Thread{}, false
	}
	bot, ok := s.loadAccessibleThread(w, r, c.BotID)
	if !ok {
		return protocol.ExternalConversation{}, protocol.Thread{}, false
	}
	return conv, bot, true
}
