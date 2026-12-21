package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// issueListPage is the GET /api/issues?paged=true response (TON-338). nextCursor continues the
// list after the last row read (keyset, `after=<cursor>`), and is set only when the database has
// a further row (one lookahead row past the page), so a full last page never offers "more".
// nextOffset is the same continuation for offset callers. Without paged=true the list stays a
// bare array.
type issueListPage struct {
	Issues     []protocol.Issue `json:"issues"`
	NextCursor string           `json:"nextCursor,omitempty"`
	NextOffset *int             `json:"nextOffset,omitempty"`
}

func isPagedRequest(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("paged")), "true")
}

// issueListResponse builds the response for rows read with limit+1 (paged) or limit (legacy).
// The cursor comes from the last row read, before access filtering, so a page trimmed to fewer
// visible rows still continues exactly where the database stopped.
func issueListResponse(r *http.Request, filter db.IssueFilter, rows []protocol.Issue, visible func([]protocol.Issue) []protocol.Issue) any {
	if !isPagedRequest(r) {
		return visible(rows)
	}
	limit := db.IssueListLimit(filter.Limit)
	page := issueListPage{}
	if len(rows) > limit {
		rows = rows[:limit]
		if c, ok := db.CursorOf(rows[len(rows)-1]); ok {
			page.NextCursor = db.EncodeIssueCursor(c)
		}
		next := max(filter.Offset, 0) + limit
		page.NextOffset = &next
	}
	page.Issues = visible(rows)
	return page
}

