package sandbox

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Store is the slice of *db.DB the service uses (tests may wrap it).
type Store interface {
	ListCloudServices(ctx context.Context) ([]db.CloudServiceRow, error)
	DeleteCloudService(ctx context.Context, id string) error
	TouchCreatingCloudSandbox(ctx context.Context, id string) error
	ReorderCloudServices(ctx context.Context, ids []string) error
	GetCloudService(ctx context.Context, id string) (db.CloudServiceRow, error)
	UpsertCloudService(ctx context.Context, s db.CloudServiceRow, keepKey bool) (db.CloudServiceRow, error)
	SaveCloudService(ctx context.Context, s db.CloudServiceRow, keepKey bool, check func(all []db.CloudServiceRow) error) (db.CloudServiceRow, error)
	SetCloudServiceHealth(ctx context.Context, id string, h db.CloudServiceHealthUpdate) error
	CountLiveCloudSandboxesByService(ctx context.Context) (map[string]int, error)

	CreateCloudSandbox(ctx context.Context, s db.CloudSandboxRow, ev db.CloudEventRow) (db.CloudSandboxRow, error)
	AdmitCreateCloudSandbox(ctx context.Context, s db.CloudSandboxRow, limits db.CloudLimits, candidates []db.CloudServiceAdmission, evRequested, evCreating db.CloudEventRow) (db.CloudAdmissionOutcome, error)
	AdmitResumeCloudSandbox(ctx context.Context, id string, expectVersion int64, workspaceID string, svc db.CloudServiceAdmission, limits db.CloudLimits, evResuming db.CloudEventRow) (db.CloudAdmissionOutcome, error)
	GetTurnHold(ctx context.Context) (db.TurnHold, error)
	BeginCloudStart(ctx context.Context, id string) error
	EndCloudStart(ctx context.Context, id string) error
	GetCloudSandbox(ctx context.Context, id string) (db.CloudSandboxRow, error)
	GetLiveThreadSandbox(ctx context.Context, threadID string) (db.CloudSandboxRow, error)
	CloudThreadWorksOnFolder(ctx context.Context, threadID string) (bool, error)
	TransitionCloudSandbox(ctx context.Context, id string, expectVersion int64, to protocol.CloudSandboxState, patch db.CloudSandboxPatch, ev *db.CloudEventRow) (db.CloudSandboxRow, error)
	// The rules about used sandboxes live in the database (repo_cloud_end.go, _save.go, _inventory.go).
	UseCloudSandbox(ctx context.Context, id string) (db.CloudSandboxRow, error)
	SeeCloudScreens(ctx context.Context, sandboxID string, input, active time.Time) (lastInput, lastActive time.Time, err error)
	LastCloudTurn(ctx context.Context, sandboxID string) (time.Time, error)
	TakeOverCloudCopy(ctx context.Context, id string, limits db.CloudLimits) (db.CloudSandboxRow, *db.CloudPlace, error)
	TakeCloudHold(ctx context.Context, h db.CloudHold, use bool) (db.CloudSandboxRow, error)
	GiveBackCloudHold(ctx context.Context, h db.CloudHold, idle db.CloudSandboxPatch) (db.CloudSandboxRow, bool, error)
	RenewCloudHolds(ctx context.Context, holds []db.CloudHold) error
	SideThreadHoldsCloudSandbox(ctx context.Context, sandboxID string) (bool, error)
	CloudSandboxMembers(ctx context.Context, sandboxID string) ([]db.CloudMember, error)
	CloudDiskFits(ctx context.Context, sandboxID, threadID string) (bool, error)
	JoinCloudSandbox(ctx context.Context, sandboxID, threadID string, limit int) error
	SandboxesOfCrew(ctx context.Context, captainID, not, with string) ([]db.CloudSandboxRow, error)
	GetWorkspaceCrewPerSandbox(ctx context.Context, workspaceID string) (int, error)
	SetWorkspaceCrewPerSandbox(ctx context.Context, workspaceID string, n int) error
	ThreadWorksInSandbox(ctx context.Context, sandboxID, threadID string) (bool, error)
	ThreadWithSideThreads(ctx context.Context, threadID string) ([]string, error)
	RetireFromCloudSandbox(ctx context.Context, sandboxID, threadID string, whole *time.Time) (ends bool, err error)
	LeaveCloudSandbox(ctx context.Context, sandboxID, threadID, folder string, saved bool) (bool, error)
	ExtendCloudSave(ctx context.Context, id string, use int64, until *time.Time, takes time.Duration) (*time.Time, error)
	CloudMembersSaved(ctx context.Context, sandboxID string, use int64) error
	ClaimCloudAgent(ctx context.Context, id string, takes time.Duration) (db.CloudSandboxRow, error)
	UseCloudSandboxAlone(ctx context.Context, id string) (db.CloudSandboxRow, error)
	PermitCloudSandboxEnd(ctx context.Context, id string, expectVersion int64, permit db.CloudEndPermit, confirmed db.CloudDiskUse, patch db.CloudSandboxPatch, ev *db.CloudEventRow) (db.CloudSandboxRow, error)
	BeginCloudSave(ctx context.Context, id string, version, use int64, last bool, takes time.Duration) (db.CloudSandboxRow, bool, error)
	CloudWorkLeft(ctx context.Context, id string, use int64, pushed string) error
	FinishCloudSave(ctx context.Context, id string, r db.CloudSaveResult) (db.CloudSandboxRow, error)
	DelayCloudSave(ctx context.Context, id string, use int64, wait time.Duration, woke bool) error
	CloudFailedSaveDays(ctx context.Context, id, why string) (int, error)
	LookAtCloudWorkAgain(ctx context.Context, id string) error
	SaveMayWork(ctx context.Context, id string) error
	LookAgainAfterOlderServers(ctx context.Context) (int64, error)
	CloudPersonWarned(ctx context.Context, seen db.CloudDiskUse) (bool, error)
	EndingThreadSandbox(ctx context.Context, threadID string) (string, error)
	KeepCloudDisk(ctx context.Context, disk db.CloudDisk) (db.CloudSandboxRow, error)
	AppendCloudSandboxEvent(ctx context.Context, e db.CloudEventRow) error
	CloudSandboxHasOpenThread(ctx context.Context, id string) (bool, error)
	MeterCloudSandbox(ctx context.Context, id string, from *time.Time, seconds, micros int64, at time.Time) (bool, error)
	SetCloudSandboxMetered(ctx context.Context, id string, at time.Time) error
	EndCloudCopyRun(ctx context.Context, id string, op int64, took time.Duration) error
	SettleCloudCopyRuns(ctx context.Context) error
	CloudCopyTime(ctx context.Context) (map[string]time.Duration, error)
	CloudCopiesUsedUp(ctx context.Context, services []string, l db.CloudCopyLimits) ([]string, error)
	BeginCloudWake(ctx context.Context, id, wake string, from *time.Time, seconds, micros int64, to time.Time) (billed bool, err error)
	EndCloudWake(ctx context.Context, id, wake string, awake bool, at time.Time) error
	ListLiveCloudSandboxes(ctx context.Context) ([]db.CloudSandboxRow, error)
	CountRunningCloudSandboxes(ctx context.Context, workspaceID, excludeID string) (int, error)

	EnsureProjectCloudSnapshot(ctx context.Context, id, workspaceID, projectID, repo, branch string) (db.CloudSnapshotRow, error)
	GetCloudSnapshot(ctx context.Context, id string) (db.CloudSnapshotRow, error)
	GetProjectCloudSnapshot(ctx context.Context, projectID string) (db.CloudSnapshotRow, error)
	ListCloudSnapshotsWithPendingDeletes(ctx context.Context) ([]db.CloudSnapshotRow, error)
	ListBuildingCloudSnapshots(ctx context.Context) ([]db.CloudSnapshotRow, error)
	ListExpiredCloudSnapshots(ctx context.Context, cutoff time.Time) ([]db.CloudSnapshotRow, error)
	QueueCloudSnapshotBuild(ctx context.Context, snapshotID, trigger, userID string, cause protocol.Cause) (db.CloudSnapshotRow, bool, error)
	StartCloudSnapshotBuild(ctx context.Context, snapshotID, buildSandboxID string, at time.Time) (bool, error)
	RequeueCloudSnapshotBuild(ctx context.Context, snapshotID string) error
	SetCloudSnapshotBuildSandbox(ctx context.Context, snapshotID, sandboxID string) error
	UpdateCloudSnapshotLog(ctx context.Context, snapshotID, log string) error
	SetCloudSnapshotBuildSteps(ctx context.Context, snapshotID string, steps []protocol.CheckoutStep, requestID string) error
	GetCloudSnapshotByBuildRequest(ctx context.Context, requestID string) (db.CloudSnapshotRow, error)
	FinishCloudSnapshotBuild(ctx context.Context, snapshotID string, r db.CloudSnapshotResult) (string, error)
	TouchCloudSnapshot(ctx context.Context, snapshotID string, at time.Time) error
	MarkCloudSnapshotMissing(ctx context.Context, snapshotID, ref, reason string) (bool, error)
	NoteCloudSnapshotInMaking(ctx context.Context, snapshotID, serviceID, ref string, until time.Time) error
	CloudSnapshotStorage(ctx context.Context, serviceID string) (count int, bytes int64, err error)
	SetCloudSnapshotPendingDeletes(ctx context.Context, snapshotID string, before, pend []db.CloudSnapshotDelete) error
	ExpireCloudSnapshot(ctx context.Context, snapshotID string) (db.CloudSnapshotRow, error)
	ListOrphanSnapshotDeletes(ctx context.Context, limit int) ([]db.OrphanSnapshotDelete, error)
	ResolveOrphanSnapshotDelete(ctx context.Context, id int64, done bool, lastErr string) error
	QueueOrphanSnapshotDelete(ctx context.Context, workspaceID, serviceID, ref string) error
	CloudSnapshotRefUsage(ctx context.Context, serviceID, ref string) (owned, shared bool, err error)
	FailStaleCloudSnapshotBuilds(ctx context.Context, olderThan time.Time) (int64, error)

	CloudCopyDue(ctx context.Context, services, skip []string, rest, within time.Duration, l db.CloudCopyLimits) (db.CloudSandboxRow, error)
	AdmitCloudCopy(ctx context.Context, r db.CloudSandboxRow, svc db.CloudServiceAdmission, limits db.CloudLimits, copies db.CloudCopyLimits) (db.CloudAdmissionOutcome, error)
	CountCloudSandboxesOfPerson(ctx context.Context, userID string) (int, error)
	StopCloudCopies(ctx context.Context, id string) ([]string, error)
	KeptCloudSaves(ctx context.Context) ([]string, error)
	KeepCloudCopy(ctx context.Context, id string, op int64) (bool, error)
	LastClaimOfCopy(ctx context.Context, id string, op int64) (bool, error)
	CloudCopyFailed(ctx context.Context, id string, use int64, again time.Duration, stopped bool) error
	PauseWithCloudSave(ctx context.Context, s db.CloudSave, patch db.CloudSandboxPatch, ev *db.CloudEventRow) (db.CloudSandboxRow, []string, error)

	// The line of the turns that wait for a place (place_line.go).
	PutCloudPlaceWait(ctx context.Context, w db.CloudPlaceWait) error
	LeaveCloudPlaceQueue(ctx context.Context, threadID, turnID string) error
	ListCloudPlaceWaits(ctx context.Context) ([]db.CloudPlaceWait, error)

	GetWorkspaceCloudDefaultSize(ctx context.Context, workspaceID string) (string, error)
	SetWorkspaceCloudDefaultSize(ctx context.Context, workspaceID, size string) error
}

