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
	out := protocol.BotIntegrations{
		BotID:         bot.ID,
		Providers:     []protocol.IntegrationProviderSummary{},
		Conversations: []protocol.IntegrationConversation{},
		ActiveThreads: []protocol.IntegrationActiveThread{},
	}
	conns, err := s.db.ListConnectors(ctx, bot.WorkspaceID)
	if err != nil {
		return out, err
	}
	var mine []protocol.Connector
	connByID := make(map[string]protocol.Connector)
	for _, c := range conns {
		if c.BotID == bot.ID && c.Kind == protocol.ConnectorKindLark {
			mine = append(mine, c)
			connByID[c.ID] = c
		}
	}
	if len(mine) == 0 {
		return out, nil
	}
	convs, err := s.db.ListExternalConversations(ctx, db.ExternalConversationFilter{WorkspaceID: bot.WorkspaceID, BotID: bot.ID, Limit: 200})
	if err != nil {
		return out, err
	}
	convs = s.backfillConversationProfiles(ctx, bot, connByID, convs)
	rows, activeThreads, err := s.integrationRows(ctx, bot, connByID, convs)
	if err != nil {
		return out, err
	}
	out.Conversations = rows
	out.ActiveThreads = activeThreads
	for _, c := range mine {
		botName := strings.TrimSpace(c.Name)
		if c.Lark != nil && strings.TrimSpace(c.Lark.BotName) != "" {
			botName = strings.TrimSpace(c.Lark.BotName)
		}
		p := protocol.IntegrationProviderSummary{
			Kind:        c.Kind,
			Label:       larkCloudLabel(c),
			BotName:     botName,
			ConnectorID: c.ID,
			Status:      c.Status,
		}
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
			p.WorkingThreads += row.WorkingThreadCount
			p.CompletedThreads += row.CompletedCrewCount
			if row.Status == protocol.IntegrationStatusNeedsYou && !row.Muted {
				p.NeedsYou++
			}
			if row.Unread {
				p.Unread++
			}
			p.OpenIssues += row.OpenIssueCount
			p.DoneIssues += row.DoneIssueCount
			p.IssuesToday += row.IssuesToday
		}
		out.Providers = append(out.Providers, p)
	}
	return out, nil
}

// backfillConversationProfiles lazily resolves and caches missing/raw-ID names and avatars for
// Lark conversations, falling back to linked ton618 users when contact scope isn't granted.
func (s *Server) backfillConversationProfiles(
	ctx context.Context,
	bot protocol.Thread,
	connByID map[string]protocol.Connector,
	convs []protocol.ExternalConversation,
) []protocol.ExternalConversation {
	if len(convs) == 0 {
		return convs
	}
	out := make([]protocol.ExternalConversation, len(convs))
	copy(out, convs)
	bctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	for i := range out {
		conv := out[i]
		c, ok := connByID[conv.ConnectorID]
		if !ok || c.Kind != protocol.ConnectorKindLark {
			continue
		}
		curName := connectors.CleanLarkDisplayName(conv.DisplayName)
		curAvatar := strings.TrimSpace(conv.AvatarURL)
		if curName != "" && curAvatar != "" {
			continue
		}
		var resolved connectors.LarkProfile
		if s.connectors != nil && bctx.Err() == nil {
			resolved = s.connectors.ResolveLarkConversationProfile(bctx, c, conv)
		}
		// DB-local fallback for DMs (linked ton618 user or installer/owner account).
		kind := connectors.LarkConversationKind(conv.Meta, conv.ExternalKey)
		if kind == protocol.IntegrationKindDM && (resolved.Name == "" || resolved.AvatarURL == "") {
			if local := s.localDMProfile(ctx, bot, c, conv); local.Name != "" || local.AvatarURL != "" {
				if resolved.Name == "" {
					resolved.Name = local.Name
				}
				if resolved.AvatarURL == "" {
					resolved.AvatarURL = local.AvatarURL
				}
			}
		}
		nextName := curName
		if nextName == "" {
			nextName = connectors.CleanLarkDisplayName(resolved.Name)
		}
		nextAvatar := curAvatar
		if nextAvatar == "" {
			nextAvatar = strings.TrimSpace(resolved.AvatarURL)
		}
		if nextName != strings.TrimSpace(conv.DisplayName) || nextAvatar != strings.TrimSpace(conv.AvatarURL) {
			if nextName != "" || nextAvatar != "" {
				_ = s.db.UpdateConversationProfile(ctx, conv.ID, nextName, nextAvatar)
			}
			out[i].DisplayName = nextName
			out[i].AvatarURL = nextAvatar
			// Also retitle an auto-titled integration thread if we just learned the real name.
			if nextName != "" && conv.ThreadID != "" {
				if th, err := s.db.GetThread(ctx, conv.ThreadID); err == nil && th.TitleSource == "auto" && th.IntegrationBotID == bot.ID {
					if want := connectors.IntegrationThreadTitle(c, out[i]); want != "" && th.Title != want {
						th.Title = want
						_, _ = s.db.UpdateThread(ctx, th)
					}
				}
			}
		}
	}
	return out
}

