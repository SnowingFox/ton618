package api

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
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
	out, err := s.buildBotIntegrations(r.Context(), bot, s.callerUserID(r))
	out.CanManage = s.canManageConnector(r.Context(), auth.FromContext(r.Context()), bot.ID)
	if err != nil {
		handleDBError(w, err, "list integrations failed")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) buildBotIntegrations(ctx context.Context, bot protocol.Thread, viewerUserID string) (protocol.BotIntegrations, error) {
	out := protocol.BotIntegrations{
		BotID:           bot.ID,
		Providers:       []protocol.IntegrationProviderSummary{},
		Conversations:   []protocol.IntegrationConversation{},
		ActiveThreads:   []protocol.IntegrationActiveThread{},
		FinishedThreads: []protocol.IntegrationActiveThread{},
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
	convs = s.backfillConversationProfiles(ctx, connByID, convs)
	rows, work, err := s.integrationRows(ctx, bot, connByID, convs, viewerUserID)
	if err != nil {
		return out, err
	}
	out.Conversations = rows
	out.ActiveThreads = work.active
	out.FinishedThreads = work.finished
	for _, c := range mine {
		botName := strings.TrimSpace(c.Name)
		if c.Lark != nil && strings.TrimSpace(c.Lark.BotName) != "" {
			botName = strings.TrimSpace(c.Lark.BotName)
		}
		p := protocol.IntegrationProviderSummary{
			Kind:        c.Kind,
			Label:       larkCloudLabel(c),
			BotName:     connectors.CleanLarkDisplayName(botName),
			ConnectorID: c.ID,
			Status:      c.Status,
		}
		if s.connectors != nil && c.Lark != nil && c.Lark.AppID != "" && s.connectors.ProfileScopesMissing(c.ID) {
			p.MissingScopes = connectors.LarkProfileScopes
			p.ScopesURL = connectors.LarkScopeGrantURL(c.Lark.Domain, c.Lark.AppID, connectors.LarkProfileScopes)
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

// Backfill names and avatars from Lark as the panel polls (TON-90). Lark is the source of truth:
// a name cached from the linked ton618 account before the bot could read contacts ("Local
// Owner") is replaced as soon as Lark returns the real one. A missing scope or unavailable
// profile never prevents reading the conversation; the manager caches hits and misses.
func (s *Server) backfillConversationProfiles(ctx context.Context, conns map[string]protocol.Connector, convs []protocol.ExternalConversation) []protocol.ExternalConversation {
	if s.connectors == nil {
		return convs
	}
	lookup, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	for i := range convs {
		conv := &convs[i]
		c, ok := conns[conv.ConnectorID]
		if !ok || lookup.Err() != nil {
			continue
		}
		profile := s.connectors.ResolveLarkConversationProfile(lookup, c, *conv)
		name := connectors.CleanLarkDisplayName(profile.Name)
		avatar := strings.TrimSpace(profile.AvatarURL)
		if (name == "" || name == conv.DisplayName) && (avatar == "" || avatar == conv.AvatarURL) {
			continue
		}
		// Only the profile columns change. A GET must not rewrite thread state or user titles.
		_ = s.db.UpdateConversationProfile(ctx, *conv, name, avatar)
		if name != "" {
			conv.DisplayName = name
		}
		if avatar != "" {
			conv.AvatarURL = avatar
		}
	}
	return convs
}

// linkedUserNames maps "connector|open_id" of DM senders to the name of the ton618 account they
// linked, the secondary hint shown next to a person's Lark name.
func (s *Server) linkedUserNames(ctx context.Context, conns map[string]protocol.Connector) map[string]string {
	out := map[string]string{}
	for id := range conns {
		list, err := s.db.ListConnectorIdentities(ctx, id)
		if err != nil {
			continue
		}
		for _, ci := range list {
			name := strings.TrimSpace(ci.UserName)
			if name == "" && strings.Contains(ci.UserEmail, "@") {
				name, _, _ = strings.Cut(ci.UserEmail, "@")
			}
			if name != "" {
				out[id+"|"+ci.ExternalID] = name
			}
		}
	}
	return out
}

// larkChatOpenURL is the AppLink that opens a conversation's chat in the Feishu/Lark client.
func larkChatOpenURL(c protocol.Connector, conv protocol.ExternalConversation) string {
	chatID := strings.TrimSpace(conv.Meta.ChatID)
	if chatID == "" && strings.HasPrefix(conv.ExternalKey, "lark:") {
		chatID, _, _ = strings.Cut(strings.TrimPrefix(conv.ExternalKey, "lark:"), ":")
	}
	if !strings.HasPrefix(chatID, "oc_") {
		return ""
	}
	host := "https://applink.feishu.cn"
	if c.Lark != nil && c.Lark.Domain == "lark" {
		host = "https://applink.larksuite.com"
	}
	return host + "/client/chat/open?openChatId=" + url.QueryEscape(chatID)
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

// integrationWork is the threads the conversations started: running or waiting on the owner
// (active), and crew whose last turn completed (finished).
type integrationWork struct {
	active   []protocol.IntegrationActiveThread
	finished []protocol.IntegrationActiveThread
}

// integrationRows turns conversations into Integrations view rows (thread state, last message,
// crew and issue counts), most recently active first, and collects active and finished threads.
func (s *Server) integrationRows(
	ctx context.Context,
	bot protocol.Thread,
	connByID map[string]protocol.Connector,
	convs []protocol.ExternalConversation,
	viewerUserID string,
) ([]protocol.IntegrationConversation, integrationWork, error) {
	ids := make([]string, 0, len(convs))
	for _, c := range convs {
		ids = append(ids, c.ID)
	}
	last, err := s.db.LastConversationMessages(ctx, ids)
	if err != nil {
		return nil, integrationWork{}, err
	}
	issues, err := s.db.ConversationIssueIDs(ctx, ids)
	if err != nil {
		return nil, integrationWork{}, err
	}
	// Integration threads share their captain's visibility and creator, and the caller can see the
	// captain (checked by every caller), so all of them are listed.
	threads, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: bot.WorkspaceID, IntegrationBotID: bot.ID, IncludeArchived: true, AllVisibility: true, Limit: 500})
	if err != nil {
		return nil, integrationWork{}, err
	}
	s.hidePersonalRoutes(ctx, viewerUserID, threads, nil, nil)
	byID := make(map[string]protocol.Thread, len(threads))
	for _, t := range threads {
		byID[t.ID] = t
	}
	// Crew started from a chat belong to whoever asked there (TON-134): never list someone
	// else's private crew.
	crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: bot.WorkspaceID, CaptainID: bot.ID, ViewerUserID: viewerUserID, Limit: 500})
	if err != nil {
		return nil, integrationWork{}, err
	}
	s.hidePersonalRoutes(ctx, viewerUserID, crew, nil, nil)
	crewByOrigin := map[string][]protocol.Thread{}
	var turns []string
	for _, t := range crew {
		if t.OriginThreadID != "" {
			crewByOrigin[t.OriginThreadID] = append(crewByOrigin[t.OriginThreadID], t)
			if t.Status == protocol.ThreadStatusIdle && t.LastTurnID != "" {
				turns = append(turns, t.LastTurnID)
			}
		}
	}
	completed, err := s.db.CompletedConversationTurns(ctx, turns)
	if err != nil {
		return nil, integrationWork{}, err
	}
	linked := s.linkedUserNames(ctx, connByID)
	today := startOfDay(time.Now())
	out := make([]protocol.IntegrationConversation, 0, len(convs))
	activeThreads := make([]protocol.IntegrationActiveThread, 0)
	finishedThreads := make([]protocol.IntegrationActiveThread, 0)
	for _, c := range convs {
		cloud := "Feishu"
		if conn, ok := connByID[c.ConnectorID]; ok {
			cloud = larkCloudLabel(conn)
		}
		row := protocol.IntegrationConversation{ExternalConversation: c, Kind: connectors.LarkConversationKind(c.Meta, c.ExternalKey)}
		row.Name = integrationName(c, row.Kind, cloud)
		if conn, ok := connByID[c.ConnectorID]; ok {
			row.OpenURL = larkChatOpenURL(conn, c)
		}
		if row.Kind == protocol.IntegrationKindDM {
			if hint := linked[c.ConnectorID+"|"+strings.TrimSpace(c.Meta.SenderOpenID)]; hint != "" && hint != row.Name {
				row.LinkedUserName = hint
			}
		}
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
					Title:                 row.Name,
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
			} else if st == protocol.ThreadStatusIdle && completed[t.LastTurnID] {
				row.CompletedCrewCount++
				finishedThreads = append(finishedThreads, protocol.IntegrationActiveThread{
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
	sort.SliceStable(finishedThreads, func(i, j int) bool {
		return finishedThreads[i].LastActivityAt > finishedThreads[j].LastActivityAt
	})
	return out, integrationWork{active: activeThreads, finished: finishedThreads}, nil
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
	if m.Direction == "in" {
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
	backfilled := s.backfillConversationProfiles(ctx, connByID, []protocol.ExternalConversation{conv})
	rows, _, err := s.integrationRows(ctx, bot, connByID, backfilled, s.callerUserID(r))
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
		if th, err := s.db.GetThread(ctx, conv.ThreadID); err == nil && s.canAccessThread(auth.FromContext(ctx), th) {
			if s.coordinator != nil && s.coordinator.IsTurnActive(th.ID) && th.Status == protocol.ThreadStatusIdle {
				th.Status = protocol.ThreadStatusRunning
			}
			if th.TitleSource == "auto" {
				th.Title = convRow.Name
			}
			detail.Thread = &th
			if previews, err := s.db.ListLatestThreadPreviews(ctx, th.WorkspaceID); err == nil {
				detail.ThreadPreview = truncatePreview(previews[th.ID], 280)
			}
			if crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: th.WorkspaceID, OriginThreadID: th.ID, ViewerUserID: s.callerUserID(r), Limit: 100}); err == nil {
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

// PATCH /api/connectors/conversations/{id}: mute, pause, mark read. Anyone who sees the
// captain may mark a conversation read; muting and pausing change what the captain does and
// what the owner hears, so they need the right to manage its chat connections (TON-133 L7).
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
	conv, bot, ok := s.loadConversationForCaller(w, r)
	if !ok {
		return
	}
	if (in.Muted != nil || in.Paused != nil) && !s.requireConnectorManager(w, r, bot.ID) {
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
// see that captain (TON-133). A turn token instead must answer that conversation itself (or be
// its captain's thread or crew, see turnMaySpeakIn), whoever the turn acts for.
func (s *Server) loadConversationForCaller(w http.ResponseWriter, r *http.Request) (protocol.ExternalConversation, protocol.Thread, bool) {
	notFound := func() (protocol.ExternalConversation, protocol.Thread, bool) {
		writeError(w, http.StatusNotFound, "not_found", "conversation not found")
		return protocol.ExternalConversation{}, protocol.Thread{}, false
	}
	conv, err := s.db.GetExternalConversation(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		handleDBError(w, err, "conversation not found")
		return protocol.ExternalConversation{}, protocol.Thread{}, false
	}
	c, err := s.db.GetConnector(r.Context(), conv.ConnectorID)
	if err != nil || c.WorkspaceID != s.callerWorkspaceID(r) {
		return notFound()
	}
	botID := firstNonBlank(c.BotID, conv.ThreadID)
	if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn {
		bot, err := s.db.GetThread(r.Context(), botID)
		if err != nil || bot.WorkspaceID != c.WorkspaceID || !s.turnMaySpeakIn(r.Context(), p, conv) {
			s.auditDenied(r, p, "turn token outside its own conversation")
			return notFound()
		}
		return conv, bot, true
	}
	bot, ok := s.loadAccessibleThread(w, r, botID)
	if !ok {
		return protocol.ExternalConversation{}, protocol.Thread{}, false
	}
	return conv, bot, true
}
