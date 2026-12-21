package api

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	relatedDefaultLimit = 20
	relatedMaxLimit     = 50
	// relatedIssueFanout caps the issues whose parent and sub-issues are followed.
	relatedIssueFanout = 5
	relatedNowDoingMax = 110
)

// Relation ranks: lower is closer. Used to order threads with the same live state.
const (
	relRankCaptain = iota
	relRankCrew
	relRankSameIssue
	relRankIssueFamily
	relRankFellowCrew
	relRankBranch
)

// relatedOptions tunes BuildRelatedThreads.
type relatedOptions struct {
	Limit int
	// NowDoing loads each thread's latest text and tool step (one extra query).
	NowDoing bool
	// Principal filters out threads the caller may not read (private threads of other users).
	Principal auth.Principal
}

// handleGetRelatedThreads is GET /api/threads/{id}/related (`ton threads related`): the threads
// that matter to {id} (a thread id or code), running first.
func (s *Server) handleGetRelatedThreads(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadAccessibleThreadRef(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	limit := relatedDefaultLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	out, err := s.buildRelatedThreads(r.Context(), th, relatedOptions{
		Limit: limit, NowDoing: true, Principal: auth.FromContext(r.Context()),
	})
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// RelatedThreadsForTurn is the coordinator's view of related threads for a crew turn brief:
// no now-doing lookups and no viewer filter beyond the thread's own workspace and visibility.
func (s *Server) RelatedThreadsForTurn(ctx context.Context, th protocol.Thread, limit int) ([]protocol.RelatedThread, error) {
	p := auth.Principal{WorkspaceID: th.WorkspaceID, UserID: th.CreatedByUserID}
	out, err := s.buildRelatedThreads(ctx, th, relatedOptions{Limit: limit, Principal: p})
	if err != nil {
		return nil, err
	}
	return out.Items, nil
}

type relatedEntry struct {
	thread    protocol.Thread
	relations []string
	rank      int
}

// buildRelatedThreads collects th's captain, its crew (for a bot), fellow crew of the same
// captain, threads on the same, parent or sub-issues of the issues bound to th, and threads on
// the same non-default branch of the same project. Archived threads are skipped except the
// captain. A handful of indexed queries, independent of transcript size.
func (s *Server) buildRelatedThreads(ctx context.Context, th protocol.Thread, opts relatedOptions) (protocol.RelatedThreads, error) {
	if opts.Limit <= 0 {
		opts.Limit = relatedDefaultLimit
	}
	if opts.Limit > relatedMaxLimit {
		opts.Limit = relatedMaxLimit
	}
	ws := th.WorkspaceID
	entries := map[string]*relatedEntry{}
	order := []string{}
	add := func(t protocol.Thread, relation string, rank int) {
		if t.ID == "" || t.ID == th.ID {
			return
		}
		e, ok := entries[t.ID]
		if !ok {
			e = &relatedEntry{thread: t, rank: rank}
			entries[t.ID] = e
			order = append(order, t.ID)
		}
		for _, r := range e.relations {
			if r == relation {
				return
			}
		}
		e.relations = append(e.relations, relation)
		if rank < e.rank {
			e.rank = rank
		}
	}
	// Threads only known by id (issue links): loaded in one batch at the end.
	pending := map[string][]struct {
		relation string
		rank     int
	}{}
	addID := func(id, relation string, rank int) {
		if id == "" || id == th.ID {
			return
		}
		if e, ok := entries[id]; ok {
			add(e.thread, relation, rank)
			return
		}
		pending[id] = append(pending[id], struct {
			relation string
			rank     int
		}{relation, rank})
	}

	captainID := strings.TrimSpace(th.CaptainID)
	if captainID != "" && !th.IsCaptain {
		if capTh, err := s.db.GetThread(ctx, captainID); err == nil {
			add(capTh, "captain", relRankCaptain)
		}
		crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: ws, CaptainID: captainID, AllVisibility: true, Limit: 100}) // filtered by canAccessThread below
		if err != nil {
			return protocol.RelatedThreads{}, err
		}
		for _, t := range crew {
			add(t, "fellow crew", relRankFellowCrew)
		}
	}
	if th.IsCaptain {
		crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: ws, CaptainID: th.ID, AllVisibility: true, Limit: 100})
		if err != nil {
			return protocol.RelatedThreads{}, err
		}
		for _, t := range crew {
			add(t, "crew", relRankCrew)
		}
	}

	issues, err := s.db.ListIssuesForThread(ctx, ws, th.ID)
	if err != nil {
		return protocol.RelatedThreads{}, err
	}
	issueThreads := func(iss protocol.Issue, relation string, rank int) bool {
		if !s.canAccessIssue(ctx, opts.Principal, iss) {
			return false
		}
		addID(iss.AssignedThreadID, relation, rank)
		for _, l := range iss.Links {
			if l.Kind == protocol.IssueLinkThread {
				addID(l.ThreadID, relation, rank)
			}
		}
		return true
	}
	// A bot's own issues are its whole backlog: their threads are its crew already.
	if !th.IsCaptain {
		sort.SliceStable(issues, func(i, j int) bool {
			return issues[i].AssignedThreadID == th.ID && issues[j].AssignedThreadID != th.ID
		})
		seenParents := map[string]bool{}
		visible := 0
		for _, iss := range issues {
			if visible >= relatedIssueFanout {
				break
			}
			if !issueThreads(iss, "same issue "+iss.Code, relRankSameIssue) {
				continue
			}
			visible++
			if pid := strings.TrimSpace(iss.ParentIssueID); pid != "" && !seenParents[pid] {
				seenParents[pid] = true
				if parent, pErr := s.db.GetIssue(ctx, ws, pid); pErr == nil {
					issueThreads(parent, "parent issue "+parent.Code, relRankIssueFamily)
				}
			}
			if iss.SubIssueCount > 0 {
				children, cErr := s.db.ListIssues(ctx, db.IssueFilter{WorkspaceID: ws, ParentIssueID: iss.ID, Limit: 20})
				if cErr == nil {
					for _, child := range children {
						issueThreads(child, "sub-issue "+child.Code, relRankIssueFamily)
					}
				}
			}
		}
	}

	if branch := strings.TrimSpace(th.Branch); !isDefaultBranchName(branch) {
		same, bErr := s.db.ListThreadsOnBranch(ctx, ws, th.ProjectID, th.TargetID, branch, th.ID, 10)
		if bErr == nil {
			for _, t := range same {
				add(t, "same branch", relRankBranch)
			}
		}
	}

	if len(pending) > 0 {
		ids := make([]string, 0, len(pending))
		for id := range pending {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		loaded, lErr := s.db.ListThreadsByIDs(ctx, ids)
		if lErr != nil {
			return protocol.RelatedThreads{}, lErr
		}
		for _, t := range loaded {
			if t.Archived || t.WorkspaceID != ws {
				continue
			}
			for _, p := range pending[t.ID] {
				add(t, p.relation, p.rank)
			}
		}
	}

	items := make([]*relatedEntry, 0, len(order))
	for _, id := range order {
		e := entries[id]
		if e.thread.Archived && e.rank != relRankCaptain {
			continue
		}
		if !s.canAccessThread(opts.Principal, e.thread) {
			continue
		}
		items = append(items, e)
	}

	live := func(t protocol.Thread) bool {
		return s.coordinator != nil && s.coordinator.ActiveTurnID(t.ID) != ""
	}
	stateRank := func(e *relatedEntry) int {
		switch {
		case e.thread.Status == protocol.ThreadStatusRunning || live(e.thread):
			return 0
		case threadNeedsAttention(e.thread.Status):
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		si, sj := stateRank(items[i]), stateRank(items[j])
		if si != sj {
			return si < sj
		}
		if items[i].rank != items[j].rank {
			return items[i].rank < items[j].rank
		}
		return items[i].thread.LastActivityAt > items[j].thread.LastActivityAt
	})

	out := protocol.RelatedThreads{ThreadID: th.ID, Code: th.Code, Items: []protocol.RelatedThread{}}
	if len(items) > opts.Limit {
		out.Truncated = true
		items = items[:opts.Limit]
	}
	ids := make([]string, 0, len(items))
	for _, e := range items {
		ids = append(ids, e.thread.ID)
	}
	issueCodes, _ := s.db.ListAssignedIssueCodes(ctx, ws, ids)
	var nowDoing map[string]db.ThreadNowDoing
	if opts.NowDoing {
		nowDoing, _ = s.db.ListThreadNowDoing(ctx, ids)
	}
	for _, e := range items {
		t := e.thread
		isLive := live(t)
		status := t.Status
		if isLive && status == protocol.ThreadStatusIdle {
			status = protocol.ThreadStatusRunning
		}
		out.Items = append(out.Items, protocol.RelatedThread{
			ThreadID:       t.ID,
			Code:           t.Code,
			Title:          t.Title,
			Status:         status,
			LiveActive:     isLive,
			NeedsYou:       threadNeedsAttention(status),
			Role:           threadRole(t),
			Relations:      e.relations,
			Branch:         t.Branch,
			IssueCode:      issueCodes[t.ID],
			NowDoing:       nowDoingLine(nowDoing[t.ID], status == protocol.ThreadStatusRunning),
			LastActivityAt: t.LastActivityAt,
		})
	}
	return out, nil
}

// nowDoingLine is one line on what a thread is doing: its running tool step when that is newer
// than its last message, else the last thing it said.
func nowDoingLine(nd db.ThreadNowDoing, running bool) string {
	tool := ""
	if nd.ToolName != "" {
		tool = activityStepSummary(nd.ToolName, withPartialInput(nd.Input, nd.Partial), nil)
	}
	text := truncatePreview(nd.Text, relatedNowDoingMax)
	switch {
	case running && tool != "" && nd.ToolSeq > nd.TextSeq:
		return truncatePreview(tool, relatedNowDoingMax)
	case text != "":
		return text
	default:
		return truncatePreview(tool, relatedNowDoingMax)
	}
}