func (s *Server) localDMProfile(ctx context.Context, bot protocol.Thread, c protocol.Connector, conv protocol.ExternalConversation) connectors.LarkProfile {
	openID := larkSenderOpenID(conv)
	if openID == "" {
		return connectors.LarkProfile{}
	}
	if ci, err := s.db.GetConnectorIdentity(ctx, c.ID, openID); err == nil {
		name := connectors.CleanLarkDisplayName(ci.UserName)
		if name == "" {
			name = connectors.CleanLarkDisplayName(ci.ExternalName)
		}
		if name == "" && strings.Contains(ci.UserEmail, "@") {
			name, _, _ = strings.Cut(strings.TrimSpace(ci.UserEmail), "@")
		}
		return connectors.LarkProfile{Name: name, AvatarURL: strings.TrimSpace(ci.UserAvatarURL)}
	}
	if c.Lark != nil && (c.Lark.InstallerOpenID == openID || (len(c.Lark.AllowedUsers) == 1 && c.Lark.AllowedUsers[0] == openID)) {
		ownerID := strings.TrimSpace(bot.CreatedByUserID)
		if ownerID == "" {
			ownerID, _ = s.db.WorkspaceOwnerUserID(ctx, c.WorkspaceID)
		}
		if ownerID != "" {
			if u, err := s.db.GetUser(ctx, ownerID); err == nil {
				name := connectors.CleanLarkDisplayName(u.Name)
				if name == "" && strings.Contains(u.Email, "@") {
					name, _, _ = strings.Cut(strings.TrimSpace(u.Email), "@")
				}
				return connectors.LarkProfile{Name: name, AvatarURL: strings.TrimSpace(u.AvatarURL)}
			}
		}
	}
	return connectors.LarkProfile{}
}

