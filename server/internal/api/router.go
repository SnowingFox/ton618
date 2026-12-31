package api

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Router builds the complete chi.Router for REST API, WebSockets, and optional SPA static serving.
func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	// W4: remember the TCP peer before RealIP trusts forwarding headers (loopback checks).
	r.Use(auth.CapturePeer)
	r.Use(middleware.RealIP)
	// INF-5: HSTS, nosniff, Referrer-Policy, no framing; report-only CSP on HTML. Outside the
	// recoverer, so a panic's 500 carries them too.
	r.Use(securityHeaders(strings.HasPrefix(strings.ToLower(s.cfg.PublicURL), "https://")))
	r.Use(recoverPanic)
	r.Use(skipCORSForPreview(config.CORSHandler(s.cfg.PublicURL, s.cfg.AllowedOrigins)))

	// WebSocket endpoints. /ws/nodes authenticates daemons on their register frame
	// (NodeAuthenticator); the client sockets need a principal like /api (W11).
	if s.nodeHub != nil {
		s.nodeHub.Mount(r)
	}
	if s.realtimeHub != nil {
		r.Group(func(ws chi.Router) {
			ws.Use(s.wsAuthMiddleware)
			s.realtimeHub.Mount(ws)
		})
	}
	// Interactive cloud sandbox WebSockets (TON-224 Shell, TON-225 Desktop), authenticated
	// through wsAuthMiddleware with Origin checks and periodic credential revalidation.
	r.Group(func(ws chi.Router) {
		ws.Use(s.wsAuthMiddleware)
		s.mountCloudWSRoutes(ws)
	})

	// W4: metered model gateway (`/gateway/official/*`, `/gateway/r/{routeId}/*`), next to
	// the relay (more specific routes win in chi).
	if s.modelGateway != nil {
		s.modelGateway.Mount(r)
	}
	if s.browserHost != nil {
		s.browserHost.Mount(r)
	}

	// Gateway Relay endpoints (`/gateway/v1/*`)
	if s.gateway != nil {
		r.Mount("/gateway", gateway.PublicStatus(s.gateway))
	} else {
		r.HandleFunc("/gateway/*", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error":   "daemon_offline",
				"message": "Local daemon is disconnected; relay unavailable",
			})
		})
	}

	// REST API routes matching packages/core/api/client.ts 1:1
	r.Route("/api", func(api chi.Router) {
		// W4: resolve the caller of every request; scopes, roles, rate limits.
		api.Use(s.authMiddleware, s.withIssueViewer)
		api.Get("/health", s.handleHealth)
		api.Post("/server/reload", s.handleReload)
		api.Get("/bootstrap", s.handleBootstrap)
		api.Get("/desktop/download", s.handleDesktopDownload)
		api.Get("/daemon/release", s.handleDaemonRelease)
		api.Get("/updates", s.handleGetUpdates)
		api.Post("/updates/check", s.handleCheckUpdates)

		// Nodes & Gateway Relay
		api.Get("/nodes", s.handleListNodes)
		api.Get("/nodes/{nodeId}", s.handleGetNode)
		api.Put("/nodes/{nodeId}/keep-awake", s.handleSetKeepAwake)
		api.Get("/devices/{nodeId}", s.handleGetDevice)
		api.Put("/nodes/{nodeId}/members", s.handleUpdateDevice)
		api.Put("/devices/{nodeId}/members", s.handleUpdateDevice)
		api.Patch("/nodes/{nodeId}", s.handleUpdateDevice)
		api.Delete("/nodes/{nodeId}", s.handleRevokeDevice)
		api.Get("/gateway/status", s.handleGatewayStatus)

		// Background Jobs
		api.Get("/jobs", s.handleListJobs)

		// Providers
		api.Get("/providers", s.handleListProviders)
		api.Post("/providers", s.handleCreateProvider)
		api.Patch("/providers/{id}", s.handleUpdateProvider)
		api.Delete("/providers/{id}", s.handleDeleteProvider)
		api.Post("/providers/probe", s.handleProbeProvider)
		api.Post("/providers/discover", s.handleDiscoverProviders)
		api.Post("/providers/{id}/refresh", s.handleRefreshProvider)
		api.Post("/providers/{id}/disconnect", s.handleDisconnectProvider)
		api.Post("/providers/{id}/reconnect", s.handleReconnectProvider)

		// Models, Quotas & Usage Analytics
		api.Get("/models", s.handleListModels)
		s.mountComputerSignIns(api)
		api.Get("/model-connections", s.handleListModelConnections)
		// Retired endpoint. Reject old clients before decoding any credentials.
		api.Post("/model-connections/claude", func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusGone, "claude_token_removed", "Claude tokens are no longer accepted. Sign in to Claude Code on your computer, then connect it in Settings > Models.")
		})
		api.Post("/model-connections/codex/device", s.handleStartCodexDevice)
		api.Get("/model-connections/codex/device/{sessionId}", s.handleGetCodexDevice)
		api.Delete("/model-connections/codex/device/{sessionId}", s.handleCancelCodexDevice)
		api.Delete("/model-connections/{id}", s.handleDeleteModelConnection)
		api.Get("/quotas", s.handleListQuotas)
		api.Post("/quotas/probe", s.handleProbeQuotas)
		api.Get("/usage", s.handleGetUsage)
		api.Get("/usage/summary", s.handleGetUsageSummary)
		api.Get("/usage/sandboxes", s.handleGetSandboxUsage)

		// Execution Targets
		api.Get("/targets", s.handleListTargets)
		api.Post("/targets", s.handleCreateTarget)
		api.Get("/targets/discover/docker", s.handleDiscoverDocker)
		// Someone else's personal device target is 404 on every /targets/{id} route (TON-89).
		api.Group(func(ta chi.Router) {
			ta.Use(s.requireUsableTarget)
			ta.Patch("/targets/{id}", s.handleUpdateTarget)
			ta.Delete("/targets/{id}", s.handleDeleteTarget)
			ta.Post("/targets/{id}/probe", s.handleProbeTarget)
			ta.Post("/targets/{id}/enable-bypass-permissions", s.handleEnableTargetBypassPermissions)
			ta.Post("/targets/{id}/harnesses/{harness}/install", s.handleInstallTargetHarness)
			ta.Post("/targets/{id}/docker", s.handleDockerAction)
			ta.Get("/targets/{id}/files", s.handleListTargetFiles)
			ta.Get("/targets/{id}/file", s.handleGetTargetFile)
			ta.Get("/targets/{id}/skills", s.handleListTargetSkills)
			ta.Get("/targets/{id}/dirs", s.handleListTargetDirs)
			ta.Get("/targets/{id}/branches", s.handleListTargetBranches)
			ta.Post("/targets/{id}/branches", s.handleCreateTargetBranch)
			ta.Delete("/targets/{id}/branches", s.handleDeleteTargetBranch)
			ta.Get("/targets/{id}/git", s.handleGetTargetGit)
			ta.Get("/targets/{id}/head", s.handleGetTargetHead)
			ta.Get("/targets/{id}/worktrees", s.handleListTargetWorktrees)
			ta.Post("/targets/{id}/worktrees", s.handleCreateTargetWorktree)
			ta.Delete("/targets/{id}/worktrees", s.handleRemoveTargetWorktree)
		})

		// Devices & pairing (W1): paired computers and docker pool hosts.
		api.Post("/devices/pair/start", s.handlePairStart)
		api.Post("/devices/pair/poll", s.handlePairPoll)
		api.Post("/devices/setup-keys", s.handleCreateSetupKey)
		api.Get("/devices/setup-keys/{id}", s.handleGetSetupKeyStatus)
		api.Post("/devices/setup-keys/redeem", s.handleRedeemSetupKey)
		api.Get("/devices/pairings", s.handleListPairings)
		api.Post("/devices/pairings/{id}/approve", s.handleApprovePairing)
		api.Post("/devices/pairings/{id}/reject", s.handleRejectPairing)
		api.Get("/devices", s.handleListDevices)
		api.Get("/devices/{nodeId}/facts", s.handleDeviceFacts)
		api.Patch("/devices/{nodeId}", s.handleUpdateDevice)
		api.Post("/devices/{nodeId}/update", s.handleDeviceUpdate)
		api.Delete("/devices/{nodeId}", s.handleRevokeDevice)
		s.mountSSHHostRoutes(api)

		// GitHub, and the pull requests of whatever Git host the server works with.
		s.mountGitHubRepoRoutes(api)
		s.mountGitHubCredentialRoutes(api) // TON-348: agent pushes through the App
		s.mountGitHostRoutes(api)

		// Projects
		api.Get("/projects", s.handleListProjects)
		api.Post("/projects", s.handleCreateProject)
		api.Post("/projects/scoped", s.handleCreateScopedProject)
		api.Post("/projects/check-folder", s.handleCheckProjectFolder)
		api.Get("/projects/members", s.handleListMemberProjects)
		api.Get("/projects/{id}", s.handleGetProject)
		api.Get("/projects/{id}/git-address", s.handleGetProjectGitAddress)
		api.Get("/projects/{id}/overview", s.handleGetProjectOverview)
		api.Get("/projects/{id}/file", s.handleGetProjectFile)
		api.Get("/projects/{id}/files", s.handleListProjectFiles)
		api.Get("/projects/{id}/prs", s.handleListProjectPRs)
		api.Get("/projects/{id}/github-issues", s.handleListProjectGitHubIssues)
		api.Patch("/projects/{id}", s.handleUpdateProject)
		api.Delete("/projects/{id}", s.handleDeleteProject)
		api.Get("/projects/{id}/deletion", s.handleGetProjectDeletion)
		api.Post("/projects/{id}/locations", s.handleAddProjectLocation)
		api.Delete("/projects/{id}/locations/{targetId}", s.handleRemoveProjectLocation)
		api.Get("/projects/{id}/folders", s.handleListProjectFolders)
		api.Post("/projects/{id}/folders", s.handleAddProjectFolders)
		api.Delete("/projects/{id}/folders/{folderId}", s.handleRemoveProjectFolder)
		api.Post("/projects/{id}/folders/{folderId}/primary", s.handleSetPrimaryProjectFolder)
		api.Put("/projects/{id}/folders/{folderId}/paths/{targetId}", s.handlePutProjectFolderPath)
		api.Delete("/projects/{id}/folders/{folderId}/paths/{targetId}", s.handleDeleteProjectFolderPath)

		// Issues (native issue tracker, sub-issues, links, comments, asks & GitHub import)
		s.mountIssueRoutes(api)

		// Automations (scheduled runs) and durable wake-ups (TON-168)
		s.mountAutomationRoutes(api)

		// Flows (a captain's drawn plan per request: steps linked to issues and crew)
		api.Get("/flows", s.handleListFlows)
		api.Post("/flows", s.handleCreateFlow)
		api.Get("/flows/{id}", s.handleGetFlow)
		api.Get("/flows/{id}/events", s.handleListFlowEvents)
		api.Patch("/flows/{id}", s.handleUpdateFlow)
		api.Delete("/flows/{id}", s.handleDeleteFlow)
		api.Put("/flows/{id}/spec", s.handleApplyFlowSpec)
		api.Post("/flows/{id}/steps", s.handleAddFlowStep)
		api.Patch("/flows/{id}/steps/{key}", s.handleUpdateFlowStep)
		api.Delete("/flows/{id}/steps/{key}", s.handleRemoveFlowStep)
		api.Post("/flows/{id}/proposals", s.handleCreateFlowProposal)
		api.Post("/flows/{id}/proposals/{pid}/accept", s.handleDecideFlowProposal(true))
		api.Post("/flows/{id}/proposals/{pid}/decline", s.handleDecideFlowProposal(false))

		// Outcomes (a captain's measurable goal: readings, budget, task plan, decisions)
		api.Get("/outcomes", s.handleListOutcomes)
		api.Post("/outcomes", s.handleCreateOutcome)
		api.Get("/outcomes/{id}", s.handleGetOutcome)
		api.Patch("/outcomes/{id}", s.handleUpdateOutcome)
		api.Delete("/outcomes/{id}", s.handleDeleteOutcome)
		api.Post("/outcomes/{id}/approve", s.handleApproveOutcome)
		api.Post("/outcomes/{id}/track", s.handleOutcomeAction("track"))
		api.Post("/outcomes/{id}/dismiss", s.handleOutcomeAction("dismiss"))
		api.Post("/outcomes/{id}/pause", s.handleOutcomeAction("pause"))
		api.Post("/outcomes/{id}/resume", s.handleOutcomeAction("resume"))
		api.Post("/outcomes/{id}/stop", s.handleOutcomeAction("stop"))
		api.Post("/outcomes/{id}/complete", s.handleCompleteOutcome)
		api.Put("/outcomes/{id}/tasks", s.handleSetOutcomeTasks)
		api.Post("/outcomes/{id}/readings", s.handleRecordOutcomeReading)
		api.Patch("/outcomes/{id}/readings/{rid}", s.handleEditOutcomeReading(false))
		api.Delete("/outcomes/{id}/readings/{rid}", s.handleEditOutcomeReading(true))
		api.Post("/outcomes/{id}/budget/request", s.handleRequestOutcomeBudget)
		api.Post("/outcomes/{id}/budget/decide", s.handleDecideOutcomeBudget)
		api.Post("/outcomes/{id}/proof/decide", s.handleDecideOutcomeProof)
		api.Post("/outcomes/{id}/links", s.handleLinkOutcome)
		api.Get("/outcomes/{id}/requests/{rid}", s.handleGetOutcomeRequest)
		// Captains & Fleet Supervision
		// Workstreams (TON-228): team captains.
		api.Get("/workstreams", s.handleListWorkstreams)
		api.Post("/workstreams", s.handleCreateWorkstream)
		api.Get("/workstreams/{id}", s.handleGetWorkstream)
		api.Patch("/workstreams/{id}", s.handleUpdateWorkstream)
		api.Put("/workstreams/{id}/members", s.handleSetWorkstreamMembers)
		api.Delete("/workstreams/{id}/members/me", s.handleLeaveWorkstream)
		api.Get("/workstreams/{id}/chat-binding", s.handleGetWorkstreamChatBinding)
		api.Put("/workstreams/{id}/chat-binding", s.handlePutWorkstreamChatBinding)
		api.Delete("/workstreams/{id}/chat-binding", s.handleDeleteWorkstreamChatBinding)
		api.Delete("/threads/{id}/queue/{queuedId}", s.handleWithdrawQueued)
		api.Post("/threads/{id}/queue/send-after-cut", s.handleSendAfterCut)
		api.Get("/captains", s.handleListCaptains)
		api.Post("/captains", s.handleCreateCaptain)
		api.Patch("/captains/{id}", s.handleUpdateCaptain)
		api.Get("/captains/{id}/crew", s.handleListCaptainCrew)
		api.Post("/captains/{id}/crew", s.handleRecruitCaptainCrew)
		api.Delete("/captains/{id}/crew/{threadId}", s.handleReleaseCaptainCrew)
		api.Get("/captains/{id}/prs", s.handleGetBotPRs)
		api.Get("/fleet/summary", s.handleFleetSummary)

		// Bots (Captains with a home folder; /api/captains stays as an alias)
		api.Get("/bots", s.handleListCaptains)
		api.Post("/bots", s.handleCreateCaptain)
		api.Get("/bots/{id}", s.handleGetBot)
		api.Get("/captains/{id}", s.handleGetBot)
		api.Patch("/bots/{id}", s.handleUpdateCaptain)
		api.Delete("/bots/{id}", s.handleDeleteBot)
		api.Get("/bots/{id}/crew", s.handleListCaptainCrew)
		api.Post("/bots/{id}/crew", s.handleRecruitCaptainCrew)
		api.Delete("/bots/{id}/crew/{threadId}", s.handleReleaseCaptainCrew)
		api.Get("/bots/{id}/soul", s.handleGetBotSoul)
		api.Put("/bots/{id}/soul", s.handlePutBotSoul)
		s.registerMemoryRoutes(api)
		api.Get("/bots/{id}/files", s.handleListBotFiles)
		api.Get("/bots/{id}/file", s.handleGetBotFile)
		api.Put("/bots/{id}/file", s.handlePutBotFile)
		api.Get("/bots/{id}/prs", s.handleGetBotPRs)
		api.Get("/bots/{id}/integrations", s.handleGetBotIntegrations)
		api.Get("/bots/{id}/stack", s.handleGetBotStack)

		// Composer Attachment Uploads (blobstore-backed streaming uploads up to 100 MB)
		api.Post("/attachments/upload", s.handleUploadAttachment)
		api.Get("/attachments/{id}", s.handleGetUploadedAttachment)
		api.Head("/attachments/{id}", s.handleGetUploadedAttachment)
		api.Delete("/attachments/{id}", s.handleDeleteUploadedAttachment)

		// Captain Drive (TON-222): workspace-scoped, captain-owned shared artifact storage
		api.Get("/drive/{captainId}/summary", s.handleGetDriveSummary)
		api.Get("/drive/{captainId}/entries", s.handleListDriveEntries)
		api.Get("/drive/{captainId}/stat", s.handleStatDriveEntry)
		api.Get("/drive/{captainId}/versions", s.handleListDriveVersions)
		api.Get("/drive/{captainId}/by-id/{entryId}", s.handleGetDriveEntryByID)
		api.Get("/drive/{captainId}/files/*", s.handleGetDriveFile)
		api.Head("/drive/{captainId}/files/*", s.handleGetDriveFile)
		api.Put("/drive/{captainId}/files/*", s.handlePutDriveFile)
		api.Delete("/drive/{captainId}/files/*", s.handleDeleteDriveEntry)
		api.Delete("/drive/{captainId}/files", s.handleDeleteDriveEntry)
		api.Post("/drive/{captainId}/upload", s.handleUploadDriveFile)
		api.Post("/drive/{captainId}/folders", s.handleCreateDriveFolder)
		api.Post("/drive/{captainId}/move", s.handleMoveDriveEntry)
		api.Post("/drive/{captainId}/restore", s.handleRestoreDriveVersion)

		// Threads & Turns
		api.Get("/threads", s.handleListThreads)
		api.Post("/threads", s.handleCreateThread)
		api.Get("/threads/{id}", s.handleGetThread)
		api.Get("/threads/{id}/history", s.handleGetThreadHistory)
		api.Get("/threads/{id}/attachments/{attachmentId}", s.handleGetThreadAttachment)
		api.Head("/threads/{id}/attachments/{attachmentId}", s.handleGetThreadAttachment)
		api.Get("/threads/{id}/context", s.handleGetThreadContext)
		api.Get("/threads/{id}/activity", s.handleGetThreadActivity)
		api.Get("/threads/{id}/chat", s.handleGetThreadChat)
		api.Get("/threads/{id}/related", s.handleGetRelatedThreads)
		api.Get("/threads/{id}/image", s.handleGetThreadImage)
		api.Get("/threads/{id}/git", s.handleGetThreadGit)
		api.Get("/threads/{id}/prs", s.handleGetThreadPRs)
		api.Post("/threads/{id}/worktree", s.handleSetThreadWorktree)
		api.Patch("/threads/{id}", s.handleUpdateThread)
		api.Post("/threads/{id}/read", s.handleMarkThreadRead)
		api.Post("/threads/{id}/unread", s.handleMarkThreadUnread)
		api.Delete("/threads/{id}", s.handleDeleteThread)
		api.Post("/threads/{id}/turns", s.handleSendTurn)
		api.Post("/threads/{id}/messages", s.handleSendThreadMessage)
		api.Get("/threads/{id}/turns/{turnId}/reactions", s.handleListTurnReactions)
		api.Get("/threads/{id}/turns/{turnId}/blocks/{blockId}/output", s.handleGetToolOutput)
		api.Get("/threads/{id}/crew-replies/{callId}", s.handleGetCrewReply)
		api.Post("/threads/{id}/for-owner", s.handleMarkTurnForOwner)
		api.Put("/threads/{id}/turns/{turnId}/reactions", s.handleSetTurnReaction)
		api.Post("/threads/{id}/turns/{turnId}/ad-claim", s.handleClaimAnswerAd)
		api.Post("/threads/{id}/turns/{turnId}/edit", s.handleEditTurn)
		api.Post("/threads/{id}/turns/{turnId}/retry", s.handleRetryLastTurn)
		api.Post("/threads/{id}/turns/{turnId}/rewind", s.handleRewindTurn)
		api.Post("/threads/{id}/turns/{turnId}/take-back", s.handleTakeBackMessage)
		api.Post("/threads/{id}/cancel", s.handleCancelTurn)
		api.Post("/threads/{id}/checkout/retry", s.handleRetryCheckout)
		api.Post("/threads/{id}/checkout/code", s.handleGetThreadCode)
		api.Post("/threads/{id}/steer", s.handleSteerTurn)
		api.Delete("/threads/{id}/steers/{steerId}", s.handleCancelSteer)
		api.Get("/threads/{id}/side-threads", s.handleListSideThreads)
		api.Post("/threads/{id}/side-threads", s.handleCreateSideThread)
		api.Post("/threads/{id}/btw", s.handleAskBtw)
		api.Delete("/threads/{id}/btw", s.handleClearBtw)
		api.Delete("/threads/{id}/btw/{btwId}", s.handleDeleteBtw)
		api.Post("/threads/{id}/compact", s.handleCompactThread)
		api.Post("/threads/{id}/plans/{planId}/decide", s.handleDecidePlan)
		api.Post("/threads/{id}/approvals/{approvalId}/decide", s.handleDecideApproval)
		api.Post("/threads/{id}/questions/{questionId}/answer", s.handleAnswerQuestion)
		api.Post("/threads/{id}/tasks/{taskId}/stop", s.handleStopTask)
		api.Post("/threads/{id}/tasks/{taskId}/resume", s.handleResumeTask)

		// Preferences & MCP Servers
		api.Get("/preferences", s.handleGetPreferences)
		api.Patch("/preferences", s.handleUpdatePreferences)
		api.Get("/mcp-servers", s.handleListMCPServers)
		api.Post("/mcp-servers", s.handleCreateMCPServer)
		api.Delete("/mcp-servers/{id}", s.handleDeleteMCPServer)

		// Billing (W5)
		s.mountBillingLimitRoutes(api)
		api.Get("/billing/plans", s.handleListBillingPlans)
		api.Get("/billing/account", s.handleGetBillingAccount)
		api.Get("/billing/ledger", s.handleListBillingLedger)
		api.Get("/billing/usage", s.handleGetBillingUsage)
		// Manual credit/plan grants (no payment) are operator-only: /api/admin/billing/* in
		// mountAdminRoutes. Workspace admins fund through /api/billing/checkout/* (Stripe).

		// Permission connectors & grants (W5)
		api.Get("/permissions/connectors", s.handleListPermissionConnectors)
		api.Post("/permissions/connectors/{id}/discover", s.handleDiscoverPermissionConnector)
		api.Get("/grants", s.handleListGrants)
		api.Post("/grants", s.handleCreateGrant)
		api.Post("/grants/check", s.handleCheckGrant)
		api.Delete("/grants/{id}", s.handleDeleteGrant)
		// W6: Admin observability (/api/admin/*)
		s.mountAdminRoutes(api)
		// W14: GitHub App, GitHub sign-in, users
		s.mountGitHubAppRoutes(api)
		// Settings → Integrations: GitHub connect/install, repos, webhooks
		s.mountIntegrationRoutes(api)
		// Productization: Email OTP, Google OAuth, Desktop/CLI auth, workspaces, invitations, skills, Stripe
		s.mountProductAuthRoutes(api)
		// W3: Environments & prebuilds
		s.mountEnvironmentRoutes(api)
		// W2: Cloud machines
		s.mountMachineRoutes(api)
		// TON-203: Cloud sandboxes
		s.mountCloudRoutes(api)
		// Developer mock sign-in (TON618_DEV_AUTH=1 only; see handlers_dev_auth.go)
		if s.devAuth {
			s.mountDevAuthRoutes(api)
		}

		// Auth & API keys (W4)
		api.Get("/auth/whoami", s.handleWhoAmI)
		api.Get("/api-keys", s.handleListAPIKeys)
		api.Post("/api-keys", s.handleCreateAPIKey)
		api.Delete("/api-keys/{id}", s.handleRevokeAPIKey)
		// TON-253: Agent-exposed sandbox previews
		s.mountSandboxPreviewAPIRoutes(api)
		// Connectors (Lark, GitHub) & Desktop browser
		s.mountConnectorAndBrowserRoutes(api)
	})

	// TON-253: Sandboxed preview proxy & static HTML previews (`/sandbox-preview/{id}[/*]`).
	s.mountSandboxPreviewPublicRoutes(r)

	// Desktop and daemon downloads of this server (TON-190).
	r.Get("/install.sh", s.handleInstallScript)
	if strings.TrimSpace(s.cfg.DownloadsDir) != "" {
		r.Handle("/downloads", s.downloadsHandler())
		r.Handle("/downloads/*", s.downloadsHandler())
	}

	// Optional static SPA bundle serving (single-port production/Docker mode).
	if webDist := strings.TrimSpace(s.cfg.WebDist); webDist != "" {
		r.NotFound(spaHandler(webDist).ServeHTTP)
	}

	return r
}

