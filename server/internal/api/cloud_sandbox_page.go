package api

import (
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// sandboxPageReads is how often one request reads on for a full page, 200 rows at a time.
var sandboxPageReads = 10

// writeSandboxPage answers with a page of the sandboxes that match f. show gives a row as the caller sees it, or false when
// its match would say too much (matchTells). Such rows are left out without a trace: it reads on until the page is full, a
// cursor means that another one follows, and it names the last one shown. Behind too many of them it stops looking.
func (s *Server) writeSandboxPage(w http.ResponseWriter, r *http.Request, f db.CloudSandboxFilter, shower func([]db.CloudSandboxRow) (func(db.CloudSandboxRow) (protocol.CloudSandbox, bool), error)) {
	out := protocol.CloudSandboxPage{Sandboxes: []protocol.CloudSandbox{}}
	size := f.Limit
	f.Limit++ // the one that tells whether another page follows
	var last db.CloudSandboxRow
	for range sandboxPageReads {
		rows, next, err := s.db.ListCloudSandboxes(r.Context(), f)
		if err != nil {
			handleDBError(w, err, "could not list sandboxes")
			return
		}
		show, err := shower(rows)
		if err != nil {
			handleDBError(w, err, "could not list sandboxes")
			return
		}
		for _, row := range rows {
			v, ok := show(row)
			if !ok {
				continue
			}
			if len(out.Sandboxes) == size {
				out.Next = db.EncodeCloudCursor(last.RequestedAt, last.ID)
				writeJSON(w, http.StatusOK, out)
				return
			}
			out.Sandboxes, last = append(out.Sandboxes, v), row
		}
		if next == "" {
			break
		}
		f.Cursor, f.Limit = next, 200
	}
	writeJSON(w, http.StatusOK, out)
}
