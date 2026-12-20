package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// stackLayerReader is the git capability the bot stack view needs (GitOps provides it).
type stackLayerReader interface {
	StackLayers(ctx context.Context, cwd string, branches []string) ([]protocol.BranchLayer, error)
}

// handleGetBotStack lists the stacked-diff layers of a bot's live crew: each crew branch's
// recorded parent, its ahead/behind counts against that parent and whether it needs a
// restack, plus the parent's crew thread and the branches stacked on it.
func (s *Server) handleGetBotStack(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	bot, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	if !bot.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "bot not found")
		return
	}
	wsID := bot.WorkspaceID
	if wsID == "" {
		wsID = s.callerWorkspaceID(r)
	}
	crew, err := s.db.ListThreads(r.Context(), db.ThreadFilter{
		WorkspaceID:  wsID,
		CaptainID:    bot.ID,
		ViewerUserID: s.callerUserID(r), // never list other members' private crew threads
		Limit:        200,
	})
	if err != nil {
		handleDBError(w, err, "list crew failed")
		return
	}
	layers := s.crewStackLayers(r.Context(), auth.FromContext(r.Context()), crew)
	writeJSON(w, http.StatusOK, protocol.BotStackResponse{BotID: bot.ID, Layers: layers})
}

// crewStackLayers reads layer metadata for every crew branch, one git exec per checkout
// (crew worktrees of one repository share git config, so any of them answers for all).
func (s *Server) crewStackLayers(ctx context.Context, p auth.Principal, crew []protocol.Thread) []protocol.BotStackLayer {
	type group struct {
		targetID, cwd string
		branches      []string
	}
	groups := make(map[string]*group)
	var order []string
	byBranch := make(map[string]protocol.Thread)
	for _, th := range crew {
		if !s.threadDeviceUsableBy(ctx, p, th) {
			continue
		}
		br := strings.TrimSpace(th.Branch)
		if th.Archived || br == "" || isSharedBranchName(br) {
			continue
		}
		cwd := strings.TrimSpace(th.WorktreePath)
		if cwd == "" {
			cwd = strings.TrimSpace(th.Cwd)
		}
		if cwd == "" {
			continue
		}
		key := th.TargetID + "\x00" + th.ProjectID
		if th.ProjectID == "" {
			key = th.TargetID + "\x00" + cwd
		}
		g := groups[key]
		if g == nil {
			g = &group{targetID: th.TargetID, cwd: cwd}
			groups[key] = g
			order = append(order, key)
		}
		g.branches = append(g.branches, br)
		byBranch[br] = th
	}

	var raw []protocol.BranchLayer
	for _, key := range order {
		g := groups[key]
		_, execTarget, err := s.execTargetFor(ctx, g.targetID)
		if err != nil || execTarget == nil {
			continue
		}
		reader, ok := target.Git(execTarget).(stackLayerReader)
		if !ok {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		ls, err := reader.StackLayers(cctx, g.cwd, g.branches)
		cancel()
		if err != nil {
			continue
		}
		raw = append(raw, ls...)
	}
	return buildBotStackLayers(raw, byBranch)
}

// buildBotStackLayers joins git layers with their crew threads and links parents/children.
// Branches with no recorded parent and no children are left out: they are not stacked.
func buildBotStackLayers(raw []protocol.BranchLayer, byBranch map[string]protocol.Thread) []protocol.BotStackLayer {
	children := make(map[string][]string)
	for _, l := range raw {
		if l.Parent != "" {
			children[l.Parent] = append(children[l.Parent], l.Branch)
		}
	}
	out := make([]protocol.BotStackLayer, 0, len(raw))
	for _, l := range raw {
		kids := children[l.Branch]
		if l.Parent == "" && len(kids) == 0 {
			continue
		}
		sort.Strings(kids)
		sl := protocol.BotStackLayer{
			BranchLayer:  l,
			Children:     kids,
			NeedsRestack: l.Parent != "" && l.Behind > 0 && l.LandedInto == "",
		}
		if th, ok := byBranch[l.Branch]; ok {
			sl.ThreadID, sl.ThreadCode, sl.ThreadTitle, sl.Status = th.ID, th.Code, th.Title, string(th.Status)
		}
		if th, ok := byBranch[l.Parent]; ok {
			sl.ParentThreadID = th.ID
		}
		out = append(out, sl)
	}
	// Bottom-up: a layer's parent comes before it; ties by branch name.
	depth := make(map[string]int)
	parentOf := make(map[string]string, len(out))
	for _, l := range out {
		parentOf[l.Branch] = l.Parent
	}
	var depthOf func(b string, seen int) int
	depthOf = func(b string, seen int) int {
		if d, ok := depth[b]; ok {
			return d
		}
		p, ok := parentOf[b]
		if !ok || p == "" || seen > 32 {
			return 0
		}
		d := depthOf(p, seen+1) + 1
		depth[b] = d
		return d
	}
	sort.SliceStable(out, func(i, j int) bool {
		di, dj := depthOf(out[i].Branch, 0), depthOf(out[j].Branch, 0)
		if di != dj {
			return di < dj
		}
		return out[i].Branch < out[j].Branch
	})
	return out
}
