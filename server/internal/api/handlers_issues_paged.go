package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// issueListPage is the GET /api/issues?paged=true response (TON-338). nextOffset is set while
// the database page was full, counted before access filtering, so a page trimmed to fewer
// visible rows never ends a client's read early. Without paged=true the list stays a bare array.
type issueListPage struct {
	Issues     []protocol.Issue `json:"issues"`
	NextOffset *int             `json:"nextOffset,omitempty"`
}

// issueListResponse wraps visible in an issueListPage when the caller asked for paged=true.
// read is the number of rows the database returned for this page.
func issueListResponse(r *http.Request, filter db.IssueFilter, read int, visible []protocol.Issue) any {
	if !strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("paged")), "true") {
		return visible
	}
	page := issueListPage{Issues: visible}
	if limit := db.IssueListLimit(filter.Limit); read >= limit {
		next := max(filter.Offset, 0) + limit
		page.NextOffset = &next
	}
	return page
}
