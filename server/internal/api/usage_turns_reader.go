package api

import (
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// turnsForReader keeps the turns of threads that the caller may open. The totals beside them stay as they are.
func (s *Server) turnsForReader(r *http.Request, turns []protocol.UsageTurnRow) ([]protocol.UsageTurnRow, error) {
	out := make([]protocol.UsageTurnRow, 0, len(turns))
	threads := s.threadsForReader(r)
	if threads == nil || len(turns) == 0 {
		return out, nil
	}
	ids := make([]string, len(turns))
	for i, t := range turns {
		ids[i] = t.ThreadID
	}
	named, err := threads(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	for _, t := range turns {
		if _, ok := named[t.ThreadID]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}