// Billing is what the service needs from billing (admission + metering).
type Billing interface {
	// AdmitSandbox checks credits before a sandbox starts or resumes. userID is whose sandbox it is.
	AdmitSandbox(ctx context.Context, workspaceID, userID string) (ok bool, code, message string)
	// RecordSandboxUsage bills one metered window (idempotent on key).
	RecordSandboxUsage(ctx context.Context, u SandboxUsage) error
}

// SandboxUsage is one metered window.
type SandboxUsage struct {
	WorkspaceID    string
	OwnerUserID    string // whose free time it draws first
	SandboxID      string
	ThreadID       string
	RequestID      string
	Seconds        int64
	VCPU           int
	MemoryMB       int
	Micros         int64
	From, To       time.Time
	IdempotencyKey string
}

// NoopBilling admits everything and bills nothing.
type NoopBilling struct{}

func (NoopBilling) AdmitSandbox(context.Context, string, string) (bool, string, string) {
	return true, "", ""
}
func (NoopBilling) RecordSandboxUsage(context.Context, SandboxUsage) error { return nil }

// NodeTokens mints the scoped token a sandbox's daemon registers with.
type NodeTokens interface {
	IssueSandboxNodeToken(ctx context.Context, workspaceID, nodeID, sandboxID string, execution int64, ttl time.Duration) (string, error)
	// AcceptSandboxNodeToken is the same for a token that was made in the sandbox (agentkey).
	AcceptSandboxNodeToken(ctx context.Context, workspaceID, nodeID, sandboxID string, execution int64, ttl time.Duration, token string) error
	RevokeNodeTokens(ctx context.Context, nodeID string) error
	// LiveNodeTokens counts the tokens that can register as nodeID, twice one that two processes came with while it was
	// new: more than one, and a sandbox may have two agents.
	LiveNodeTokens(ctx context.Context, nodeID string) (int, error)
}

