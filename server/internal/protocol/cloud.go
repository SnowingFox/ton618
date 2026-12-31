package protocol

import "strings"

// Cloud sandboxes (TON-201/203). Mirrors packages/core/protocol/cloud.ts. Contract:
// docs/cloud/CONTRACT.md.
//
// A cloud sandbox is disposable compute for one thread (kind "thread") or one project's
// environment prebuild (kind "prebuild"). Sandbox rows are history: they are never deleted.

// TargetKindCloud is the per-workspace virtual target threads "in the cloud" point at. Its
// node is resolved per turn to the thread's live sandbox (`sandbox-<id>`).
const TargetKindCloud TargetKind = "cloud"

// CloudSandboxState is a sandbox's lifecycle state (design §4.2).
type CloudSandboxState string

const (
	CloudSandboxRequested CloudSandboxState = "requested" // a turn asked for it; admission pending
	CloudSandboxCreating  CloudSandboxState = "creating"  // provider create in flight
	CloudSandboxRunning   CloudSandboxState = "running"
	CloudSandboxPausing   CloudSandboxState = "pausing"
	CloudSandboxPaused    CloudSandboxState = "paused"
	CloudSandboxResuming  CloudSandboxState = "resuming"
	CloudSandboxKilling   CloudSandboxState = "killing"
	CloudSandboxKilled    CloudSandboxState = "killed" // terminal
	CloudSandboxFailed    CloudSandboxState = "failed" // terminal: never ran (admission or create failed)
)

// Terminal reports a state no transition leaves.
func (s CloudSandboxState) Terminal() bool {
	return s == CloudSandboxKilled || s == CloudSandboxFailed
}

// Live reports a state that holds (or is about to hold) provider resources.
func (s CloudSandboxState) Live() bool { return s != "" && !s.Terminal() }

// CloudSandboxDisplay is the UI grouping of states (design §4.2).
type CloudSandboxDisplay string

const (
	CloudDisplayStarting CloudSandboxDisplay = "starting" // requested | creating | resuming
	CloudDisplayRunning  CloudSandboxDisplay = "running"
	CloudDisplayPaused   CloudSandboxDisplay = "paused" // pausing | paused
	CloudDisplayEnded    CloudSandboxDisplay = "ended"  // killing | killed
	CloudDisplayFailed   CloudSandboxDisplay = "failed"
	// CloudDisplayUnavailable: a live sandbox whose service is down right now (never "failed";
	// its state is unchanged and it comes back when the service does).
	CloudDisplayUnavailable CloudSandboxDisplay = "unavailable"
)

// Display maps a state to its UI group ("working" is derived on the client from busy).
func (s CloudSandboxState) Display() CloudSandboxDisplay {
	switch s {
	case CloudSandboxRequested, CloudSandboxCreating, CloudSandboxResuming:
		return CloudDisplayStarting
	case CloudSandboxRunning:
		return CloudDisplayRunning
	case CloudSandboxPausing, CloudSandboxPaused:
		return CloudDisplayPaused
	case CloudSandboxKilling, CloudSandboxKilled:
		return CloudDisplayEnded
	case CloudSandboxFailed:
		return CloudDisplayFailed
	}
	return CloudDisplayEnded
}

// SandboxDisplay is the UI group of a sandbox row: Unavailable wins over the state's group for
// live sandboxes (a sandbox on a down service is never shown as failed).
func SandboxDisplay(state CloudSandboxState, unavailable bool) CloudSandboxDisplay {
	if unavailable && state.Live() {
		return CloudDisplayUnavailable
	}
	return state.Display()
}

