package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-200: a server with GALAXIA_OFFICIAL_ROUTES=off has no Official provider. The catalog never
// lists it (main.go leaves the source out) and /gateway/official is 404; the helpers below make
// every route a user or a default can name follow: explicit Official picks are refused, Official
// defaults inherited from a project, captain or preference are dropped (the client then picks
// the first runnable model), and a turn still on Official fails before it starts.

// officialOffMessage is the copy for an Official pick on such a server.
const officialOffMessage = "Official models are not offered on this server. Pick another model."

// officialOff reports whether this server has the Official routes turned off.
func (s *Server) officialOff() bool { return s.cfg.OfficialRoutesOff }

// isOfficialRoute reports whether (routeID, modelKey) names the Official route.
func isOfficialRoute(routeID, modelKey string) bool {
	return strings.TrimSpace(routeID) == provider.OfficialRouteID ||
		strings.HasPrefix(strings.TrimSpace(modelKey), provider.OfficialRouteID+"/")
}

// officialOffError is the 400 for a route that names Official on a server without it; status 0
// otherwise.
func (s *Server) officialOffError(routeID, modelKey string) (int, string, string) {
	if s.officialOff() && isOfficialRoute(routeID, modelKey) {
		return http.StatusBadRequest, turn.ErrorCodeOfficialUnavailable, officialOffMessage
	}
	return 0, "", ""
}

// refuseOfficialOff writes officialOffError and returns false when it applies.
func (s *Server) refuseOfficialOff(w http.ResponseWriter, routeID, modelKey string) bool {
	if st, code, msg := s.officialOffError(routeID, modelKey); st != 0 {
		writeError(w, st, code, msg)
		return false
	}
	return true
}

// dropOfficialDefault clears an inherited Official model and route on a server without Official,
// so a new thread falls back to the harness's own default instead of failing.
func (s *Server) dropOfficialDefault(modelKey, routeID string) (string, string) {
	if s.officialOff() && isOfficialRoute(routeID, modelKey) {
		return "", ""
	}
	return modelKey, routeID
}

// preferencesWithoutOfficial hides an Official default model and Official favorites on a server
// without Official, so every client's default-model pick lands on a route that exists.
func (s *Server) preferencesWithoutOfficial(p protocol.UserPreferences) protocol.UserPreferences {
	if !s.officialOff() {
		return p
	}
	if isOfficialRoute(p.DefaultRouteID, p.DefaultModelKey) {
		p.DefaultModelKey, p.DefaultRouteID = "", ""
	}
	if len(p.Favorites) > 0 {
		kept := make([]protocol.FavoriteModelSlot, 0, len(p.Favorites))
		for _, f := range p.Favorites {
			if !isOfficialRoute(f.RouteID, f.ModelKey) {
				kept = append(kept, f)
			}
		}
		p.Favorites = kept
	}
	return p
}

// officialOffRouteError is the pre-launch error for a turn still on Official (a thread created
// before the flag was set).
func officialOffRouteError() *turn.RouteError {
	return &turn.RouteError{Code: turn.ErrorCodeOfficialUnavailable, Message: officialOffMessage}
}
