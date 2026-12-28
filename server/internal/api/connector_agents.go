package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type workspaceOwnerProfile struct {
	Name      string
	AvatarURL string
}

// workspaceOwnerProfiles batch-loads workspace-scoped member display names and avatars so
// CaptainCard responses never perform N+1 queries or leak users outside the workspace.
func (s *Server) workspaceOwnerProfiles(ctx context.Context, workspaceID string) map[string]workspaceOwnerProfile {
	if s.db == nil {
		return nil
	}
	members, err := s.db.ListWorkspaceMembers(ctx, workspaceID)
	if err != nil || len(members) == 0 {
		return nil
	}
	out := make(map[string]workspaceOwnerProfile, len(members))
	for _, m := range members {
		id := strings.TrimSpace(m.UserID)
		if id == "" {
			continue
		}
		out[id] = workspaceOwnerProfile{
			Name:      strings.TrimSpace(m.Name),
			AvatarURL: strings.TrimSpace(m.AvatarURL),
		}
	}
	return out
}

func applyCaptainOwnerProfile(card *protocol.CaptainCard, owners map[string]workspaceOwnerProfile) {
	if card == nil || len(owners) == 0 {
		return
	}
	if p, ok := owners[strings.TrimSpace(card.CreatedByUserID)]; ok {
		card.OwnerName = p.Name
		card.OwnerAvatarURL = p.AvatarURL
	}
}

func parseCreateCaptainKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case protocol.CaptainKindConnector:
		return protocol.CaptainKindConnector, nil
	default:
		return "", errors.New(`captainKind must be "" or "connector"`)
	}
}

func parseListCaptainsKindFilter(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", true
	case "connector":
		return protocol.CaptainKindConnector, true
	case "regular", "captain":
		return "regular", true
	case "workstream":
		return protocol.CaptainKindWorkstream, true
	case "all":
		return "all", true
	default:
		return "", false
	}
}

// resolveCreateCaptainRuntime validates and resolves (targetID, machineID, runOn) for POST /api/bots.
// When runOn or captainKind="connector" is specified, it applies explicit Cloud vs device rules.
// When neither is set for a regular captain, it preserves the existing project/local fallback.
func (s *Server) resolveCreateCaptainRuntime(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	wsID, captainKind, rawRunOn, rawTargetID, rawMachineID, projectID string,
) (string, string, string, bool) {
	runOn := strings.ToLower(strings.TrimSpace(rawRunOn))
	targetID := strings.TrimSpace(rawTargetID)
	machineID := strings.TrimSpace(rawMachineID)

	if runOn != "" && runOn != "cloud" && runOn != "target" {
		writeError(w, http.StatusBadRequest, "validation_error", "runOn must be cloud or target")
		return "", "", "", false
	}
	if runOn == "cloud" {
		if targetID != "" || machineID != "" {
			writeError(w, http.StatusBadRequest, "validation_error", "runOn cloud takes no targetId or machineId")
			return "", "", "", false
		}
		ct, ok := s.cloudTargetFor(ctx, w, r, wsID)
		if !ok {
			return "", "", "", false
		}
		return ct, "", "cloud", true
	}
	if machineID != "" {
		mt, ok := s.machineTargetForThread(ctx, w, r, machineID)
		if !ok {
			return "", "", "", false
		}
		if targetID != "" && targetID != mt {
			writeError(w, http.StatusBadRequest, "validation_error", "targetId does not belong to machineId")
			return "", "", "", false
		}
		targetID = mt
	}
	if targetID != "" {
		if isCloudTargetID(targetID) {
			if runOn == "target" {
				writeError(w, http.StatusBadRequest, "validation_error", "runOn target requires a device target")
				return "", "", "", false
			}
			if targetID != db.CloudTargetID(wsID) {
				writeError(w, http.StatusNotFound, "not_found", "target not found")
				return "", "", "", false
			}
			ct, ok := s.cloudTargetFor(ctx, w, r, wsID)
			if !ok {
				return "", "", "", false
			}
			return ct, "", "cloud", true
		}
		if !s.callerMayAccessTarget(r, targetID) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return "", "", "", false
		}
		if machineID == "" && s.db != nil {
			if tgt, err := s.db.GetTarget(ctx, targetID); err == nil {
				machineID = tgt.MachineID
			}
		}
		resolvedRunOn := runOn
		if resolvedRunOn == "" && captainKind == protocol.CaptainKindConnector {
			resolvedRunOn = "target"
		}
		return targetID, machineID, resolvedRunOn, true
	}
	if runOn == "target" {
		writeError(w, http.StatusBadRequest, "validation_error", "choose a device or machine target")
		return "", "", "", false
	}

	// No explicit targetId/machineId/runOn: inherit from project if provided.
	if strings.TrimSpace(projectID) != "" && s.db != nil {
		if proj, err := s.db.GetProject(ctx, projectID); err == nil && strings.TrimSpace(proj.TargetID) != "" {
			targetID = strings.TrimSpace(proj.TargetID)
		}
	}
	if targetID == "" {
		if captainKind == protocol.CaptainKindConnector && s.cloudOn(ctx) {
			ct, ok := s.cloudTargetFor(ctx, w, r, wsID)
			if !ok {
				return "", "", "", false
			}
			return ct, "", "cloud", true
		}
		targetID = db.DefaultLocalTargetID
	}
	if isCloudTargetID(targetID) {
		if targetID != db.CloudTargetID(wsID) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return "", "", "", false
		}
		ct, ok := s.cloudTargetFor(ctx, w, r, wsID)
		if !ok {
			return "", "", "", false
		}
		return ct, "", "cloud", true
	}
	if !s.callerMayAccessTarget(r, targetID) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return "", "", "", false
	}
	resolvedRunOn := ""
	if captainKind == protocol.CaptainKindConnector {
		resolvedRunOn = "target"
	}
	return targetID, machineID, resolvedRunOn, true
}

