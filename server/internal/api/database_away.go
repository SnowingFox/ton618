package api

import (
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/db"
)

const (
	errCodeDatabaseAway = "database_away"
	databaseAwayMessage = "The server can't reach its database right now. Try again in a moment."
)

// databaseAway answers the request when the database can't be reached. Ask before saying that something the
// caller named does not exist.
func (s *Server) databaseAway(w http.ResponseWriter, r *http.Request) bool {
	if s.db == nil || !db.Away(s.db.Ping(r.Context())) {
		return false
	}
	writeError(w, http.StatusServiceUnavailable, errCodeDatabaseAway, databaseAwayMessage)
	return true
}