// CloudSandboxStatesForDisplay expands display groups (the list filter) into states.
func CloudSandboxStatesForDisplay(groups []string) []CloudSandboxState {
	var out []CloudSandboxState
	seen := map[CloudSandboxState]bool{}
	add := func(ss ...CloudSandboxState) {
		for _, s := range ss {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	for _, g := range groups {
		switch strings.ToLower(strings.TrimSpace(g)) {
		case "starting":
			add(CloudSandboxRequested, CloudSandboxCreating, CloudSandboxResuming)
		case "running", "working":
			add(CloudSandboxRunning)
		case "paused":
			add(CloudSandboxPausing, CloudSandboxPaused)
		case "ended":
			add(CloudSandboxKilling, CloudSandboxKilled)
		case "failed":
			add(CloudSandboxFailed)
		case "unavailable":
			// Unavailable is a live sandbox on a down service; filtered on the row flag.
			add(CloudSandboxRunning, CloudSandboxPausing, CloudSandboxPaused, CloudSandboxResuming)
		case "live":
			add(CloudSandboxRequested, CloudSandboxCreating, CloudSandboxRunning, CloudSandboxPausing,
				CloudSandboxPaused, CloudSandboxResuming, CloudSandboxKilling)
		default:
			if st := CloudSandboxState(strings.ToLower(strings.TrimSpace(g))); st.Valid() {
				add(st)
			}
		}
	}
	return out
}

// Valid reports a known state.
func (s CloudSandboxState) Valid() bool {
	switch s {
	case CloudSandboxRequested, CloudSandboxCreating, CloudSandboxRunning, CloudSandboxPausing,
		CloudSandboxPaused, CloudSandboxResuming, CloudSandboxKilling, CloudSandboxKilled, CloudSandboxFailed:
		return true
	}
	return false
}

// CloudSandboxKind is what a sandbox serves.
type CloudSandboxKind string

const (
	CloudSandboxKindThread   CloudSandboxKind = "thread"
	CloudSandboxKindPrebuild CloudSandboxKind = "prebuild"
	CloudSandboxKindTest     CloudSandboxKind = "test" // the operator's connection test
)

// End reasons (cloud_sandboxes.end_reason; E2B kill_reason extended, design §4.3).
const (
	CloudEndRequest             = "request"
	CloudEndRetention           = "retention"
	CloudEndIdle                = "idle" // idle action = kill (D7 switch)
	CloudEndMaxRun              = "max_run"
	CloudEndThreadDeleted       = "thread_deleted"
	CloudEndMoved               = "moved"
	CloudEndReplaced            = "replaced" // a new one took its place, after a save that proved everything in it saved
	CloudEndTemplateOutdated    = "template_outdated"
	CloudEndLost                = "lost"
	CloudEndOrphan              = "orphan"
	CloudEndCreateFailed        = "create_failed"
	CloudEndOutOfCredits        = "out_of_credits"
	CloudEndLimitReached        = "limit_reached"
	CloudEndProviderUnavailable = "provider_unavailable"
	CloudEndAdmin               = "admin"
	CloudEndProviderError       = "provider_error"
	CloudEndPrebuildDone        = "prebuild_done" // a prebuild sandbox ended after saving its snapshot
	CloudEndBrokenSnapshot      = "broken_snapshot"
)

// Event types (cloud_sandbox_events.type, design §4.4).
const (
	CloudEventRequested         = "requested"
	CloudEventAdmissionRefused  = "admission_refused"
	CloudEventCreating          = "creating"
	CloudEventCreated           = "created"
	CloudEventCreateFailed      = "create_failed"
	CloudEventAgentConnected    = "agent_connected"
	CloudEventAgentDisconnected = "agent_disconnected"
	CloudEventUpdated           = "updated"
	CloudEventPausing           = "pausing"
	CloudEventPaused            = "paused"
	CloudEventPauseRefused      = "pause_refused"
	CloudEventResuming          = "resuming"
	CloudEventResumed           = "resumed"
	CloudEventKilling           = "killing"
	CloudEventKilled            = "killed"
	CloudEventTurnStarted       = "turn_started"
	CloudEventTurnEnded         = "turn_ended"
	CloudEventExtended          = "extended"
	CloudEventSetupStarted      = "setup_started"
	CloudEventSetupFinished     = "setup_finished"
	CloudEventSnapshotSaved     = "snapshot_saved"
	CloudEventSnapshotFailed    = "snapshot_failed"
	// CloudEventSnapshotExpired / CloudEventSnapshotMissing are written on the prebuild sandbox
	// that built the snapshot (when it still exists) and logged; snapshots also carry their own
	// status.
	CloudEventSnapshotExpired = "snapshot_expired"
	// CloudEventWIPPushed: before a kill, uncommitted work was committed as WIP on the thread's
	// own branch and pushed (data: branch, commit). The next sandbox gets it back by injection.
	// pulls instead of commit: no branch has the work any more, but these pull requests on GitHub have it.
	// Files on the secret deny list never go along: not_saved (at most 50 names, never content)
	// and not_saved_count say what stayed behind.
	CloudEventWIPPushed = "wip_pushed"
	// CloudEventWIPFailed: the WIP push before a kill, or the push at the end of a turn, did not
	// happen (data: branch, error, and not_saved, not_saved_count as above).
	CloudEventWIPFailed = "wip_failed"
	// CloudStateNotPushed (stateReason; error says why): ton618 refused to push the thread's branch,
	// for example because its commits contain a secret file. The sandbox has the only copy of the
	// work, so it is paused instead of ended.
	CloudStateNotPushed = "not_pushed"
	// CloudStateLeftOut: everything is saved except files that ton618 never saves, like .env. The error names them.
	CloudStateLeftOut = "left_out"
	// CloudStateWaits: only the person can push the work to its Git host. That is no failure. The error says what is known.
	CloudStateWaits = "waits_for_person"
	// CloudStateUnproven: the last save worked, but nothing proves that it was everything. The error says why.
	CloudStateUnproven = "unproven"
	// CloudEventCreateAttemptFailed: one service refused or failed a create; the next one is
	// tried (data: service_id, service_name, provider, error, retryable, provider_request_id).
	CloudEventCreateAttemptFailed = "create_attempt_failed"
	// CloudEventUnavailable / CloudEventAvailable: the service the sandbox lives on went down /
	// came back. The sandbox keeps its state; the UI shows "Unavailable".
	CloudEventUnavailable = "service_unavailable"
	CloudEventAvailable   = "service_available"
	// Interactive Shell / Desktop audit events (TON-224 / TON-225).
	CloudEventShellOpened = "shell_opened"
	CloudEventShellClosed = "shell_closed"
	// CloudEventShellJoined: somebody joined a shell that another person opened (data: pid, opened_by, opened_by_name).
	CloudEventShellJoined   = "shell_joined"
	CloudEventDesktopOpened = "desktop_opened"
	CloudEventDesktopClosed = "desktop_closed"
)

// Actor kinds on events.
const (
	CloudActorUser     = "user"
	CloudActorSystem   = "system"
	CloudActorPolicy   = "policy"
	CloudActorProvider = "provider"
	CloudActorTurn     = "turn"
)

// CloudSize is one rung of the deployment's size ladder (TON618_CLOUD_SIZES).
type CloudSize struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	VCPU     int    `json:"vcpu"`
	MemoryMB int    `json:"memoryMb"`
	DiskMB   int    `json:"diskMb"`
	// Template is the provider template for this size ("" = the provider's default template).
	Template string `json:"template,omitempty"`
	// RatePerHourMicros is the running estimate at the deployment's rates (0 = no rates).
	RatePerHourMicros int64 `json:"ratePerHourMicros,omitempty"`
}

// CloudProviderInfo describes one configured provider (GET /api/cloud).
type CloudProviderInfo struct {
	ID    string `json:"id"`    // "e2b" | "fake"
	Label string `json:"label"` // "E2B" | "Local test sandbox"
	// Available is false when the provider is configured but cannot place sandboxes now.
	Available bool `json:"available"`
	// Problem says why it is unavailable ("E2B endpoint unreachable", "API key rejected",
	// "Public URL not set"); empty when available.
	Problem   string `json:"problem,omitempty"`
	Isolation string `json:"isolation"` // microvm | gvisor | container | none
	// Capability flags the UI reads (pause, snapshots, metrics, logs, pty, desktop, ports).
	Pause          bool   `json:"pause"`
	MemoryPause    bool   `json:"memoryPause"`
	KeepsPaused    bool   `json:"keepsPaused"` // no timer of its own deletes a paused sandbox; else it gets none (TON-362)
	Snapshots      bool   `json:"snapshots"`
	MemorySnapshot bool   `json:"memorySnapshot"`
	Metrics        bool   `json:"metrics"`
	Logs           bool   `json:"logs"`
	Images         bool   `json:"images,omitempty"` // a project can bring its own base image
	PTY            bool   `json:"pty"`
	Desktop        bool   `json:"desktop"`
	Ports          bool   `json:"ports"`
	DesktopPort    int    `json:"desktopPort,omitempty"`
	Template       string `json:"template,omitempty"`
	OS             string `json:"os,omitempty"`
}

// CloudServiceHealth is a service's last health check.
type CloudServiceHealth string

const (
	CloudServiceHealthy   CloudServiceHealth = "healthy"
	CloudServiceUnhealthy CloudServiceHealth = "unhealthy" // last checks failed; circuit open
	CloudServiceUnknown   CloudServiceHealth = "unknown"   // not checked yet
	CloudServiceDisabled  CloudServiceHealth = "disabled"  // enabled = false
	CloudServiceMisconfig CloudServiceHealth = "misconfigured"
)

// CloudServiceE2BConfig is the endpoint config of an e2b service (same meaning as the official
// E2B SDK variables; design §3.4).
type CloudServiceE2BConfig struct {
	APIURL     string `json:"apiUrl,omitempty"`     // default https://api.<domain>
	SandboxURL string `json:"sandboxUrl,omitempty"` // one endpoint, header-routed (E2b-Sandbox-Id/-Port)
	Domain     string `json:"domain,omitempty"`     // default e2b.app; <port>-<id>.<domain> hosts
	// MemorySnapshots: "auto" (detect) | "true" | "false" (filesystem-only endpoint).
	MemorySnapshots string `json:"memorySnapshots,omitempty"`
	// CAPEM is an extra PEM CA bundle for a private-CA endpoint (public, not a secret).
	CAPEM string `json:"caPem,omitempty"`
	// Template overrides the base template name for this service ("" = server default).
	Template string `json:"template,omitempty"`
	// Desktop: "auto" (detect from template metadata/alias) | "true" | "false" (TON-223 / TON-225).
	Desktop string `json:"desktop,omitempty"`
	// DesktopPort overrides the VNC WebSocket port inside sandboxes (default 6080).
	DesktopPort int `json:"desktopPort,omitempty"`
}

// CloudService is one configured endpoint of a provider (operator-only; design §3.5). A
// provider type ("e2b") can have several services; creates try them in priority order.
type CloudService struct {
	ID       string `json:"id"`       // svc_<...>
	Name     string `json:"name"`     // admin label ("default", "us-east", ...)
	Provider string `json:"provider"` // provider type: "e2b" | "fake"
	// ProviderLabel is the provider's display name ("E2B").
	ProviderLabel string `json:"providerLabel"`
	Enabled       bool   `json:"enabled"`
	// Priority: lower is tried first.
	Priority int `json:"priority"`
	// MaxRunning caps live sandboxes on this service across all workspaces (0 = no cap).
	MaxRunning int `json:"maxRunning"`
	// WorkspaceID: only this workspace runs here, outside the limits and the bill of its plan ("" = everybody).
	WorkspaceID string `json:"workspaceId,omitempty"`
	// Source: "db" (added in admin) | "env" (seeded from E2B_* env; read-only endpoint + key).
	Source string                  `json:"source"`
	E2B    *CloudServiceE2BConfig  `json:"e2b,omitempty"`
	Open   *CloudServiceOpenConfig `json:"open,omitempty"`
	// APIKeySet / APIKeyHint: the key is write-only and sealed; only "set" and a 4-char hint
	// ("…3f9a") are ever returned.
	APIKeySet  bool   `json:"apiKeySet"`
	APIKeyHint string `json:"apiKeyHint,omitempty"`
	// Sizes overrides the deployment size ladder on this service (empty = deployment ladder).
	Sizes []CloudSize `json:"sizes,omitempty"`
	// Capabilities as last detected.
	Capabilities *CloudProviderInfo `json:"capabilities,omitempty"`
	// Health.
	Health              CloudServiceHealth `json:"health"`
	HealthError         string             `json:"healthError,omitempty"`
	LastCheckedAt       string             `json:"lastCheckedAt,omitempty"`
	LatencyMS           int64              `json:"latencyMs,omitempty"`
	ConsecutiveFailures int                `json:"consecutiveFailures,omitempty"`
	// CircuitOpenUntil: creates skip this service until then (after N consecutive failures).
	CircuitOpenUntil string `json:"circuitOpenUntil,omitempty"`
	Running          int    `json:"running"`
	CreatedAt        string `json:"createdAt,omitempty"`
	UpdatedAt        string `json:"updatedAt,omitempty"`
}

// CloudServiceInput creates or patches a service (POST/PATCH /api/admin/cloud/services).
// APIKey is write-only: "" on PATCH keeps the stored key.
type CloudServiceInput struct {
	Name       *string `json:"name,omitempty"`
	Provider   string  `json:"provider,omitempty"`
	Enabled    *bool   `json:"enabled,omitempty"`
	Priority   *int    `json:"priority,omitempty"`
	MaxRunning *int    `json:"maxRunning,omitempty"`
	// WorkspaceID can be set only when the service is made.
	WorkspaceID string                  `json:"workspaceId,omitempty"`
	E2B         *CloudServiceE2BConfig  `json:"e2b,omitempty"`
	Open        *CloudServiceOpenConfig `json:"open,omitempty"`
	APIKey      string                  `json:"apiKey,omitempty"`
	Sizes       *[]CloudSize            `json:"sizes,omitempty"`
}

// CloudServiceReorderInput is POST /api/admin/cloud/services/reorder: ids in the new priority
// order (first = tried first). Services not listed keep their relative order after them.
type CloudServiceReorderInput struct {
	IDs []string `json:"ids"`
}

// CloudServiceTestResult is POST /api/admin/cloud/services/{id}/test.
type CloudServiceTestResult struct {
	OK        bool               `json:"ok"`
	Health    CloudServiceHealth `json:"health"`
	Error     string             `json:"error,omitempty"`
	LatencyMS int64              `json:"latencyMs"`
	// Steps: "health", "auth", "list" with ok/error each.
	Steps        []CloudServiceTestStep `json:"steps"`
	Capabilities *CloudProviderInfo     `json:"capabilities,omitempty"`
	RequestID    string                 `json:"requestId,omitempty"`
}

type CloudServiceTestStep struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	MS    int64  `json:"ms"`
}