// Nodes reports whether a sandbox's daemon is connected and closes it when the sandbox ends.
type Nodes interface {
	Connected(nodeID string) bool
	Disconnect(nodeID string)
	// Drop closes a connection that is dead. The daemon may come back, and what runs there goes on then.
	Drop(nodeID, reason string)
}

// AgentVersions is implemented by Nodes that know which version of the agent is connected ("" = none, or it didn't say).
type AgentVersions interface{ AgentVersion(nodeID string) string }

// Options wire a Service.
type Options struct {
	Store     Store
	Config    Config
	Factories map[ProviderID]DriverFactory
	Billing   Billing
	Tokens    NodeTokens
	Nodes     Nodes
	// Scope labels sandboxes this server owns (orphan GC only kills sandboxes with its scope).
	Scope string
	// ServerWSURL is what daemons inside sandboxes dial (/ws/nodes on the public URL).
	ServerWSURL string
	// PublicURLMissing reports a provider that needs a public URL the server doesn't have.
	PublicURLMissing func(provider string) bool
	// OnSandbox is called after every sandbox change (WS broadcast).
	OnSandbox func(s protocol.CloudSandbox)
	// OnSnapshot is called after a snapshot change (WS broadcast); deleted = expired.
	OnSnapshot func(snap protocol.CloudSnapshot, projectIDs []string, deleted bool)
	// OnServiceChange is called when a service's health changes.
	OnServiceChange func()
	// Clock overrides time.Now (tests).
	Clock  func() time.Time
	Logger *log.Logger
	// DaemonCommand is the command line that starts the agent inside a sandbox
	// (default: ton618-daemon sandbox).
	DaemonCommand []string
	// ServerBaseURL is the http(s) base URL sandboxes reach this server at
	// (TON618_CLOUD_SERVER_URL, else the public URL): the agent download and the turn's API URL.
	ServerBaseURL string
	// NoPrepare skips the root prepare step before the agent starts (the local fake provider,
	// where commands run as the server's own user).
	NoPrepare bool
	// AgentBinary returns the linux ton618-daemon for an arch (amd64|arm64) to upload into a
	// sandbox whose template has none (nil, or an error = the sandbox downloads it instead).
	AgentBinary func(arch string) ([]byte, error)
	// AgentPinned: sandboxes run exactly AgentBinary. A start replaces another one that this server or the download put
	// there, never one that belongs to the template.
	AgentPinned bool
	// AgentVersion is the version of that build ("" = not known: an agent that runs is never exchanged).
	AgentVersion func() string
	// CheckProviderURL checks the address of a service with the open protocol, and returns it as it is stored (nil = none can
	// be configured here).
	CheckProviderURL func(raw string) (string, error)
}

