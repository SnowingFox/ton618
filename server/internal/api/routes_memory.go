package api

import "github.com/go-chi/chi/v5"

// wireBotPreambleProviders registers server-backed context providers on the turn coordinator.
func (s *Server) wireBotPreambleProviders() {
	if s.coordinator == nil || s.db == nil {
		return
	}
	s.coordinator.SetOpenIssuesProvider(s.listOpenIssuesForBot)
	s.coordinator.SetOutcomesProvider(s.listOutcomesForBot)
	s.coordinator.SetActiveFlowsProvider(s.listActiveFlowsForBot)
	s.coordinator.SetCaptainMemoryProvider(s.loadCaptainMemoryForPreamble)
	s.coordinator.SetRelatedThreadsProvider(s.RelatedThreadsForTurn)
	s.coordinator.SetSharedContextProvider(s.sharedContextForCrew)
	s.coordinator.SetWorkstreamPeopleProvider(s.workstreamPeople)
}

// registerMemoryRoutes mounts per-captain and per-workstream Memory endpoints along with legacy
// /bots/{id}/memory compatibility aliases (TON-245).
func (s *Server) registerMemoryRoutes(api chi.Router) {
	api.Get("/bots/{id}/memory", s.handleGetBotMemory)
	api.Post("/bots/{id}/memory", s.handleAddBotMemory)
	api.Get("/captains/{id}/memory", s.handleListCaptainMemory)
	api.Post("/captains/{id}/memory", s.handleCreateCaptainMemory)
	api.Get("/captains/{id}/memory/{entryId}", s.handleGetCaptainMemoryEntry)
	api.Patch("/captains/{id}/memory/{entryId}", s.handleUpdateCaptainMemory)
	api.Delete("/captains/{id}/memory/{entryId}", s.handleDeleteCaptainMemory)
	api.Get("/bots/{id}/memory/{entryId}", s.handleGetCaptainMemoryEntry)
	api.Patch("/bots/{id}/memory/{entryId}", s.handleUpdateCaptainMemory)
	api.Delete("/bots/{id}/memory/{entryId}", s.handleDeleteCaptainMemory)
}