// CloudConfig is GET /api/cloud: is Cloud on here, with which provider, sizes and limits,
// and how many sandboxes are running in the caller's workspace.
type CloudConfig struct {
	Enabled  bool               `json:"enabled"`
	Provider *CloudProviderInfo `json:"provider,omitempty"`
	Sizes    []CloudSize        `json:"sizes"`
	// DefaultSize is the size new sandboxes get without a project override: the workspace's
	// default when set, else the deployment's.
	DefaultSize string `json:"defaultSize"`
	// DeploymentDefaultSize / WorkspaceDefaultSize: where DefaultSize comes from (TON-209,
	// "Default size" in Devices › Cloud). WorkspaceDefaultSize "" = the deployment default.
	DeploymentDefaultSize string `json:"deploymentDefaultSize,omitempty"`
	WorkspaceDefaultSize  string `json:"workspaceDefaultSize,omitempty"`
	// OwnRunning is about the caller's sandboxes over all workspaces. It is missing where nobody has such a limit, and for
	// agents that are no captain.
	OwnRunning *CloudRunning `json:"ownRunning,omitempty"`
	// CanSetDefaultSize: the caller is a workspace owner or admin.
	CanSetDefaultSize bool `json:"canSetDefaultSize,omitempty"`
	// CrewPerSandbox is how many crew threads may work in one sandbox, 1 = never share, up to MaxCrewPerSandbox (TON-430).
	// CrewPerSandboxSet: an owner or admin has set it. Whoever may set the default size may set it.
	CrewPerSandbox    int  `json:"crewPerSandbox,omitempty"`
	CrewPerSandboxSet bool `json:"crewPerSandboxSet,omitempty"`
	MaxCrewPerSandbox int  `json:"maxCrewPerSandbox,omitempty"`
	// RatesSet: the deployment has per-second rates, so sizes may show a price.
	RatesSet bool        `json:"ratesSet,omitempty"`
	Limits   CloudLimits `json:"limits"`
	// Running counts the caller's workspace sandboxes in running|pausing|resuming|creating.
	Running int `json:"running"`
	// RatePerHourMicros is the estimate for the default size (micro-USD per running hour).
	RatePerHourMicros int64 `json:"ratePerHourMicros"`
	// Services is the user-visible summary: provider label + service name + up/down, in
	// priority order (no endpoints, keys or health detail; those are operator-only).
	Services []CloudServiceSummary `json:"services,omitempty"`
	// Images: a project can bring its own base image, because a service here can start one.
	Images bool `json:"images,omitempty"`
	// Copies: this server keeps copies of the files of sleeping sandboxes, so people have to read about it (TON-362).
	Copies bool `json:"copies,omitempty"`
}