// issueListPanelFilter reads the panel list filters (TON-338): group=<status> pages one status
// group, groups/priorities/labels take comma-separated values, search= is the panel search
// (code, title, labels, pending ask). Unknown values never widen a query; they match nothing.
func (s *Server) issueListPanelFilter(r *http.Request, f *db.IssueFilter) {
	q := r.URL.Query()
	csv := func(key string) []string {
		var out []string
		for _, part := range strings.Split(q.Get(key), ",") {
			if v := strings.TrimSpace(part); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	if g := strings.TrimSpace(q.Get("group")); g != "" {
		f.Group = string(protocol.NormalizeIssueStatus(g))
	}
	for _, g := range csv("groups") {
		f.Groups = append(f.Groups, string(protocol.NormalizeIssueStatus(g)))
	}
	f.Priorities = csv("priorities")
	f.Labels = csv("labels")
	f.PanelQuery = strings.TrimSpace(q.Get("search"))
	f.PanelRoots = strings.EqualFold(q.Get("roots"), "true")
	if raw := strings.TrimSpace(q.Get("after")); raw != "" {
		if c, err := db.DecodeIssueCursor(raw); err == nil {
			f.After = &c
		} else {
			f.After = &db.IssueCursor{ID: "\x00invalid"} // an unreadable cursor matches nothing new
			f.Limit = 1
		}
	}
}

// issueScopeLabels lists the labels in filter's scope (filter options), ignoring search and the
// panel filters so picking one label never hides the others.
func (s *Server) issueScopeLabels(r *http.Request, filter db.IssueFilter) ([]string, error) {
	scope := filter
	scope.Group, scope.Groups, scope.Priorities, scope.Labels, scope.PanelQuery = "", nil, nil, nil, ""
	return s.db.ListIssueLabels(r.Context(), scope)
}

// handleIssueCounts answers GET /api/issues/counts: issues per panel status group for the same
// query as GET /api/issues (filters, search and visibility), in one SQL statement. Visibility is
// the SQL predicate ListIssues uses; the per-row access filter only drops issues that predicate
// already excludes, so counts and pages agree.
func (s *Server) handleIssueCounts(w http.ResponseWriter, r *http.Request) {
	filter, empty, ok := s.issueListFilter(w, r)
	if !ok {
		return
	}
	resp := issueCountsResponse{Groups: []db.IssueGroupCount{}}
	if !empty {
		groups, err := s.db.CountIssuesByGroup(r.Context(), filter)
		if err != nil {
			handleDBError(w, err, "count issues failed")
			return
		}
		resp.Groups = groups
		for _, g := range groups {
			resp.Total += g.Count
		}
		if strings.EqualFold(r.URL.Query().Get("facets"), "labels") {
			labels, err := s.issueScopeLabels(r, filter)
			if err != nil {
				handleDBError(w, err, "list issue labels failed")
				return
			}
			resp.Labels = labels
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type issueCountsResponse struct {
	Total  int                  `json:"total"`
	Groups []db.IssueGroupCount `json:"groups"`
	// Labels (facets=labels) are the filter options in the scope.
	Labels []string `json:"labels,omitempty"`
}

// issueGroupWindow is one status group of GET /api/issues/groups: its full count and the first
// rows; nextCursor continues it through GET /api/issues?paged=true&group=<status>&after=<cursor>
// and is set only when the group has rows past the window.
type issueGroupWindow struct {
	Status     protocol.IssueStatus `json:"status"`
	Count      int                  `json:"count"`
	Issues     []protocol.Issue     `json:"issues"`
	NextCursor string               `json:"nextCursor,omitempty"`
}

type issueGroupsResponse struct {
	Total  int                `json:"total"`
	Groups []issueGroupWindow `json:"groups"`
	// Labels are the filter options: distinct labels in the scope, before search and filters.
	Labels []string `json:"labels"`
}

// handleIssueGroups answers GET /api/issues/groups (TON-338): the thread panel's Issues tab in one
// request. Every non-empty status group carries its count (one GROUP BY) and its first rows (one
// windowed query, `limit` per group, default 30; `windows=todo:60,cancelled:0` overrides groups),
// with search, filters and visibility applied on the server.
func (s *Server) handleIssueGroups(w http.ResponseWriter, r *http.Request) {
	filter, empty, ok := s.issueListFilter(w, r)
	if !ok {
		return
	}
	resp := issueGroupsResponse{Groups: []issueGroupWindow{}, Labels: []string{}}
	if empty {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	ctx := r.Context()
	counts, err := s.db.CountIssuesByGroup(ctx, filter)
	if err != nil {
		handleDBError(w, err, "count issues failed")
		return
	}
	perGroup := 30
	if n, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit"))); err == nil {
		perGroup = n
	}
	overrides := map[protocol.IssueStatus]int{}
	for _, part := range strings.Split(r.URL.Query().Get("windows"), ",") {
		st, n, found := strings.Cut(strings.TrimSpace(part), ":")
		if v, err := strconv.Atoi(n); found && err == nil {
			overrides[protocol.NormalizeIssueStatus(st)] = v
		}
	}
	limits := make(map[protocol.IssueStatus]int, len(counts))
	for _, c := range counts {
		lim, set := overrides[c.Status]
		if !set {
			lim = perGroup
		}
		limits[c.Status] = db.IssueWindowLimit(lim)
	}
	rows, err := s.db.ListIssueGroupWindows(ctx, filter, limits)
	if err != nil {
		handleDBError(w, err, "list issues failed")
		return
	}
	// The cursor of each window is its last row as read, before access filtering.
	lastRead := make(map[protocol.IssueStatus]protocol.Issue)
	readCount := make(map[protocol.IssueStatus]int)
	for _, iss := range rows {
		g := db.IssueGroupOf(iss)
		lastRead[g] = iss
		readCount[g]++
	}
	byGroup := make(map[protocol.IssueStatus][]protocol.Issue)
	for _, iss := range s.filterAccessibleIssues(ctx, auth.FromContext(ctx), rows) {
		g := db.IssueGroupOf(iss)
		byGroup[g] = append(byGroup[g], iss)
	}
	for _, c := range counts {
		win := issueGroupWindow{Status: c.Status, Count: c.Count, Issues: byGroup[c.Status]}
		if win.Issues == nil {
			win.Issues = []protocol.Issue{}
		}
		if last, ok := lastRead[c.Status]; ok && c.Count > readCount[c.Status] {
			if cur, ok := db.CursorOf(last); ok {
				win.NextCursor = db.EncodeIssueCursor(cur)
			}
		}
		resp.Groups = append(resp.Groups, win)
		resp.Total += c.Count
	}
	if resp.Labels, err = s.issueScopeLabels(r, filter); err != nil {
		handleDBError(w, err, "list issue labels failed")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