// Service owns cloud sandboxes: records, the state machine, service choice and failover,
// lifecycle policy, metering and reconciliation.
type Service struct {
	db               Store
	cfg              Config
	factories        map[ProviderID]DriverFactory
	billing          Billing
	tokens           NodeTokens
	nodes            Nodes
	scope            string
	serverWS         string
	publicURLMissing func(string) bool
	onSandbox        func(protocol.CloudSandbox)
	onSnapshot       func(protocol.CloudSnapshot, []string, bool)
	onServiceChange  func()
	clock            func() time.Time
	log              *log.Logger
	daemonCmd        []string
	serverBase       string
	noPrepare        bool
	agentBinary      func(arch string) ([]byte, error)
	agentPinned      bool
	agentVersion     func() string
	checkProviderURL func(raw string) (string, error)
	exchanged        sync.Map // sandbox id → the version its agent is settled for, see outdatedAgent
	gate             gateFile

	mu             sync.Mutex
	services       map[string]*svcEntry
	order          []string
	conns          map[string]Conn // sandbox id → live connection (access token in memory)
	leases         map[string]*sandboxLease
	leaseSeq       uint64
	instance       string                 // this server process, in cloud_sandbox_holds
	threadLocks    map[string]*threadLock // owner thread id → context-cancellable Ensure lock
	sandboxOpLocks map[string]*opLock     // sandbox id → lease transition serialization lock
	building       map[string]bool        // snapshot ids being built in this process
	buildTurn      sync.Mutex             // see buildAlone
	orphansSeen    map[string]bool        // service id + provider ref: orphaned in the last reconcile pass
	wokenToSave    map[string]time.Time   // sandboxes woken for a last save, and when
	oldSavesSeen   bool                   // LookAgainAfterOlderServers has run
	deletingSnaps  bool                   // background released-snapshot delete worker is active
	deleteDirty    bool                   // another release arrived while the delete worker ran
	lastEventPrune time.Time              // last periodic cloud_sandbox_events data retention pass
	setup          SetupRunner
	saver          WorkSaver
	ender          TurnEnder
	copier         DiskCopier // nil: this server copies no disks
	sweepCopies    func(ctx context.Context) (int, error)
	copyProblem    atomic.Pointer[string] // why there are no copies now, as it was logged
	copyLimitsSaid atomic.Pointer[string] // the limits for copies that are reached, as they were logged
	places         placeQueue
	uses           openUses
	terminals      terminals

	stop         chan struct{}
	loopCtx      context.Context
	loopCancel   context.CancelFunc
	loopsStopped bool
	wg           sync.WaitGroup
}