// CloudServiceSummary is what a member sees of a service.
type CloudServiceSummary struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	ProviderLabel string `json:"providerLabel"`
	Available     bool   `json:"available"`
}

// CloudDefaultSizeInput is PATCH /api/cloud/default-size {size} ("" = the deployment default).
type CloudDefaultSizeInput struct {
	Size string `json:"size"`
}

// CloudThreadRef is the thread a sandbox serves, for rows and the detail header.
type CloudThreadRef struct {
	ID    string `json:"id"`
	Code  string `json:"code,omitempty"` // TH-123
	Title string `json:"title,omitempty"`
}

// CloudSandbox is one sandbox record (GET /api/cloud/sandboxes[/{id}]).
type CloudSandbox struct {
	CloudSharedThreads
	ID          string           `json:"id"` // sbx_<ulid>
	WorkspaceID string           `json:"workspaceId,omitempty"`
	OwnerUserID string           `json:"ownerUserId,omitempty"`
	OwnerName   string           `json:"ownerName,omitempty"`
	Kind        CloudSandboxKind `json:"kind"`
	ThreadID    string           `json:"threadId,omitempty"`
	Thread      *CloudThreadRef  `json:"thread,omitempty"`
	ProjectID   string           `json:"projectId,omitempty"`
	ProjectName string           `json:"projectName,omitempty"`
	Provider    string           `json:"provider"`
	// ProviderLabel is the provider's display name ("E2B").
	ProviderLabel string `json:"providerLabel,omitempty"`
	// ServiceID / ServiceName: the provider service the sandbox lives on (pinned for life).
	ServiceID   string `json:"serviceId,omitempty"`
	ServiceName string `json:"serviceName,omitempty"`
	// RequestID is the ton618 request id (req_…): sent as X-Request-Id on every provider call
	// for this sandbox and stored on each event. Users quote it when something goes wrong.
	RequestID   string `json:"requestId"`
	ProviderRef string `json:"providerRef,omitempty"` // provider sandbox id (copyable)
	// Unavailable: the service it lives on is down right now (state unchanged, not failed);
	// Display is then "unavailable" and ServiceProblem says why.
	Unavailable    bool   `json:"unavailable,omitempty"`
	ServiceProblem string `json:"serviceProblem,omitempty"`
	// Attempts is how many services a create tried (1 = first choice; >1 = it failed over).
	Attempts    int               `json:"attempts,omitempty"`
	Region      string            `json:"region,omitempty"`
	Template    string            `json:"template,omitempty"`
	StartedFrom string            `json:"startedFrom,omitempty"` // snapshot | template
	Size        string            `json:"size,omitempty"`
	VCPU        int               `json:"vcpu,omitempty"`
	MemoryMB    int               `json:"memoryMb,omitempty"`
	DiskMB      int               `json:"diskMb,omitempty"`
	State       CloudSandboxState `json:"state"`
	// Display is the UI group of State (starting|running|paused|ended|failed).
	Display     CloudSandboxDisplay `json:"display"`
	StateReason string              `json:"stateReason,omitempty"`
	// Busy is true while a turn (or a prebuild) holds the sandbox: the UI shows "Working".
	Busy      bool   `json:"busy,omitempty"`
	PauseMode string `json:"pauseMode,omitempty"` // full | filesystem
	// AgentConnected: the ton618 daemon inside is on /ws/nodes now.
	AgentConnected bool   `json:"agentConnected,omitempty"`
	RequestedAt    string `json:"requestedAt"`
	StartedAt      string `json:"startedAt,omitempty"`
	LastRunningAt  string `json:"lastRunningAt,omitempty"`
	LastActiveAt   string `json:"lastActiveAt,omitempty"`
	// ExpiresAt: running = when the idle action fires (TTL); paused = when retention deletes it.
	ExpiresAt string `json:"expiresAt,omitempty"`
	PausedAt  string `json:"pausedAt,omitempty"`
	EndedAt   string `json:"endedAt,omitempty"`
	EndReason string `json:"endReason,omitempty"`
	// RunSeconds is metered running time over all runs (paused time excluded), as of
	// MeteredAt. While running, the UI shows RunSeconds + (now - MeteredAt) live.
	RunSeconds int64  `json:"runSeconds"`
	MeteredAt  string `json:"meteredAt,omitempty"`
	// CostMicros is the estimate at the configured rates (micro-USD).
	CostMicros int64  `json:"costMicros"`
	Runs       int    `json:"runs"` // execution count (create + every resume)
	Error      string `json:"error,omitempty"`
	// Used: a turn, a shell, a desktop or an edit in the browser ran in it (TON-362). It is deleted only when
	// a person says so or at KeepUntil. WorkLost: the provider lost it. SavedAt: the last push or copy of its
	// work. PauseError: why it can't be paused now.
	Used       bool   `json:"used,omitempty"`
	UseCount   int64  `json:"useCount,omitempty"`
	Failure    int64  `json:"failure,omitempty"`    // the number of the failed save that nothing has settled. With ID and UseCount: CloudDiskUse
	SavesFirst bool   `json:"savesFirst,omitempty"` // when a person ends it now, its work is saved first
	Spare      bool   `json:"spare,omitempty"`      // no thread uses it any more, but its service still has it
	KeepUntil  string `json:"keepUntil,omitempty"`
	WorkLost   bool   `json:"workLost,omitempty"`
	SavedAt    string `json:"savedAt,omitempty"`
	// SavedPulls: the pull requests on GitHub that have its work, where no branch has it any more (TON-469).
	SavedPulls []int `json:"savedPulls,omitempty"`
	// CopiedAt: the newest checked copy of its files on the server (TON-362). CopyUntil: until when that is kept, once it has ended.
	CopiedAt   string `json:"copiedAt,omitempty"`
	CopyUntil  string `json:"copyUntil,omitempty"`
	PauseError string `json:"pauseError,omitempty"`
	// Pushed is what the last save knows about the work in it: all | not | unknown, "" when nothing is said. Files are never saved, like
	// .env, and are only here. SaveReason is why the work can't be saved. The page puts them into words (TON-639); Error stays the whole text.
	Pushed     string   `json:"pushed,omitempty"`
	Files      []string `json:"files,omitempty"`
	SaveReason string   `json:"saveReason,omitempty"`
	// Warned: its person has seen that work in it is not saved.
	Warned bool `json:"warned,omitempty"`
	// RoomRunsOut: its work waits for its person, and its service keeps almost as many sandboxes as it may.
	RoomRunsOut bool `json:"roomRunsOut,omitempty"`
	// SetupSteps: a prebuild sandbox's build steps (TON-209), the same rows as the project's
	// Cloud snapshots list. Owner/admin view only.
	SetupSteps []CheckoutStep `json:"setupSteps,omitempty"`
}