func (s *Server) resolveCreateCaptainVisibility(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	wsID, rawVisibility, projectID string,
) (string, bool) {
	vis := strings.ToLower(strings.TrimSpace(rawVisibility))
	if vis == "" {
		return "", true
	}
	if vis != "workspace" && vis != "private" {
		writeError(w, http.StatusBadRequest, "validation_error", `visibility must be "workspace" or "private"`)
		return "", false
	}
	if vis == "private" && s.db != nil {
		ws, err := s.db.GetWorkspace(ctx, wsID)
		if err != nil {
			handleDBError(w, err, "workspace policy unavailable")
			return "", false
		}
		if !ws.AllowPrivateThreads {
			writeError(w, http.StatusForbidden, "forbidden", "private threads are disabled in this workspace")
			return "", false
		}
	}
	if vis == "workspace" && s.refuseOnlyYouSharing(ctx, w, projectID, true) {
		return "", false
	}
	return vis, true
}

// listConnectorAgentCards builds CaptainCard rows for managed connector agents (`captain_kind='connector'`)
// visible to viewerUserID, using the same live telemetry, target names, and owner profiles as FleetSummary.
func (s *Server) listConnectorAgentCards(ctx context.Context, workspaceID, viewerUserID string) ([]protocol.CaptainCard, error) {
	if s.db == nil {
		return []protocol.CaptainCard{}, nil
	}
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	allThreads, err := s.db.ListThreads(ctx, db.ThreadFilter{
		WorkspaceID:     workspaceID,
		ViewerUserID:    viewerUserID,
		IncludeArchived: false,
		Limit:           500,
	})
	if err != nil {
		return nil, err
	}
	if s.coordinator != nil {
		for i := range allThreads {
			if allThreads[i].Status == protocol.ThreadStatusIdle && s.coordinator.IsTurnActive(allThreads[i].ID) {
				allThreads[i].Status = protocol.ThreadStatusRunning
			}
		}
	}
	s.hidePersonalRoutes(ctx, viewerUserID, allThreads, nil, nil)
	targets, _ := s.db.ListTargets(ctx, workspaceID)
	targetNames := make(map[string]string, len(targets))
	for _, tgt := range s.visibleTargets(ctx, auth.Principal{WorkspaceID: workspaceID, UserID: viewerUserID}, targets) {
		targetNames[tgt.ID] = tgt.Name
	}
	owners := s.workspaceOwnerProfiles(ctx, workspaceID)
	previews, _ := s.db.ListLatestThreadPreviews(ctx, workspaceID)

	type crewStats struct {
		total    int
		open     int
		needsYou bool
	}
	crewByCaptain := make(map[string]*crewStats)
	for _, t := range allThreads {
		if t.CaptainID == "" {
			continue
		}
		st := crewByCaptain[t.CaptainID]
		if st == nil {
			st = &crewStats{}
			crewByCaptain[t.CaptainID] = st
		}
		st.total++
		if t.Status != protocol.ThreadStatusIdle && t.Status != protocol.ThreadStatusArchived {
			st.open++
		}
		if threadNeedsAttention(t.Status) {
			st.needsYou = true
		}
	}

	cards := make([]protocol.CaptainCard, 0)
	for _, t := range allThreads {
		if !protocol.IsConnectorAgent(t) {
			continue
		}
		cardPreview := truncatePreview(previews[t.ID], 140)
		if cardPreview == "" {
			cardPreview = truncatePreview(t.CaptainDescription, 140)
		}
		tName := strings.TrimSpace(targetNames[t.TargetID])
		if tName == "" && (isCloudTargetID(t.TargetID) || t.RunOn == "cloud") {
			tName = "Cloud"
		}
		card := protocol.CaptainCard{
			Thread:     t,
			TargetName: tName,
			NeedsYou:   threadNeedsAttention(t.Status),
			Preview:    cardPreview,
		}
		if cs := crewByCaptain[t.ID]; cs != nil {
			card.CrewCount = cs.total
			card.OpenCrewCount = cs.open
			if cs.needsYou {
				card.NeedsYou = true
			}
		}
		applyCaptainOwnerProfile(&card, owners)
		cards = append(cards, card)
	}
	return cards, nil
}

