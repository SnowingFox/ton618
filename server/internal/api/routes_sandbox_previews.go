package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// mountSandboxPreviewAPIRoutes mounts REST API routes for Sandbox Previews (TON-253) under /api.
func (s *Server) mountSandboxPreviewAPIRoutes(api chi.Router) {
	api.Post("/previews", s.handleCreatePreview)
	api.Get("/previews", s.handleListPreviews)
	api.Get("/previews/{id}", s.handleGetPreview)
	api.Get("/previews/{id}/status", s.handlePreviewStatus)
	api.Post("/previews/{id}/wake", s.handleWakePreview)
	api.Patch("/previews/{id}", s.handleSetPreviewVisibility)
	api.Delete("/previews/{id}", s.handleRevokePreview)
	api.Get("/threads/{id}/previews", s.handleListThreadPreviews)
}

// mountSandboxPreviewPublicRoutes mounts `/sandbox-preview[/{id}[/*]]` on the root router
// (outside /api, bypassing CORSHandler) wrapped in previewSandboxHeadersMiddleware +
// previewRecoverMiddleware so EVERY response (including panic 500s) carries PreviewSandboxCSP (M-1, M-4).
func (s *Server) mountSandboxPreviewPublicRoutes(r chi.Router) {
	handler := previewSandboxHeadersMiddleware(previewRecoverMiddleware(http.HandlerFunc(s.handleSandboxPreview)))
	r.Handle("/sandbox-preview", handler)
	r.Handle("/sandbox-preview/", handler)
	r.Handle("/sandbox-preview/{id}", handler)
	r.Handle("/sandbox-preview/{id}/*", handler)
}

// isPublicPreviewStatusPath reports whether method+path is GET /api/previews/{id}/status (safe
// optional-auth status check polled by the standalone asleep interstitial page).
func isPublicPreviewStatusPath(method, p string) bool {
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	rest, ok := strings.CutPrefix(p, "/api/previews/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, "/status")
	return ok && ValidatePreviewToken(id)
}

// mountConnectorAndBrowserRoutes groups connector + browser routes mounted under /api (extracted
// from router.go to keep router.go strictly within its shrink-only file-size baseline).
func (s *Server) mountConnectorAndBrowserRoutes(api chi.Router) {
	api.Get("/connectors", s.handleListConnectors)
	api.Post("/connectors", s.handleCreateConnector)
	api.Get("/connectors/conversations", s.handleListExternalConversations)
	api.Post("/connectors/conversations/{id}/reply", s.handleReplyExternalConversation)
	api.Get("/connectors/conversations/{id}/detail", s.handleGetConversationDetail)
	api.Patch("/connectors/conversations/{id}", s.handleUpdateConversation)
	api.Post("/connectors/lark/register", s.handleBeginLarkRegistration)
	api.Get("/connectors/lark/register/{sessionId}", s.handleGetLarkRegistration)
	api.Delete("/connectors/lark/register/{sessionId}", s.handleCancelLarkRegistration)
	api.Get("/connectors/lark/bind/{token}", s.handleGetLarkBind)
	api.Post("/connectors/lark/bind/{token}", s.handleConfirmLarkBind)
	api.Post("/connectors/lark/bind/{token}/verify", s.handleStartLarkBindVerify)
	api.Post("/connectors/lark/bind/{token}/verify/{id}", s.handlePollLarkBindVerify)
	api.Post("/connectors/lark/bind/{token}/verify/{id}/confirm", s.handleConfirmLarkBindVerify)
	api.Get("/connectors/lark/linked-accounts", s.handleListMyLinkedAccounts)
	api.Delete("/connectors/lark/linked-accounts/{id}", s.handleUnlinkMyLinkedAccount)
	api.Get("/connectors/conversations/{id}/files/{key}", s.handleGetConversationFile)
	api.Get("/connectors/{id}/identities", s.handleListConnectorIdentities)
	api.Delete("/connectors/{id}/identities/{identityId}", s.handleDeleteConnectorIdentity)
	api.Get("/connectors/{id}/groups", s.handleListConnectorGroups)
	api.Get("/connectors/{id}", s.handleGetConnector)
	api.Patch("/connectors/{id}", s.handleUpdateConnector)
	api.Delete("/connectors/{id}", s.handleDeleteConnector)
	api.Post("/connectors/{id}/test", s.handleTestConnector)
	// Desktop browser (runs in the ton618 desktop app; driven by `ton browser ...`)
	api.Get("/browser/status", s.handleBrowserStatus)
	api.Get("/browser/tabs", s.handleListBrowserTabs)
	api.Post("/browser/tabs", s.handleOpenBrowserTab)
	api.Post("/browser/tabs/{id}/exec", s.handleExecBrowserTab)
	api.Delete("/browser/tabs/{id}", s.handleCloseBrowserTab)
}