// CloudThreadUsage is GET /api/threads/{id}/cloud-usage: every sandbox the thread used, and its
// newest one (live or ended) so the footer can say "Ended · idle timeout" and switch to the next
// sandbox without a reload (TON-209). Cost fields are 0 for viewers who don't see costs.
type CloudThreadUsage struct {
	Sandboxes  int           `json:"sandboxes"`
	Runs       int           `json:"runs"`
	RunSeconds int64         `json:"runSeconds"`
	CostMicros int64         `json:"costMicros"`
	ShowsCost  bool          `json:"showsCost"`
	Latest     *CloudSandbox `json:"latest,omitempty"`
}

// CloudSandboxEvent is one lifecycle log row.
type CloudSandboxEvent struct {
	ID        int64  `json:"id"`
	SandboxID string `json:"sandboxId"`
	Type      string `json:"type"`
	FromState string `json:"fromState,omitempty"`
	ToState   string `json:"toState,omitempty"`
	Reason    string `json:"reason,omitempty"`
	ActorKind string `json:"actorKind,omitempty"`
	ActorID   string `json:"actorId,omitempty"`
	ActorName string `json:"actorName,omitempty"`
	TurnID    string `json:"turnId,omitempty"`
	TurnNo    int    `json:"turnNo,omitempty"` // which turn of the sandbox it is, from 1
	// Thread is that of a turn that started, when the reader can open it: a shared sandbox has several.
	Thread *CloudThreadRef `json:"thread,omitempty"`
	Run    int             `json:"run,omitempty"`
	// RequestID: the ton618 request id of the call that caused the event (the sandbox's own,
	// or the per-call id for admin/user actions). ProviderRequestID: the provider's own request
	// or trace id from the response, when it returns one.
	RequestID         string         `json:"requestId,omitempty"`
	ProviderRequestID string         `json:"providerRequestId,omitempty"`
	ServiceID         string         `json:"serviceId,omitempty"`
	ServiceName       string         `json:"serviceName,omitempty"`
	Data              map[string]any `json:"data,omitempty"`
	At                string         `json:"at"`
}

