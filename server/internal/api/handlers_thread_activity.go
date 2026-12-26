package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness/claudeevents"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	activityPromptMax = 300
	activityTextMax   = 400
	activityStepMax   = 100
	activityTodoMax   = 20
	activityIssueMax  = 5
)

// loadAccessibleThreadRef is loadAccessibleThread for a thread id or a workspace short code
// (TH-12), with the same workspace and private-visibility checks (404 on any mismatch).
func (s *Server) loadAccessibleThreadRef(w http.ResponseWriter, r *http.Request, ref string) (protocol.Thread, bool) {
	ref = strings.TrimSpace(ref)
	th, err := s.db.GetThreadByIDOrCode(r.Context(), s.callerWorkspaceID(r), ref)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return protocol.Thread{}, false
	}
	if !s.canAccessThread(auth.FromContext(r.Context()), th) {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return protocol.Thread{}, false
	}
	return th, true
}

// handleGetThreadActivity is GET /api/threads/{id}/activity (`ton threads peek`): a compact
// summary of what a thread is doing now. {id} may be a thread id or code (TH-12). It reads the
// latest turn only, never tool outputs, and finds the branch PR without calling GitHub.
func (s *Server) handleGetThreadActivity(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadAccessibleThreadRef(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	act, err := s.buildThreadActivity(r.Context(), s.threadForViewer(r, th), 5)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	writeJSON(w, http.StatusOK, act)
}

func (s *Server) buildThreadActivity(ctx context.Context, th protocol.Thread, stepLimit int) (protocol.ThreadActivity, error) {
	src, err := s.db.GetThreadActivitySource(ctx, th.ID, stepLimit)
	if err != nil {
		return protocol.ThreadActivity{}, err
	}
	live := false
	if s.coordinator != nil && s.coordinator.ActiveTurnID(th.ID) != "" {
		live = true
		if th.Status == protocol.ThreadStatusIdle {
			th.Status = protocol.ThreadStatusRunning
		}
	}
	act := protocol.ThreadActivity{
		ThreadID:       th.ID,
		Code:           th.Code,
		Title:          th.Title,
		Status:         th.Status,
		LiveActive:     live,
		NeedsYou:       threadNeedsAttention(th.Status),
		Role:           threadRole(th),
		CaptainID:      th.CaptainID,
		Harness:        th.Harness,
		ModelKey:       th.ModelKey,
		ProjectID:      th.ProjectID,
		Branch:         th.Branch,
		WorktreePath:   th.WorktreePath,
		Cwd:            th.Cwd,
		TurnCount:      src.TurnCount,
		LastActivityAt: th.LastActivityAt,
		LastText:       truncatePreview(src.LastText, activityTextMax),
	}
	if th.CaptainID != "" && !th.IsCaptain {
		if capTh, cErr := s.db.GetThread(ctx, th.CaptainID); cErr == nil {
			act.CaptainCode = capTh.Code
		}
	}
	if src.Turn != nil {
		act.Turn = activityTurn(*src.Turn, live, time.Now())
	}
	for _, step := range src.Steps {
		act.Steps = append(act.Steps, protocol.ThreadActivityStep{
			Tool:    step.ToolName,
			Summary: activityStepSummary(step.ToolName, withPartialInput(step.Input, step.Partial), step.Paths),
			Status:  step.Status,
		})
	}
	act.Todos = parseActivityTodos(src.TodoInput)
	for _, p := range src.Pending {
		act.Pending = append(act.Pending, activityPending(p))
	}
	act.Tasks = src.Tasks

	var issuePR *protocol.ThreadActivityPR
	if issues, iErr := s.db.ListIssuesForThread(ctx, th.WorkspaceID, th.ID); iErr == nil {
		// Assigned before linked, open before done/cancelled.
		rank := func(iss protocol.Issue) int {
			r := 0
			if iss.AssignedThreadID != th.ID {
				r += 2
			}
			if iss.Status == protocol.IssueStatusDone || iss.Status == protocol.IssueStatusCancelled {
				r++
			}
			return r
		}
		sort.SliceStable(issues, func(i, j int) bool { return rank(issues[i]) < rank(issues[j]) })
		for i, iss := range issues {
			if i < activityIssueMax {
				act.Issues = append(act.Issues, protocol.ThreadActivityIssue{
					Code: iss.Code, Title: truncatePreview(iss.Title, 120), Status: iss.Status,
					Assigned: iss.AssignedThreadID == th.ID,
				})
			}
			// Only the PR of open work it is assigned: a finished issue's PR is history.
			if issuePR == nil && rank(iss) == 0 {
				for k := len(iss.Links) - 1; k >= 0; k-- {
					if l := iss.Links[k]; l.Kind == protocol.IssueLinkPR && strings.TrimSpace(l.PRURL) != "" {
						issuePR = &protocol.ThreadActivityPR{Number: l.PRNumber, URL: l.PRURL}
						break
					}
				}
			}
		}
	}
	if pr := s.cachedBranchPR(ctx, th); pr != nil {
		act.PR = pr
	} else {
		act.PR = issuePR
	}
	return act, nil
}

func threadRole(th protocol.Thread) string {
	switch {
	case th.IsCaptain:
		return "bot"
	case th.CaptainID != "":
		return "crew"
	default:
		return "standalone"
	}
}

func activityTurn(t protocol.TurnRecord, live bool, now time.Time) *protocol.ThreadActivityTurn {
	out := &protocol.ThreadActivityTurn{
		ID:          t.ID,
		Index:       t.TurnIndex,
		Status:      t.Status,
		StartedAt:   t.StartedAt,
		CompletedAt: t.CompletedAt,
		DurationMS:  t.DurationMS,
		Prompt:      truncatePreview(t.UserMessage, activityPromptMax),
		From:        messageSourceLabel(t.Source),
		Error:       truncatePreview(t.ErrorMessage, 200),
	}
	if live && t.Status != protocol.TurnStatusRunning && t.Status != protocol.TurnStatusQueued {
		out.Status = protocol.TurnStatusRunning
		out.CompletedAt = ""
	}
	started, err := time.Parse(time.RFC3339Nano, t.StartedAt)
	switch {
	case out.Status == protocol.TurnStatusRunning || out.Status == protocol.TurnStatusQueued:
		if err == nil {
			out.ElapsedMS = now.Sub(started).Milliseconds()
		}
	case t.DurationMS != nil:
		out.ElapsedMS = *t.DurationMS
	case err == nil && t.CompletedAt != "":
		if done, dErr := time.Parse(time.RFC3339Nano, t.CompletedAt); dErr == nil {
			out.ElapsedMS = done.Sub(started).Milliseconds()
		}
	}
	if out.ElapsedMS < 0 {
		out.ElapsedMS = 0
	}
	return out
}

// messageSourceLabel names who sent a turn's prompt when it was not the owner.
func messageSourceLabel(src *protocol.MessageSource) string {
	if src == nil {
		return ""
	}
	switch src.Kind {
	case protocol.MessageSourceThread:
		if src.ThreadCode != "" {
			return src.ThreadCode
		}
		return "another thread"
	case protocol.MessageSourceCrewUpdate:
		return "crew update"
	case protocol.MessageSourceIssueComment:
		if src.IssueCode != "" {
			return "comment on " + src.IssueCode
		}
		return "issue comment"
	case protocol.MessageSourceConnector:
		if src.Via != "" {
			return src.Via
		}
		return "connector"
	case protocol.MessageSourceAutomation:
		if src.AutomationName != "" {
			return "automation " + src.AutomationName
		}
		return "automation"
	case protocol.MessageSourceTimer:
		return "reminder"
	case protocol.MessageSourceRestart:
		return "server restart"
	case protocol.MessageSourcePullRequest:
		return "pull request " + src.Title
	case protocol.MessageSourceFlow:
		if src.Title != "" {
			return "idle flow steps " + src.Title
		}
		return "idle flow steps"
	case protocol.MessageSourceOutcome:
		lead := "outcome · "
		if src.AutomationID != "" || src.WakeupID != "" {
			lead = "outcome check "
		}
		if src.Metric != "" {
			return lead + src.Metric
		}
		return strings.TrimSpace(strings.TrimSuffix(lead, " · "))
	}
	return string(src.Kind)
}

// activityStepSummary renders a tool call as "Tool: target" (`Bash: go test ./...`,
// `Edit: router.go`), whatever the harness.
func activityStepSummary(toolName string, input map[string]any, paths []string) string {
	name := strings.TrimSpace(toolName)
	if name == "" {
		name = "Tool"
	}
	if len(paths) > 0 {
		names := make([]string, 0, 3)
		for i, p := range paths {
			if i >= 3 {
				break
			}
			names = append(names, baseName(p))
		}
		summary := name + ": " + strings.Join(names, ", ")
		if len(paths) > 3 {
			summary += fmt.Sprintf(" (+%d)", len(paths)-3)
		}
		return truncatePreview(summary, activityStepMax)
	}
	if input == nil {
		input = map[string]any{}
	}
	// Codex sends argv arrays; ToolActivity reads strings.
	if parts, ok := input["command"].([]any); ok {
		words := make([]string, 0, len(parts))
		for _, p := range parts {
			words = append(words, fmt.Sprint(p))
		}
		input["command"] = strings.Join(words, " ")
	}
	return claudeevents.ToolActivity(name, input)
}

// activityDetailKeys are the input fields a step summary reads (see claudeevents.ToolActivity).
var activityDetailKeys = []string{"command", "cmd", "file_path", "filePath", "notebook_path", "path", "pattern", "description", "query", "url", "summary", "to"}

// partialFieldRe matches `"key": "value` in the head of a streamed (possibly cut off) JSON input.
var partialFieldRe = regexp.MustCompile(`"([A-Za-z_]+)"\s*:\s*"((?:[^"\\]|\\.)*)`)

// withPartialInput fills a tool input that only has its streamed `_partialInput` (the call is
// still being written) with the fields the summary needs, read from that partial JSON.
func withPartialInput(input map[string]any, partial string) map[string]any {
	partial = strings.TrimSpace(partial)
	if partial == "" {
		return input
	}
	for _, k := range activityDetailKeys {
		if v, ok := input[k]; ok && v != nil && fmt.Sprint(v) != "" {
			return input
		}
	}
	out := make(map[string]any, len(input)+2)
	for k, v := range input {
		out[k] = v
	}
	var full map[string]any
	if json.Unmarshal([]byte(partial), &full) == nil {
		for _, k := range activityDetailKeys {
			if v, ok := full[k]; ok {
				out[k] = v
			}
		}
		return out
	}
	for _, m := range partialFieldRe.FindAllStringSubmatch(partial, -1) {
		if _, seen := out[m[1]]; seen {
			continue
		}
		var v string
		if json.Unmarshal([]byte(`"`+m[2]+`"`), &v) != nil {
			v = m[2]
		}
		out[m[1]] = v
	}
	return out
}

func baseName(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// parseActivityTodos reads a todo tool's input: Claude/OpenCode `{todos:[{content,status}]}`
// or Codex update_plan `{plan:[{step,status}]}`.
func parseActivityTodos(input map[string]any) []protocol.ThreadActivityTodo {
	if input == nil {
		return nil
	}
	raw, _ := input["todos"].([]any)
	if raw == nil {
		raw, _ = input["plan"].([]any)
	}
	out := make([]protocol.ThreadActivityTodo, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		content := ""
		for _, k := range []string{"content", "step", "title", "text"} {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				content = v
				break
			}
		}
		if content == "" {
			continue
		}
		status, _ := m["status"].(string)
		status = strings.ToLower(strings.TrimSpace(status))
		if status == "" {
			status = "pending"
		}
		out = append(out, protocol.ThreadActivityTodo{Content: truncatePreview(content, 120), Status: status})
		if len(out) >= activityTodoMax {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func activityPending(p db.ActivityPendingRow) protocol.ThreadActivityPending {
	out := protocol.ThreadActivityPending{Kind: p.Kind, ID: p.ID}
	switch p.Kind {
	case "approval":
		out.Summary = activityStepSummary(p.ToolName, p.Input, nil)
		if reason := strings.TrimSpace(p.Reason); reason != "" {
			out.Summary += " (" + truncatePreview(reason, 80) + ")"
		}
	case "question":
		out.Summary = truncatePreview(strings.Join(p.Questions, " / "), 160)
	case "plan":
		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = "Plan"
		}
		out.Summary = title
		if ov := truncatePreview(p.Overview, 140); ov != "" {
			out.Summary += ": " + ov
		}
	}
	return out
}

// cachedBranchPR returns the pull request for th's branch from the in-memory PR caches (the
// project's repository through the GitHub App, or the target checkout), without a network call.
// Stale entries still count: a branch PR rarely disappears.
func (s *Server) cachedBranchPR(ctx context.Context, th protocol.Thread) *protocol.ThreadActivityPR {
	branch := strings.TrimSpace(th.Branch)
	if isDefaultBranchName(branch) {
		return nil
	}
	var keys []string
	projCwd := ""
	if th.ProjectID != "" {
		if proj, err := s.db.GetProject(ctx, th.ProjectID); err == nil {
			projCwd = s.projectFolderFor(ctx, th, proj)
			if slug := s.projectRepoSlug(proj); slug != "" {
				keys = append(keys, "app\x00"+proj.WorkspaceID+"\x00"+strings.ToLower(slug))
			}
		}
	}
	if cwd := threadEffectiveCwd(th, projCwd); cwd != "" {
		keys = append(keys, th.TargetID+"\x00"+cwd)
	}
	s.prCacheMu.RLock()
	defer s.prCacheMu.RUnlock()
	for _, key := range keys {
		entry, ok := s.prCache[key]
		if !ok {
			continue
		}
		if pr := matchBranchPR(entry.prs, branch); pr != nil {
			return &protocol.ThreadActivityPR{
				Number: pr.Number, URL: pr.URL, State: string(pr.State), Title: truncatePreview(pr.Title, 120), IsDraft: pr.IsDraft,
			}
		}
	}
	return nil
}