func spaHandler(distDir string) http.Handler {
	absDist, err := filepath.Abs(distDir)
	if err != nil {
		absDist = distDir
	}
	fileServer := http.FileServer(http.Dir(absDist))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/ws/") || strings.HasPrefix(r.URL.Path, "/gateway/") || r.URL.Path == "/gateway" || isSandboxPreviewPath(r.URL.Path) {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
			return
		}
		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath != "" {
			fullPath := filepath.Join(absDist, filepath.FromSlash(cleanPath))
			if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
				// Vite writes content-hashed bundles under assets/: a new build means new
				// names, so the browser keeps them for a year. Everything else (favicon,
				// index.html) keeps its name across builds and is revalidated.
				if strings.HasPrefix(cleanPath, "assets/") {
					w.Header().Set("Cache-Control", cacheImmutablePublic)
				} else {
					w.Header().Set("Cache-Control", cacheRevalidate)
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		indexPath := filepath.Join(absDist, "index.html")
		if _, err := os.Stat(indexPath); errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		// The app shell names the current hashed bundles; it must never outlive a deploy.
		w.Header().Set("Cache-Control", cacheRevalidate)
		http.ServeFile(w, r, indexPath)
	})
}

// --- JSON response & decoding helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	// An error body (4xx/5xx, including auth failures) is never stored, and a handler that
	// failed after setting cache validators (attachments, images) must not leave them behind.
	if status >= http.StatusBadRequest {
		forbidCaching(h)
		h.Del("Content-Disposition")
		h.Del("Content-Length")
	}
	noStoreByDefault(h)
	h.Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"code":    code,
		"error":   msg,
		"message": msg,
	})
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	// Allow up to 150 MiB JSON bodies to accommodate up to 10 base64-encoded 10 MB image attachments.
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 150<<20))
	if err := dec.Decode(dst); err != nil {
		// Only a genuinely empty body means "no input". A truncated payload fails with
		// io.ErrUnexpectedEOF and must be a 400, not silently decode to a half-filled struct.
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return nil
}