// CloudSandboxDetail is GET /api/cloud/sandboxes/{id}: the record, its newest 50 events (oldest
// first; 200 for an operator) and whether the caller may act on it.
type CloudSandboxDetail struct {
	Sandbox   CloudSandbox        `json:"sandbox"`
	Events    []CloudSandboxEvent `json:"events"`
	Older     string              `json:"older,omitempty"` // events?before= for those before them, "" = none
	CanManage bool                `json:"canManage"`
	// Capabilities of its provider (logs/metrics panels, Pause action).
	Provider *CloudProviderInfo `json:"provider,omitempty"`
	// Copies are the checked copies of its disk, the newest first. Only for somebody who can open every thread in them.
	Copies []CloudDiskCopy `json:"copies,omitempty"`
}

// CloudSandboxPage is a list page (cursor = opaque "next").
type CloudSandboxPage struct {
	Sandboxes []CloudSandbox `json:"sandboxes"`
	Next      string         `json:"next,omitempty"`
}

// CloudDiskUse is a disk as a person saw it: which one, how often it was used by then, and what was not saved. A request to
// delete it carries that back, so it never deletes another disk or later work. So does the note that they were warned.
type CloudDiskUse struct {
	ID      string `json:"id"` // the sandbox. The provider's own name for a disk is not unique
	Use     int64  `json:"use"`
	Failure int64  `json:"failure,omitempty"` // the number of the failed save they saw (0 = none)
}

// CloudEndSeen is what a person saw when they chose to end a sandbox (POST /api/cloud/sandboxes/{id}/kill). NoSave: they were
// told that its work is not saved first, because it does not run or because a save has failed.
type CloudEndSeen struct {
	CloudDiskUse
	NoSave bool `json:"noSave,omitempty"`
}

// CloudKeptLimit is how many sandboxes a service keeps, and how many it may (TON618_CLOUD_MAX_KEPT_SERVICE).
type CloudKeptLimit struct {
	ServiceName string `json:"serviceName"`
	Kept        int    `json:"kept"`
	Limit       int    `json:"limit"`
}

// CloudKept is what a server operator should know about kept sandboxes (GET /api/admin/cloud/kept).
type CloudKept struct {
	// CantPause: running sandboxes whose last pause the provider refused.
	CantPause []CloudSandbox `json:"cantPause"`
	// CantSave: past their date, but their last save has no result yet. They are kept until it has one.
	CantSave []CloudSandbox `json:"cantSave"`
	// Waiting is how many are past their date and wait for their person: they have not been warned long enough, or
	// nothing proves that their work is saved.
	Waiting int `json:"waiting"`
	// ForPerson is how many wait until their person pushes the work or lets it go, before their date too.
	ForPerson int `json:"forPerson,omitempty"`
	// NearLimit: services that keep almost as many sandboxes as they may. At the limit nobody gets a new one there.
	NearLimit []CloudKeptLimit `json:"nearLimit,omitempty"`
	// Leftovers: disks that no thread uses any more and that may have work. Only an operator ends them.
	Leftovers []CloudSandbox `json:"leftovers"`
	// Copies: why disks that wait for a copy get none now.
	Copies []CloudCopyLimit `json:"copies,omitempty"`
}

const (
	CloudCopyLimitService = "service_day" // the time of the whole service for 24 hours is used up
	CloudCopyLimitSandbox = "sandbox_day"
	CloudCopyLimitBalance = "balance" // the prepaid balance is low
)

// CloudAdminOverview is GET /api/admin/cloud: services grouped by provider type, plus deployment
// defaults (base template and size ladder).
type CloudAdminOverview struct {
	Providers []CloudAdminProvider `json:"providers"`
	// EnvSeeded: E2B_* env is set; its service is the read-only "default" (source "env").
	EnvSeeded bool `json:"envSeeded"`
	// DefaultTemplate is TON618_E2B_TEMPLATE (default "ton618-agent").
	DefaultTemplate string `json:"defaultTemplate,omitempty"`
	// DefaultSize is TON618_CLOUD_DEFAULT_SIZE (default "large").
	DefaultSize string `json:"defaultSize,omitempty"`
	// Sizes is the deployment's size ladder (TON618_CLOUD_SIZES, else Large / XL).
	Sizes []CloudSize `json:"sizes,omitempty"`
}

