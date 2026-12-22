package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func (s *Server) handleListTargetSkills(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tgtCfg, err := s.db.GetTarget(r.Context(), id)
	if err != nil || tgtCfg.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
		writeMachineAsleep(w)
		return
	}
	var rt node.NodeRuntime
	var ok bool
	if tgtCfg.Kind == protocol.TargetKindCloud {
		rt, tgtCfg, ok = s.targetRuntimeFor(r, tgtCfg)
		if !ok {
			writeSandboxNotRunning(w, s.cloudNotReadyReason(r))
			return
		}
	} else if rt, ok = s.resolveNodeRuntime(tgtCfg.NodeID); !ok {
		writeError(w, http.StatusServiceUnavailable, "node_offline", "Your device is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return
	}

	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = tgtCfg.DefaultCwd
	}
	harnessID := protocol.HarnessID(strings.TrimSpace(r.URL.Query().Get("harness")))

	skills, err := target.DiscoverSkills(r.Context(), execTarget, cwd, harnessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_skills_failed", err.Error())
		return
	}
	if skills == nil {
		skills = []protocol.SkillEntry{}
	}

	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))); q != "" {
		filtered := make([]protocol.SkillEntry, 0, len(skills))
		for _, sk := range skills {
			if strings.Contains(strings.ToLower(sk.Name), q) ||
				strings.Contains(strings.ToLower(sk.Description), q) {
				filtered = append(filtered, sk)
			}
		}
		skills = filtered
	}

	writeJSON(w, http.StatusOK, skills)
}

// LocalSkillCandidate is a skill discovered on the user's machine (~/.claude/skills, ~/.codex/skills, ~/.agents/skills).
type LocalSkillCandidate struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Source      string            `json:"source"` // "claude-code" | "codex" | "agents"
	Path        string            `json:"path,omitempty"`
	Content     string            `json:"content"`
	Files       map[string]string `json:"files,omitempty"`
}

// LocalMCPCandidate is an MCP server discovered from local Claude Code (~/.claude.json, ~/.claude/settings.json)
// or Codex (~/.codex/config.toml).
type LocalMCPCandidate struct {
	Name      string            `json:"name"`
	Source    string            `json:"source"` // "claude-code" | "codex"
	Transport string            `json:"transport"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	URL       string            `json:"url,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
}