// enrichConnectorView populates read-only managed agent summary fields and conversation count on a masked Connector.
func (s *Server) enrichConnectorView(
	out *protocol.Connector,
	bot protocol.Thread,
	hasBot bool,
	targetNames map[string]string,
	convCounts map[string]int,
) {
	if out == nil {
		return
	}
	if len(convCounts) > 0 {
		out.ConversationCount = convCounts[out.ID]
	}
	if out.IsWorkstreamsScope() || !hasBot || bot.ID == "" {
		return
	}
	out.AgentTitle = bot.Title
	out.AgentAvatar = bot.CaptainAvatar
	runOn := strings.TrimSpace(bot.RunOn)
	if runOn == "" {
		if isCloudTargetID(bot.TargetID) {
			runOn = "cloud"
		} else {
			runOn = "target"
		}
	}
	out.AgentRunOn = runOn
	tName := strings.TrimSpace(targetNames[bot.TargetID])
	if tName == "" && (isCloudTargetID(bot.TargetID) || runOn == "cloud") {
		tName = "Cloud"
	}
	out.AgentTargetName = tName
	out.AgentModelKey = bot.ModelKey
	out.AgentHarness = bot.Harness
	status := bot.Status
	if status == protocol.ThreadStatusIdle && s.coordinator != nil && s.coordinator.IsTurnActive(bot.ID) {
		status = protocol.ThreadStatusRunning
	}
	out.AgentStatus = status
}

func (s *Server) visibleTargetNamesForPrincipal(ctx context.Context, p auth.Principal, workspaceID string) map[string]string {
	if s.db == nil {
		return nil
	}
	targets, err := s.db.ListTargets(ctx, workspaceID)
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(targets))
	for _, tgt := range s.visibleTargets(ctx, p, targets) {
		out[tgt.ID] = tgt.Name
	}
	return out
}

// connectorView masks a connector for the caller, sets canManage, and attaches bound agent summary metadata.
func (s *Server) connectorView(r *http.Request, c protocol.Connector) protocol.Connector {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	out := c.Masked()
	out.CanManage = s.canManageConnector(ctx, p, c.BotID)
	convCounts, _ := s.db.CountExternalConversationsByConnector(ctx, c.WorkspaceID)
	if !c.IsWorkstreamsScope() && strings.TrimSpace(c.BotID) != "" {
		if bot, err := s.db.GetThread(ctx, c.BotID); err == nil && bot.WorkspaceID == c.WorkspaceID {
			targetNames := s.visibleTargetNamesForPrincipal(ctx, p, c.WorkspaceID)
			s.enrichConnectorView(&out, bot, true, targetNames, convCounts)
			return out
		}
	}
	s.enrichConnectorView(&out, protocol.Thread{}, false, nil, convCounts)
	return out
}

// connectorIDsForBot returns all connector IDs bound to botID before bot deletion cascades them in DB,
// so the server can cleanly stop their live runners afterward.
func (s *Server) connectorIDsForBot(ctx context.Context, workspaceID, botID string) []string {
	if s.db == nil || strings.TrimSpace(botID) == "" {
		return nil
	}
	list, err := s.db.ListConnectors(ctx, workspaceID)
	if err != nil {
		return nil
	}
	var ids []string
	for _, c := range list {
		if c.BotID == botID {
			ids = append(ids, c.ID)
		}
	}
	return ids
}