// CloudAdminProvider is one provider type with its services (priority order).
type CloudAdminProvider struct {
	ID       string         `json:"id"`    // "e2b"
	Label    string         `json:"label"` // "E2B"
	Services []CloudService `json:"services"`
}

// CloudSandboxMetric is one resource sample.
type CloudSandboxMetric struct {
	At         string  `json:"at"`
	CPUCount   int     `json:"cpuCount"`
	CPUUsedPct float64 `json:"cpuUsedPct"`
	MemUsed    int64   `json:"memUsed"`
	MemTotal   int64   `json:"memTotal"`
	DiskUsed   int64   `json:"diskUsed"`
	DiskTotal  int64   `json:"diskTotal"`
}

// CloudSandboxLogLine is one provider log line.
type CloudSandboxLogLine struct {
	At      string `json:"at"`
	Level   string `json:"level,omitempty"`
	Message string `json:"message"`
}

// CloudSandboxLogPage is GET /api/cloud/sandboxes/{id}/logs.
type CloudSandboxLogPage struct {
	Lines []CloudSandboxLogLine `json:"lines"`
	Next  string                `json:"next,omitempty"`
}

// A project has one snapshot (TON-614), of its repository's default branch: no history, no checkpoints. Another project of the same
// repository has its own.
// A snapshot that started no sandbox for TON618_CLOUD_SNAPSHOT_EXPIRE_AFTER (default 7 days)
// expires: deleted at its service and its row removed.
type CloudSnapshotStatus string

const (
	CloudSnapshotNone     CloudSnapshotStatus = "none"
	CloudSnapshotQueued   CloudSnapshotStatus = "queued"
	CloudSnapshotBuilding CloudSnapshotStatus = "building"
	CloudSnapshotReady    CloudSnapshotStatus = "ready"
	CloudSnapshotFailed   CloudSnapshotStatus = "failed"
	// CloudSnapshotMissing: the service evicted it on its own; lookups fall back.
	CloudSnapshotMissing CloudSnapshotStatus = "missing"
)

// Prebuild triggers.
const (
	CloudTriggerFirstUse = "first_use"
	CloudTriggerConfig   = "config"
	CloudTriggerLockfile = "lockfile"
	CloudTriggerManual   = "manual"
	CloudTriggerBroken   = "broken"
	CloudTriggerMoved    = "moved"  // the default branch has new commits, and the snapshot is a day old
	CloudTriggerBranch   = "branch" // only in rows from before TON-614
)

// NormalizeRepoRemote turns a git remote into a stable key: "host/owner/repo", lowercase host,
// no scheme, user, ".git" or trailing slash ("" when it is not a remote).
func NormalizeRepoRemote(remote string) string {
	s := strings.TrimSpace(remote)
	if s == "" {
		return ""
	}
	fullPath := RepoFullPath(s)
	if fullPath == "" {
		return ""
	}
	host := ""
	switch {
	case strings.Contains(s, "://"):
		rest := s[strings.Index(s, "://")+3:]
		if at := strings.LastIndex(rest[:strings.IndexByte(rest+"/", '/')], "@"); at >= 0 {
			rest = rest[at+1:]
		}
		host = rest[:strings.IndexByte(rest+"/", '/')]
	default:
		i := strings.Index(s, ":")
		host = s[:i]
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, ":443"))
	if host == "" {
		host = "github.com"
	}
	return host + "/" + fullPath
}

// CloudSnapshot is one git-keyed snapshot.
type CloudSnapshot struct {
	ID              string              `json:"id"`   // snp_<…>
	Repo            string              `json:"repo"` // normalized remote "github.com/acme/web"
	Branch          string              `json:"branch"`
	IsDefaultBranch bool                `json:"isDefaultBranch"`
	Status          CloudSnapshotStatus `json:"status"`
	// SourceCommit of the primary repo; OtherRepoCommits for multi-repo projects (url → sha).
	SourceCommit     string            `json:"sourceCommit,omitempty"`
	OtherRepoCommits map[string]string `json:"otherRepoCommits,omitempty"`
	SizeBytes        int64             `json:"sizeBytes,omitempty"`
	SnapshotAt       string            `json:"snapshotAt,omitempty"`
	LastUsedAt       string            `json:"lastUsedAt,omitempty"`
	// ExpiresAt = (lastUsedAt, else snapshotAt) + expire-after.
	ExpiresAt       string `json:"expiresAt,omitempty"`
	Provider        string `json:"provider,omitempty"`
	ServiceID       string `json:"serviceId,omitempty"`
	ServiceName     string `json:"serviceName,omitempty"`
	Size            string `json:"size,omitempty"`
	Trigger         string `json:"trigger,omitempty"`
	BuildSandboxID  string `json:"buildSandboxId,omitempty"`
	BuildStartedAt  string `json:"buildStartedAt,omitempty"`
	BuildFinishedAt string `json:"buildFinishedAt,omitempty"`
	Error           string `json:"error,omitempty"`
	// HasSnapshot: a usable snapshot exists (it may predate a failed or running build).
	HasSnapshot bool `json:"hasSnapshot"`
	// Name is the stable snapshot display name ("ton618-<repo>-<hash>:<branch>").
	Name string `json:"name,omitempty"`
	// BuildSteps are the last (or running) build's steps (TON-209): start_sandbox, clone,
	// initialize, scrub, snapshot, saved; each with status, duration and detail (commit, bytes,
	// request id). A failed step carries the last lines of its log in Output.
	BuildSteps []CheckoutStep `json:"buildSteps,omitempty"`
	// BuildRequestID is the request id of the last build's sandbox.
	BuildRequestID string `json:"buildRequestId,omitempty"`
}