func (s *Server) handleListWorkspaceSkills(w http.ResponseWriter, r *http.Request) {
	ws := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	list, err := s.db.ListWorkspaceSkillsForUser(r.Context(), ws, uid)
	if err != nil {
		handleDBError(w, err, "list skills failed")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleImportWorkspaceSkills(w http.ResponseWriter, r *http.Request) {
	ws := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	var in struct {
		Scope  string                `json:"scope"` // "workspace" | "personal"
		Skills []LocalSkillCandidate `json:"skills"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// TON-126: workspace skills are synced into every member's turns, so only admins import
	// them. A member's import without a scope lands in their personal library.
	scope, ok := s.importScopeForCaller(w, r, in.Scope)
	if !ok {
		return
	}
	imported := make([]protocol.WorkspaceSkill, 0, len(in.Skills))
	for _, sk := range in.Skills {
		name := strings.TrimSpace(sk.Name)
		if name == "" || strings.TrimSpace(sk.Content) == "" {
			continue
		}
		owner := ""
		if scope == "personal" {
			owner = uid
		}
		saved, err := s.db.UpsertWorkspaceSkill(r.Context(), protocol.WorkspaceSkill{
			WorkspaceID: ws,
			OwnerUserID: owner,
			Scope:       scope,
			Name:        name,
			Description: strings.TrimSpace(sk.Description),
			Source:      strings.TrimSpace(sk.Source),
			Content:     sk.Content,
			Files:       sk.Files,
			Enabled:     true,
		})
		if err == nil {
			imported = append(imported, saved)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": len(imported),
		"skills":   imported,
	})
}

func (s *Server) handleUpdateWorkspaceSkill(w http.ResponseWriter, r *http.Request) {
	ws := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	cur, err := s.db.GetWorkspaceSkill(r.Context(), id)
	if err != nil || cur.WorkspaceID != ws {
		writeError(w, http.StatusNotFound, "not_found", "skill not found")
		return
	}
	if cur.Scope == "personal" && cur.OwnerUserID != "" && cur.OwnerUserID != uid {
		writeError(w, http.StatusNotFound, "not_found", "skill not found")
		return
	}
	if cur.Scope != "personal" && !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	var in struct {
		Enabled     *bool   `json:"enabled"`
		Scope       *string `json:"scope"`
		Description *string `json:"description"`
		Content     *string `json:"content"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Scope != nil {
		next := strings.TrimSpace(*in.Scope)
		if next != "personal" && next != "workspace" {
			writeError(w, http.StatusBadRequest, "validation_error", "scope must be personal or workspace")
			return
		}
		// Sharing a personal skill with the workspace puts it in every member's turns (TON-126).
		if next != cur.Scope && !s.requireWorkspaceConfigAdmin(w, r) {
			return
		}
		// A shared skill has no owner, so making it personal would orphan it (nobody could see or
		// remove it): delete it, or import it again as personal.
		if next == "personal" && cur.Scope != "personal" {
			writeError(w, http.StatusBadRequest, "validation_error", "a shared skill can't become personal; remove it or import your own copy")
			return
		}
		in.Scope = &next
	}
	updated, err := s.db.UpdateWorkspaceSkill(r.Context(), id, in.Enabled, in.Scope, in.Description, in.Content)
	if err != nil {
		handleDBError(w, err, "skill not found")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteWorkspaceSkill(w http.ResponseWriter, r *http.Request) {
	ws := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	cur, err := s.db.GetWorkspaceSkill(r.Context(), id)
	if err != nil || cur.WorkspaceID != ws {
		writeError(w, http.StatusNotFound, "not_found", "skill not found")
		return
	}
	if cur.Scope == "personal" && cur.OwnerUserID != "" && cur.OwnerUserID != uid {
		writeError(w, http.StatusNotFound, "not_found", "skill not found")
		return
	}
	if cur.Scope != "personal" && !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	if err := s.db.DeleteWorkspaceSkill(r.Context(), id); err != nil {
		handleDBError(w, err, "skill not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleImportMCPServers(w http.ResponseWriter, r *http.Request) {
	ws := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	var in struct {
		Scope   string              `json:"scope"` // "workspace" | "personal"
		Servers []LocalMCPCandidate `json:"servers"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// TON-126: same rule as POST /mcp-servers (a shared server's command runs in every member's turns).
	scope, ok := s.importScopeForCaller(w, r, in.Scope)
	if !ok {
		return
	}
	existing, _ := s.db.ListMCPServersForUser(r.Context(), ws, uid, "")
	seen := make(map[string]bool, len(existing))
	for _, e := range existing {
		seen[strings.ToLower(strings.TrimSpace(e.Name))] = true
	}
	imported := make([]protocol.MCPServer, 0, len(in.Servers))
	for _, srv := range in.Servers {
		name := strings.TrimSpace(srv.Name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		transport := strings.TrimSpace(srv.Transport)
		if transport == "" {
			if strings.TrimSpace(srv.URL) != "" {
				transport = "http"
			} else {
				transport = "stdio"
			}
		}
		owner := ""
		if scope == "personal" {
			owner = uid
		}
		created, err := s.db.CreateMCPServer(r.Context(), protocol.MCPServer{
			WorkspaceID: ws,
			OwnerUserID: owner,
			Name:        name,
			Transport:   transport,
			Scope:       scope,
			Command:     strings.TrimSpace(srv.Command),
			Args:        srv.Args,
			Env:         srv.Env,
			URL:         strings.TrimSpace(srv.URL),
			Headers:     srv.Headers,
			Enabled:     true,
		})
		if err == nil {
			seen[strings.ToLower(name)] = true
			imported = append(imported, created)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": len(imported),
		"servers":  imported,
	})
}

// importScopeForCaller picks the scope of a skills or MCP import: "personal" (or "user") is the
// caller's own library; "workspace" needs an admin (403 otherwise). An empty scope keeps the old
// default, workspace, for admins and becomes personal for everyone else.
func (s *Server) importScopeForCaller(w http.ResponseWriter, r *http.Request, rawScope string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(rawScope)) {
	case "personal", "user":
		return "personal", true
	case "":
		if s.canChangeWorkspaceConfig(auth.FromContext(r.Context())) {
			return "workspace", true
		}
		return "personal", true
	case "workspace":
		if !s.requireWorkspaceConfigAdmin(w, r) {
			return "", false
		}
		return "workspace", true
	}
	writeError(w, http.StatusBadRequest, "validation_error", "scope must be personal or workspace")
	return "", false
}

// POST /api/skills/discover-local scans ~/.claude/skills, ~/.codex/skills, ~/.agents/skills
// and local Claude/Codex MCP configs when running in local mode (or via the user's own paired node).
// In remote multi-tenant mode without a paired local node, returns desktopRequired=true so Web UI
// shows a "Desktop only" prompt while Desktop scans locally over IPC.
func (s *Server) handleDiscoverLocalSkillsAndMCP(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode == "jwt" && !s.cfg.EmbeddedLocalNode {
		writeJSON(w, http.StatusOK, map[string]any{
			"desktopRequired": true,
			"skills":          []LocalSkillCandidate{},
			"mcpServers":      []LocalMCPCandidate{},
		})
		return
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"desktopRequired": false,
			"skills":          []LocalSkillCandidate{},
			"mcpServers":      []LocalMCPCandidate{},
		})
		return
	}
	skills, mcps := scanLocalSkillsAndMCP(r.Context(), home)
	writeJSON(w, http.StatusOK, map[string]any{
		"desktopRequired": false,
		"skills":          skills,
		"mcpServers":      mcps,
	})
}

func scanLocalSkillsAndMCP(_ context.Context, home string) ([]LocalSkillCandidate, []LocalMCPCandidate) {
	roots := []struct {
		source string
		dir    string
	}{
		{source: "claude-code", dir: filepath.Join(home, ".claude", "skills")},
		{source: "codex", dir: filepath.Join(home, ".codex", "skills")},
		{source: "agents", dir: filepath.Join(home, ".agents", "skills")},
	}
	byName := map[string]LocalSkillCandidate{}
	for _, root := range roots {
		entries, err := os.ReadDir(root.dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			skillDir := filepath.Join(root.dir, ent.Name())
			info, err := os.Stat(skillDir)
			if err != nil || !info.IsDir() {
				continue
			}
			skillFile := filepath.Join(skillDir, "SKILL.md")
			raw, err := os.ReadFile(skillFile)
			if err != nil || len(raw) == 0 || len(raw) > 256<<10 {
				continue
			}
			content := string(raw)
			name, desc := parseSkillFrontmatter(ent.Name(), content)
			if _, exists := byName[strings.ToLower(name)]; exists {
				continue
			}
			byName[strings.ToLower(name)] = LocalSkillCandidate{
				Name:        name,
				Description: desc,
				Source:      root.source,
				Path:        skillFile,
				Content:     content,
			}
		}
	}
	skills := make([]LocalSkillCandidate, 0, len(byName))
	for _, sk := range byName {
		skills = append(skills, sk)
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })

	mcps := make([]LocalMCPCandidate, 0)
	seenMCP := map[string]bool{}
	for _, cfgPath := range []string{
		filepath.Join(home, ".claude.json"),
		filepath.Join(home, ".claude", "settings.json"),
	} {
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			continue
		}
		var doc struct {
			MCPServers map[string]struct {
				Type    string            `json:"type"`
				Command string            `json:"command"`
				Args    []string          `json:"args"`
				URL     string            `json:"url"`
				Env     map[string]string `json:"env"`
				Headers map[string]string `json:"headers"`
			} `json:"mcpServers"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		for name, srv := range doc.MCPServers {
			low := strings.ToLower(strings.TrimSpace(name))
			if low == "" || seenMCP[low] {
				continue
			}
			seenMCP[low] = true
			tr := strings.TrimSpace(srv.Type)
			if tr == "" {
				if srv.URL != "" {
					tr = "http"
				} else {
					tr = "stdio"
				}
			}
			mcps = append(mcps, LocalMCPCandidate{
				Name:      name,
				Source:    "claude-code",
				Transport: tr,
				Command:   srv.Command,
				Args:      srv.Args,
				URL:       srv.URL,
				Env:       srv.Env,
				Headers:   srv.Headers,
			})
		}
	}
	sort.Slice(mcps, func(i, j int) bool { return mcps[i].Name < mcps[j].Name })
	return skills, mcps
}

func parseSkillFrontmatter(fallbackName, content string) (name, desc string) {
	name = fallbackName
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "---") {
		return name, ""
	}
	rest := strings.TrimPrefix(trimmed, "---")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return name, ""
	}
	fm := rest[:end]
	for _, line := range strings.Split(fm, "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, ":"); ok {
			k = strings.TrimSpace(strings.ToLower(k))
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			switch k {
			case "name":
				if v != "" {
					name = v
				}
			case "description":
				if v != "" && desc == "" {
					desc = v
				}
			}
		}
	}
	return name, desc
}