func handleDBError(w http.ResponseWriter, err error, notFoundMsg string) {
	status, code, msg := dbErrorResponse(err, notFoundMsg)
	writeError(w, status, code, msg)
}

func dbErrorResponse(err error, notFoundMsg string) (status int, code, msg string) {
	switch {
	case errors.Is(err, db.ErrWorkstreamTracker):
		return http.StatusConflict, "workstream_tracker", err.Error()
	case errors.Is(err, db.ErrNotFound):
		return http.StatusNotFound, "not_found", notFoundMsg
	case errors.Is(err, db.ErrConflict):
		return http.StatusConflict, "conflict", "this changed at the same time somewhere else; reload and try again"
	case db.Away(err):
		return http.StatusServiceUnavailable, errCodeDatabaseAway, databaseAwayMessage
	}
	logInternalError("internal_error", err)
	return http.StatusInternalServerError, "internal_error", "something went wrong on our side; try again"
}

// writeTurnBusy writes the 409 for a send or steer the live turn refused: turn_owner_only when
// it runs as another member (the client holds the message until the thread is idle), else
// turn_already_active.
func writeTurnBusy(w http.ResponseWriter, err error) {
	if errors.Is(err, turn.ErrTurnOwnerOnly) {
		writeError(w, http.StatusConflict, "turn_owner_only", "Another member's turn is running here. Your message will send when it ends.")
		return
	}
	writeError(w, http.StatusConflict, "turn_already_active", err.Error())
}