// New builds a Service. Call LoadServices before use and Start to run its loops.
func New(o Options) *Service {
	if o.Billing == nil {
		o.Billing = NoopBilling{}
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if len(o.DaemonCommand) == 0 {
		o.DaemonCommand = []string{"ton618-daemon", "sandbox"}
	}
	loopCtx, loopCancel := context.WithCancel(context.Background())
	return &Service{db: o.Store, cfg: o.Config, factories: o.Factories, billing: o.Billing, tokens: o.Tokens, nodes: o.Nodes,
		scope: o.Scope, serverWS: o.ServerWSURL, publicURLMissing: o.PublicURLMissing, onSandbox: o.OnSandbox, onSnapshot: o.OnSnapshot,
		onServiceChange: o.OnServiceChange, clock: o.Clock, log: o.Logger, daemonCmd: o.DaemonCommand,
		serverBase: strings.TrimRight(strings.TrimSpace(o.ServerBaseURL), "/"), noPrepare: o.NoPrepare, agentBinary: o.AgentBinary, agentPinned: o.AgentPinned, agentVersion: o.AgentVersion, checkProviderURL: o.CheckProviderURL,
		services: map[string]*svcEntry{}, conns: map[string]Conn{}, leases: map[string]*sandboxLease{}, instance: uuid.NewString(),
		threadLocks: map[string]*threadLock{}, sandboxOpLocks: map[string]*opLock{}, building: map[string]bool{},
		gate: gateFile{path: o.Config.OnlyUsersFile, list: o.Config.OnlyUsers},
		stop: make(chan struct{}), loopCtx: loopCtx, loopCancel: loopCancel}
}

func (s *Service) now() time.Time { return s.clock() }

// Config returns the effective config.
func (s *Service) Config() Config { return s.cfg }

// Scope returns the scope label.
func (s *Service) Scope() string { return s.scope }

// ServerBaseURL is the base URL sandboxes reach this server at ("" when unknown).
func (s *Service) ServerBaseURL() string { return s.serverBase }

// NodeIDFor is the node id a sandbox's daemon registers as.
func NodeIDFor(sandboxID string) string { return "sandbox-" + sandboxID }

// SandboxIDFromNode returns the sandbox id of a sandbox node ("" when it isn't one).
func SandboxIDFromNode(nodeID string) string {
	if strings.HasPrefix(nodeID, "sandbox-") {
		return strings.TrimPrefix(nodeID, "sandbox-")
	}
	return ""
}

// Errors the gate returns (wrapped); the coordinator maps them to turn error codes.
var (
	ErrCloudOff     = errors.New("cloud is not set up on this server")
	ErrOutOfCredits = errors.New("out of credits")
	ErrLimitReached = errors.New("too many running cloud sandboxes")
	// ErrServiceDeletes: a service that does not say that it keeps paused sandboxes gets nobody's work.
	ErrServiceDeletes = errors.New("the cloud service does not confirm that it keeps paused sandboxes, so it gets no work")
	ErrCloudFull      = errors.New("Cloud is full right now")
	ErrKeptLimit      = errors.New("too many sandboxes are kept")
	ErrNoService      = errors.New("no cloud service can start a sandbox right now")
	ErrStartFailed    = errors.New("couldn't start a cloud sandbox")
	ErrAgentTimeout   = errors.New("the agent inside the sandbox did not connect")
	ErrAgentTaken     = errors.New("another program in this sandbox used the key of its new agent, so nothing was sent to it. Try again, and start a new thread if it happens again")
	ErrNotThreadOwner = errors.New("sandbox belongs to another thread")
)

// GateError carries the request id and the turn error code for a failed start.
type GateError struct {
	Code      string // protocol.CloudErr*
	RequestID string
	SandboxID string
	Err       error
	Place     *db.CloudPlace // what is full, when it has room again after another sandbox pauses
	transient bool
	Open      string // see ForEverybody
}

func (e *GateError) Error() string { return e.Err.Error() }

// ForEverybody is the text for people who may not read what is unsaved in the sandbox, and why. Error can name files.
func (e *GateError) ForEverybody() string { return cmp.Or(e.Open, e.Error()) }

// Transient reports a failure worth retrying with the same sandbox (it was left as it was).
func (e *GateError) Transient() bool { return e.transient }
func (e *GateError) Unwrap() error   { return e.Err }

// --- views ---

// View renders a row for the API.
func (s *Service) View(r db.CloudSandboxRow) protocol.CloudSandbox {
	e := s.entry(r.ServiceID)
	v := protocol.CloudSandbox{
		ID: r.ID, WorkspaceID: r.WorkspaceID, OwnerUserID: r.OwnerUserID, OwnerName: r.OwnerName, Kind: protocol.CloudSandboxKind(r.Kind),
		ThreadID: r.ThreadID, ProjectID: r.ProjectID, ProjectName: r.ProjectName, Provider: r.Provider, ProviderLabel: ProviderLabel(r.Provider),
		ServiceID: r.ServiceID, ServiceName: r.ServiceName, RequestID: r.RequestID, ProviderRef: r.ProviderRef, Region: r.Region,
		Template: r.Template, StartedFrom: r.StartedFrom, Size: r.Size, VCPU: r.VCPU, MemoryMB: r.MemoryMB, DiskMB: r.DiskMB,
		State: r.State, StateReason: r.StateReason, Busy: r.State == protocol.CloudSandboxRunning && (r.BusyHolder != "" || s.Busy(r.ID)), PauseMode: r.PauseMode,
		AgentConnected: r.AgentConnectedAt != nil, RequestedAt: rfc(r.RequestedAt), StartedAt: rfcPtr(r.StartedAt),
		LastRunningAt: rfcPtr(r.LastRunningAt), LastActiveAt: rfcPtr(r.LastActiveAt), ExpiresAt: rfcPtr(r.ExpiresAt),
		PausedAt: rfcPtr(r.PausedAt), EndedAt: rfcPtr(r.EndedAt), EndReason: r.EndReason, RunSeconds: r.RunSeconds,
		MeteredAt: rfcPtr(r.MeteredAt), CostMicros: r.CostMicros, Runs: r.ExecutionSeq, Attempts: r.Attempts, Error: r.Error,
		Unavailable: r.Unavailable, Used: r.UseCount > 0 && r.Kind == string(protocol.CloudSandboxKindThread), UseCount: r.UseCount, Failure: r.SaveFailure, SavesFirst: s.savesFirst(r),
		SavedAt: rfcPtr(r.SavedAt), SavedPulls: r.SavedPulls, PauseError: r.PauseError, Warned: r.WarnedAt != nil, Spare: r.Spare && r.State.Live(),
	}
	if r.SaveFailure > 0 {
		state := r.SaveState.Shortened()
		v.Pushed, v.Files, v.FilesCount, v.SaveReason = state.Pushed, state.Files, state.Count, state.Reason
	}
	if r.State == protocol.CloudSandboxRunning && (r.MeteredAt == nil || r.CopyOp != 0) { // nobody knows since when it runs, or nobody pays for it: the clock stands still
		v.MeteredAt = rfc(s.now())
	}
	if d := shownDate(r); !d.IsZero() && !r.Spare {
		v.KeepUntil = rfc(d)
		if r.ShownState() == protocol.CloudSandboxPaused {
			v.ExpiresAt = v.KeepUntil // the date can have moved since the pause
		}
	}
	v.WorkLost = v.Used && r.EndPermit == db.CloudPermitGone && r.EndReason != protocol.CloudEndRetention
	if v.ServiceName == "" && e != nil {
		v.ServiceName = e.row.Name
	}
	if r.ThreadID != "" {
		v.Thread = &protocol.CloudThreadRef{ID: r.ThreadID, Code: r.ThreadCode, Title: r.ThreadTitle}
	}
	if r.Unavailable && r.State.Live() {
		v.ServiceProblem = s.serviceProblem(e)
	}
	v.State = r.ShownState()
	v.CopiedAt = rfcPtr(r.CopiedAt)
	if r.CopiedAt != nil && r.State.Terminal() && r.EndedAt != nil {
		v.CopyUntil = rfc(db.CloudCopyUntil(*r.EndedAt, *r.CopiedAt))
	}
	v.Display = protocol.SandboxDisplay(v.State, r.Unavailable)
	return v
}

// EventView renders an event for the API.
func EventView(e db.CloudEventRow) protocol.CloudSandboxEvent {
	return protocol.CloudSandboxEvent{ID: e.ID, SandboxID: e.SandboxID, Type: e.Type, FromState: e.FromState, ToState: e.ToState,
		Reason: e.Reason, ActorKind: e.ActorKind, ActorID: e.ActorID, ActorName: e.ActorName, TurnID: e.TurnID, Run: e.ExecutionSeq,
		RequestID: e.RequestID, ProviderRequestID: e.ProviderRequestID, ServiceID: e.ServiceID, ServiceName: e.ServiceName,
		Data: e.Data, At: rfc(e.At)}
}

func (s *Service) emit(r db.CloudSandboxRow) {
	if s.onSandbox != nil {
		s.onSandbox(s.View(r))
	}
}

// logSandbox logs one line about a sandbox, always with its request id.
func (s *Service) logSandbox(r db.CloudSandboxRow, format string, args ...any) {
	s.logf("cloud: sandbox=%s request_id=%s service=%s: %s", r.ID, r.RequestID, r.ServiceID, fmt.Sprintf(format, errkind.Args(args)...))
}

// transition is TransitionCloudSandbox with the change broadcast.
func (s *Service) transition(ctx context.Context, r db.CloudSandboxRow, to protocol.CloudSandboxState, patch db.CloudSandboxPatch, ev *db.CloudEventRow) (db.CloudSandboxRow, error) {
	out, err := s.db.TransitionCloudSandbox(ctx, r.ID, r.StateVersion, to, patch, ev)
	if err != nil {
		return r, err
	}
	s.emit(out)
	return out, nil
}

// anyVersion acts on a sandbox whatever changed since it was read.
const anyVersion int64 = -1

// forceTransition ignores the version (a person's action, or a decision made on a fresh read).
func (s *Service) forceTransition(ctx context.Context, id string, to protocol.CloudSandboxState, patch db.CloudSandboxPatch, ev *db.CloudEventRow) (db.CloudSandboxRow, error) {
	return s.transitionAt(ctx, id, anyVersion, to, patch, ev)
}

// transitionAt moves a sandbox only when it is still at version (db.ErrCloudStateConflict otherwise).
func (s *Service) transitionAt(ctx context.Context, id string, version int64, to protocol.CloudSandboxState, patch db.CloudSandboxPatch, ev *db.CloudEventRow) (db.CloudSandboxRow, error) {
	out, err := s.db.TransitionCloudSandbox(ctx, id, version, to, patch, ev)
	if err != nil {
		return out, err
	}
	s.emit(out)
	return out, nil
}

func strp(s string) *string           { return &s }
func intp(n int) *int                 { return &n }
func boolp(b bool) *bool              { return &b }
func timep(t time.Time) *time.Time    { return &t }
func timepp(t *time.Time) **time.Time { return &t }
func nilTime() **time.Time            { var t *time.Time; return &t }

// conn returns the cached connection of a sandbox, else one built from its row.
func (s *Service) conn(r db.CloudSandboxRow) Conn {
	s.mu.Lock()
	c, ok := s.conns[r.ID]
	s.mu.Unlock()
	if ok {
		return c
	}
	return Conn{Ref: r.ProviderRef, Domain: r.ProviderDomain, AccessToken: r.AccessToken}
}

func (s *Service) setConn(id string, c Conn) {
	s.mu.Lock()
	s.conns[id] = c
	s.mu.Unlock()
}

func (s *Service) dropConn(id string) {
	s.mu.Lock()
	delete(s.conns, id)
	s.mu.Unlock()
}

// InvalidateConn drops any cached in-memory provider connection for sandboxID so the next
// operation refreshes tokens (such as TrafficAccessToken) via Connect.
func (s *Service) InvalidateConn(sandboxID string) {
	if s == nil || strings.TrimSpace(sandboxID) == "" {
		return
	}
	s.dropConn(sandboxID)
}

// Start runs the policy/reconcile, health and expiry loops until StopLoops or Stop.
func (s *Service) Start() {
	s.mu.Lock()
	if s.loopsStopped {
		s.mu.Unlock()
		return
	}
	ctx := s.loopCtx
	s.wg.Add(2)
	s.mu.Unlock()
	s.storePlace("read the line", s.RestorePlaces) // before anybody new comes
	s.mu.Lock()
	if s.sweepCopies != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.loop(ctx, time.Hour, s.CopiesDeleted)
		}()
	}
	if s.copier != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.loop(ctx, s.cfg.CopyEvery, s.CopyDisks)
		}()
	}
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		s.loop(ctx, s.cfg.HealthEvery, func(ctx context.Context) { s.HealthCheckAll(ctx) })
	}()
	go func() {
		defer s.wg.Done()
		s.loop(ctx, s.cfg.ReconcileEvery, s.reconcileLeader)
	}()
}