func larkSenderOpenID(conv protocol.ExternalConversation) string {
	if id := strings.TrimSpace(conv.Meta.SenderOpenID); id != "" {
		return id
	}
	if connectors.LooksLikeLarkRawID(conv.Meta.Sender) {
		return strings.TrimSpace(conv.Meta.Sender)
	}
	if idx := strings.LastIndex(conv.Meta.Sender, " ("); idx > 0 && strings.HasSuffix(conv.Meta.Sender, ")") {
		cand := strings.TrimSpace(conv.Meta.Sender[idx+2 : len(conv.Meta.Sender)-1])
		if connectors.LooksLikeLarkRawID(cand) {
			return cand
		}
	}
	return ""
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
// crew and issue counts), most recently active first, and collects active threads for Overview.
func (s *Server) integrationRows(
	ctx context.Context,
	bot protocol.Thread,
	connByID map[string]protocol.Connector,
	convs []protocol.ExternalConversation,
) ([]protocol.IntegrationConversation, []protocol.IntegrationActiveThread, error) {
	ids := make([]string, 0, len(convs))
	for _, c := range convs {
		ids = append(ids, c.ID)
	}
	last, err := s.db.LastConversationMessages(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	issues, err := s.db.ConversationIssueIDs(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	threads, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: bot.WorkspaceID, IntegrationBotID: bot.ID, IncludeArchived: true, Limit: 500})
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]protocol.Thread, len(threads))
	for _, t := range threads {
		byID[t.ID] = t
	}
	crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: bot.WorkspaceID, CaptainID: bot.ID, Limit: 500})
	if err != nil {
		return nil, nil, err
	}
	crewByOrigin := map[string][]protocol.Thread{}
	for _, t := range crew {
		if t.OriginThreadID != "" {
			crewByOrigin[t.OriginThreadID] = append(crewByOrigin[t.OriginThreadID], t)
		}
	}
	today := startOfDay(time.Now())
	out := make([]protocol.IntegrationConversation, 0, len(convs))
	activeThreads := make([]protocol.IntegrationActiveThread, 0)
	for _, c := range convs {
		cloud := "Feishu"
		if conn, ok := connByID[c.ConnectorID]; ok {
			cloud = larkCloudLabel(conn)
		}
		row := protocol.IntegrationConversation{ExternalConversation: c, Kind: connectors.LarkConversationKind(c.Meta, c.ExternalKey)}
		row.Name = integrationName(c, row.Kind, cloud)
		if m, ok := last[c.ID]; ok {
			mm := sanitizeConversationMessage(m, row.Name, row.Kind, cloud)
			row.LastMessage = &mm
		}
		th, hasThread := byID[c.ThreadID]
		if hasThread {
			row.ThreadCode = th.Code
			row.ThreadStatus = th.Status
			if s.coordinator != nil && s.coordinator.IsTurnActive(th.ID) && th.Status == protocol.ThreadStatusIdle {
				row.ThreadStatus = protocol.ThreadStatusRunning
			}
			if row.ThreadStatus == protocol.ThreadStatusRunning {
				row.WorkingThreadCount++
			}
			if row.ThreadStatus == protocol.ThreadStatusRunning || threadNeedsAttention(row.ThreadStatus) {
				activeThreads = append(activeThreads, protocol.IntegrationActiveThread{
					ID:                    th.ID,
					Code:                  th.Code,
					Title:                 firstNonBlank(th.Title, row.Name),
					Status:                row.ThreadStatus,
					ModelKey:              th.ModelKey,
					LastActivityAt:        th.LastActivityAt,
					ConversationID:        c.ID,
					ConversationName:      row.Name,
					ConversationAvatarURL: c.AvatarURL,
					ConversationKind:      row.Kind,
					IsIntegrationThread:   true,
				})
			}
		}
		crewNeeds := false
		for _, t := range crewByOrigin[c.ThreadID] {
			st := t.Status
			if s.coordinator != nil && s.coordinator.IsTurnActive(t.ID) && st == protocol.ThreadStatusIdle {
				st = protocol.ThreadStatusRunning
			}
			row.CrewCount++
			row.CrewThreadIDs = append(row.CrewThreadIDs, t.ID)
			if st == protocol.ThreadStatusRunning {
				row.WorkingThreadCount++
				row.ActiveCrewCount++
			} else if threadNeedsAttention(st) {
				row.ActiveCrewCount++
				crewNeeds = true
			} else if !t.Archived {
				row.CompletedCrewCount++
			}
			if st == protocol.ThreadStatusRunning || threadNeedsAttention(st) {
				activeThreads = append(activeThreads, protocol.IntegrationActiveThread{
					ID:                    t.ID,
					Code:                  t.Code,
					Title:                 firstNonBlank(t.Title, t.Code, "Crew thread"),
					Status:                st,
					ModelKey:              t.ModelKey,
					LastActivityAt:        t.LastActivityAt,
					ConversationID:        c.ID,
					ConversationName:      row.Name,
					ConversationAvatarURL: c.AvatarURL,
					ConversationKind:      row.Kind,
				})
			}
		}
		for _, iss := range issues[c.ID] {
			row.IssueCount++
			if iss.Code != "" {
				row.IssueCodes = append(row.IssueCodes, iss.Code)
			}
			switch iss.Status {
			case "done":
				row.DoneIssueCount++
			case "cancelled", "canceled":
			default:
				row.OpenIssueCount++
			}
			if !iss.CreatedAt.Before(today) {
				row.IssuesToday++
			}
		}
		row.Status = integrationStatus(c, row.ThreadStatus, crewNeeds)
		row.Unread = conversationUnread(c, row.LastMessage)
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool { return lastActivity(out[i]).After(lastActivity(out[j])) })
	sort.SliceStable(activeThreads, func(i, j int) bool {
		ni := threadNeedsAttention(activeThreads[i].Status)
		nj := threadNeedsAttention(activeThreads[j].Status)
		if ni != nj {
			return ni
		}
		return activeThreads[i].LastActivityAt > activeThreads[j].LastActivityAt
	})
	return out, activeThreads, nil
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