// Snapshot build step ids (CloudSnapshot.BuildSteps, CloudSandbox.SetupSteps of a prebuild).
const (
	SnapshotStepStart    = "start_sandbox" // "Start sandbox" (detail: request id)
	SnapshotStepClone    = "clone"         // "Clone <repo>" (detail: branch @ commit)
	SnapshotStepInit     = "initialize"    // "Run initialize script" (skipped: no script)
	SnapshotStepScrub    = "scrub"         // "Scrub secrets"
	SnapshotStepSnapshot = "snapshot"      // "Take snapshot"
	SnapshotStepSaved    = "saved"         // "Save <name>" (detail: size)
)

// CloudProjectSnapshots is GET /api/projects/{id}/cloud-snapshots: the snapshots of the
// project's primary repo, default branch first.
type CloudProjectSnapshots struct {
	ProjectID string `json:"projectId"`
	Supported bool   `json:"supported"` // a service supports snapshots
	// HostAllowsNone: the project's Git host wants none of its code in a snapshot. Supported is false then.
	HostAllowsNone bool `json:"hostAllowsNone,omitempty"`

	Enabled       bool            `json:"enabled"` // "Use cloud snapshots" (environment toggle)
	Repo          string          `json:"repo,omitempty"`
	DefaultBranch string          `json:"defaultBranch,omitempty"`
	Snapshots     []CloudSnapshot `json:"snapshots"`
	// ExpireAfterSeconds is the unused-expiry window (14 days by default).
	ExpireAfterSeconds int64 `json:"expireAfterSeconds"`
}

// Cloud turn error codes (TurnRecord.ErrorCode; the request id is TurnRecord.SandboxRequestID).
const (
	CloudErrSandboxStartFailed = "sandbox_start_failed"
	CloudErrWorkElsewhere      = "sandbox_work_elsewhere" // its work is only in a shared sandbox that it may no longer use
	CloudErrOutOfCredits       = "out_of_credits"
	// CloudErrLimitReached: too much runs at once (CheckoutPlace). A turn waits first, and fails with it after 30 minutes.
	CloudErrLimitReached = "limit_reached"
	// CloudErrKeptLimitReached: too many sandboxes are kept, running or paused. No kept one is deleted for a new one.
	CloudErrKeptLimitReached = "kept_limit_reached"
	// CloudErrFull: the services have no place left for anybody. The person can do nothing about it.
	CloudErrFull = "cloud_full"
	// CloudErrPlanSize: the size is above the largest of the workspace's plan.
	CloudErrPlanSize    = "plan_size"
	CloudErrUnavailable = "cloud_unavailable"
	// CloudErrHarnessMissing: the thread's harness CLI isn't in the sandbox and couldn't be
	// installed ("OpenCode isn't available in this cloud sandbox · Switch harness").
	CloudErrHarnessMissing = "harness_missing"
	// CloudErrRunLimit: the sandbox ran for as long as it may without a pause, so its turn ended.
	CloudErrRunLimit = "run_limit_reached"
)

// CloudUsage is the Cloud block of GET /api/usage/summary (TON-203): running time, sandbox
// count and cost over the range, plus a series aligned with UsageSummary.buckets.
type CloudUsage struct {
	Seconds int64 `json:"seconds"`
	// Sandboxes started (created or resumed at least once) in the range.
	Sandboxes int   `json:"sandboxes"`
	Micros    int64 `json:"micros"`
	// Series per bucket (same length and order as UsageSummary.buckets).
	SecondsSeries []int64 `json:"secondsSeries"`
	MicrosSeries  []int64 `json:"microsSeries"`
	// IncludedSeconds / IncludedRemaining: the plan's included machine minutes this period, in seconds (0 = none).
	IncludedSeconds   int64 `json:"includedSeconds"`
	IncludedRemaining int64 `json:"includedRemaining"`
}

// Sandbox status stages (StreamEvent type "sandbox_status", Status = stage).
const (
	SandboxStageRequesting = "requesting"
	SandboxStageStarting   = "starting"
	SandboxStageResuming   = "resuming"
	SandboxStageConnecting = "connecting" // waiting for the daemon inside to register
	SandboxStageReady      = "ready"
	SandboxStageFailed     = "failed"
	// SandboxStageUnavailable: the sandbox's service is down; the turn starts a fresh sandbox
	// on another service (message says which).
	SandboxStageUnavailable = "unavailable"
)

// SandboxStatusEvent fields on protocol.StreamEvent: Status (stage), Message, SandboxID,
// StartedFrom, RequestID.

// CloudRequestIDPrefix starts every ton618 sandbox request id ("req_" + 24 lowercase base32
// chars, generated in internal/sandbox).
const CloudRequestIDPrefix = "req_"

// CloudServiceUpdatedEvent: a service changed (health, priority, enabled), operator-scoped.
const CloudServiceUpdatedEvent = "cloud_service.updated"

// CloudSandboxUpdatedEvent is the WorkspaceEvent type for a sandbox change; the sandbox is in
// WorkspaceEvent.Sandbox. CloudSnapshotUpdatedEvent carries WorkspaceEvent.CloudSnapshot and
// WorkspaceEvent.ProjectIDs (every project on that repo).
const (
	CloudSandboxUpdatedEvent  = "cloud_sandbox.updated"
	CloudSnapshotUpdatedEvent = "cloud_snapshot.updated"
)