// ReconcileLocker is implemented by *db.DB: one reconcile pass at a time across every server
// on the database (a Postgres advisory lock).
type ReconcileLocker interface {
	WithCloudReconcileLock(ctx context.Context, fn func(context.Context)) (bool, error)
}

// reconcileLeader runs a reconcile pass when this server holds the reconcile lock (always when
// the store has no lock, e.g. tests).
func (s *Service) reconcileLeader(ctx context.Context) {
	l, ok := s.db.(ReconcileLocker)
	if !ok {
		s.Reconcile(ctx)
		return
	}
	if _, err := l.WithCloudReconcileLock(ctx, s.Reconcile); err != nil && ctx.Err() == nil {
		s.logf("cloud: reconcile lock: %v", err)
	}
}

func (s *Service) loop(ctx context.Context, every time.Duration, fn func(context.Context)) {
	if ctx.Err() != nil {
		return
	}
	fn(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn(ctx)
		}
	}
}

// StopLoops cancels background loops (reconciler, health checks, in-flight prebuilds and
// released-snapshot deletes) and waits for them to exit while leaving active turn lease
// heartbeats running. Hot reload calls StopLoops before draining turns, then Stop once
// coordinator.WaitAllIdle finishes (TON-271).
func (s *Service) StopLoops() {
	s.mu.Lock()
	if !s.loopsStopped {
		s.loopsStopped = true
		close(s.stop)
		s.loopCancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// Stop ends background loops and stops any remaining turn lease heartbeats (sandboxes keep their
// provider TTLs and act on their own).
func (s *Service) Stop() {
	s.StopLoops()
	s.mu.Lock()
	for _, l := range s.leases {
		l.stopHeartbeat()
	}
	s.mu.Unlock()
}

// SandboxRow returns a sandbox's record.
func (s *Service) SandboxRow(ctx context.Context, id string) (db.CloudSandboxRow, error) {
	return s.db.GetCloudSandbox(ctx, id)
}