// integrationName is the person (DM) or chat (group) name, never exposing a raw Lark open_id.
func integrationName(c protocol.ExternalConversation, kind, cloud string) string {
	if n := connectors.CleanLarkDisplayName(c.DisplayName); n != "" {
		if kind == protocol.IntegrationKindTopic {
			return n + " · topic"
		}
		return n
	}
	switch kind {
	case protocol.IntegrationKindDM:
		if n := connectors.CleanLarkDisplayName(c.Meta.Sender); n != "" {
			return n
		}
		if cloud == "" {
			cloud = "Lark"
		}
		return cloud + " user"
	case protocol.IntegrationKindTopic:
		return "Group topic"
	default:
		return "Group chat"
	}
}

func sanitizeConversationMessage(m protocol.ConversationMessage, convName, kind, cloud string) protocol.ConversationMessage {
	if m.Direction == "in" && m.SenderKind == "external" {
		clean := connectors.CleanLarkDisplayName(m.SenderName)
		if clean == "" {
			if kind == protocol.IntegrationKindDM && convName != "" {
				clean = convName
			} else if cloud != "" {
				clean = cloud + " user"
			}
		}
		m.SenderName = clean
	}
	return m
}

// GET /api/connectors/conversations/{id}/detail
func (s *Server) handleGetConversationDetail(w http.ResponseWriter, r *http.Request) {
	conv, bot, ok := s.loadConversationForCaller(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	connByID := map[string]protocol.Connector{}
	cloud := "Feishu"
	if c, err := s.db.GetConnector(ctx, conv.ConnectorID); err == nil {
		connByID[c.ID] = c
		cloud = larkCloudLabel(c)
	}
	backfilled := s.backfillConversationProfiles(ctx, bot, connByID, []protocol.ExternalConversation{conv})
	rows, _, err := s.integrationRows(ctx, bot, connByID, backfilled)
	if err != nil || len(rows) == 0 {
		handleDBError(w, err, "load conversation failed")
		return
	}
	convRow := rows[0]
	detail := protocol.IntegrationConversationDetail{Conversation: convRow, Crew: []protocol.Thread{}, Issues: []protocol.Issue{}}
	msgs, err := s.db.ListConversationMessages(ctx, conv.ID, 100)
	if err != nil {
		handleDBError(w, err, "load messages failed")
		return
	}
	for i := range msgs {
		msgs[i] = sanitizeConversationMessage(msgs[i], convRow.Name, convRow.Kind, cloud)
	}
	detail.Messages = msgs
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
