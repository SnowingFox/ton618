// Package machines is the machine control plane: logical cloud machines, their provider
// instances, leases, lifecycle, scheduling and the turn gate. Persistent devboxes (SSH hosts,
// paired devices, this computer) are plain execution targets and never pass through here.
//
// Brain/hands: threads, events, credentials, model gateway and billing live in the control
// plane. A machine runs ton618-daemon (machine mode), which dials /ws/nodes as node
// `machine-<id>`; the harness CLI for a turn is spawned on that node via a `local` target.
package machines

import (
	"context"
	"errors"
	"time"
)

// State is a machine's lifecycle state (see docs/machines/PLAN.md).
type State string

const (
	StateProvisioning  State = "provisioning"  // creating the first instance
	StateBooting       State = "booting"       // instance up, waiting for daemon + boot hooks
	StateReady         State = "ready"         // daemon connected; awake (display: active|idle)
	StateCheckpointing State = "checkpointing" // capturing a checkpoint before sleep
	StateStopping      State = "stopping"      // provider stop in flight
	StateSleeping      State = "sleeping"      // compute released, disk kept (docker stop / CF snapshot)
	StateHibernated    State = "hibernated"    // instance destroyed, volume (or native snapshot) kept
	StateReclaimed     State = "reclaimed"     // only the portable checkpoint remains
	StateWaking        State = "waking"        // starting / recreating an instance
	StateError         State = "error"
	StateDeleting      State = "deleting"
	StateDeleted       State = "deleted"
)

// Awake reports whether the machine consumes compute (billable) in this state.
func (s State) Awake() bool {
	switch s {
	case StateBooting, StateReady, StateCheckpointing, StateWaking:
		return true
	}
	return false
}

// Asleep reports whether the machine can be woken.
func (s State) Asleep() bool {
	return s == StateSleeping || s == StateHibernated || s == StateReclaimed
}

// ProviderID names a provider implementation.
type ProviderID string

const (
	ProviderDocker     ProviderID = "docker"
	ProviderCloudflare ProviderID = "cloudflare"
	ProviderAWS        ProviderID = "aws"
	ProviderAgent37    ProviderID = "agent37"
)

// Size is a machine size. MachineMinutesPerMinute = 1 per 4 GiB RAM.
type Size struct {
	ID                      string `json:"id"`
	Label                   string `json:"label"`
	VCPU                    int    `json:"vcpu"`
	MemoryGB                int    `json:"memoryGb"`
	DiskGB                  int    `json:"diskGb"`
	MachineMinutesPerMinute int    `json:"machineMinutesPerMinute"`
	HourlyMicros            int64  `json:"hourlyMicros"` // overage $/h in micro-USD
	MinPlan                 string `json:"minPlan"`      // lite|pro|max|enterprise
	DiskTier                string `json:"diskTier"`     // prebuild snapshots serve <= sizes in a tier
}

// Sizes is the canonical size table, ordered small → large.
var Sizes = []Size{
	{ID: "small", Label: "Small", VCPU: 1, MemoryGB: 4, DiskGB: 64, MachineMinutesPerMinute: 1, HourlyMicros: 100_000, MinPlan: "lite", DiskTier: "64"},
	{ID: "medium", Label: "Medium", VCPU: 2, MemoryGB: 8, DiskGB: 64, MachineMinutesPerMinute: 2, HourlyMicros: 200_000, MinPlan: "lite", DiskTier: "64"},
	{ID: "large", Label: "Large", VCPU: 4, MemoryGB: 16, DiskGB: 64, MachineMinutesPerMinute: 4, HourlyMicros: 400_000, MinPlan: "lite", DiskTier: "64"},
	{ID: "ultra", Label: "Ultra", VCPU: 8, MemoryGB: 32, DiskGB: 64, MachineMinutesPerMinute: 8, HourlyMicros: 800_000, MinPlan: "pro", DiskTier: "64"},
	{ID: "hyper", Label: "Hyper", VCPU: 16, MemoryGB: 64, DiskGB: 128, MachineMinutesPerMinute: 16, HourlyMicros: 1_600_000, MinPlan: "max", DiskTier: "128"},
	{ID: "bigguy", Label: "Big Guy", VCPU: 16, MemoryGB: 128, DiskGB: 256, MachineMinutesPerMinute: 32, HourlyMicros: 3_200_000, MinPlan: "enterprise", DiskTier: "256"},
}

// DefaultSize is the size used when none is requested (Capy's default: Large, 4 vCPU / 16 GB).
const DefaultSize = "large"

// SizeByID returns the size definition for id.
func SizeByID(id string) (Size, bool) {
	for _, s := range Sizes {
		if s.ID == id {
			return s, true
		}
	}
	return Size{}, false
}

// Machine is the logical, stable machine the user sees.
type Machine struct {
	ID               string            `json:"id"`
	WorkspaceID      string            `json:"workspaceId"`
	OwnerUserID      string            `json:"ownerUserId,omitempty"`
	ProjectID        string            `json:"projectId,omitempty"`
	ThreadID         string            `json:"threadId,omitempty"` // the one thread this sandbox runs (per-thread sandboxes)
	EnvironmentID    string            `json:"environmentId,omitempty"`
	TargetID         string            `json:"targetId,omitempty"`
	NodeID           string            `json:"nodeId"` // always NodeIDFor(ID)
	Name             string            `json:"name"`
	Provider         ProviderID        `json:"provider"`
	PoolNodeID       string            `json:"poolNodeId,omitempty"`
	Size             string            `json:"size"`
	Image            string            `json:"image,omitempty"`
	State            State             `json:"state"`
	StateReason      string            `json:"stateReason,omitempty"`
	StateVersion     int64             `json:"stateVersion"`
	Generation       int64             `json:"generation"`
	DesiredState     State             `json:"desiredState"`
	KeepAwakeUntil   *time.Time        `json:"keepAwakeUntil,omitempty"`
	LastActiveAt     time.Time         `json:"lastActiveAt"`
	AwakeSince       *time.Time        `json:"awakeSince,omitempty"`
	SleptAt          *time.Time        `json:"sleptAt,omitempty"`
	HibernatedAt     *time.Time        `json:"hibernatedAt,omitempty"`
	ReclaimedAt      *time.Time        `json:"reclaimedAt,omitempty"`
	LastCheckpointID string            `json:"lastCheckpointId,omitempty"`
	PrebuildID       string            `json:"prebuildId,omitempty"`
	Error            string            `json:"error,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
	CreatedAt        time.Time         `json:"createdAt"`
	UpdatedAt        time.Time         `json:"updatedAt"`
}

// NodeIDFor returns the daemon node id a machine registers as.
func NodeIDFor(machineID string) string { return "machine-" + machineID }

// InstanceState is a provider instance state.
type InstanceState string

const (
	InstanceCreating  InstanceState = "creating"
	InstanceRunning   InstanceState = "running"
	InstanceStopped   InstanceState = "stopped"
	InstanceDestroyed InstanceState = "destroyed"
	InstanceFailed    InstanceState = "failed"
	InstanceMissing   InstanceState = "missing" // provider no longer knows it
)

// Instance is one provider resource backing a machine generation.
type Instance struct {
	ID          string        `json:"id"`
	MachineID   string        `json:"machineId"`
	Generation  int64         `json:"generation"`
	Provider    ProviderID    `json:"provider"`
	ProviderRef string        `json:"providerRef"`
	VolumeRef   string        `json:"volumeRef,omitempty"`
	State       InstanceState `json:"state"`
	StartedAt   *time.Time    `json:"startedAt,omitempty"`
	StoppedAt   *time.Time    `json:"stoppedAt,omitempty"`
	Error       string        `json:"error,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
}

// LeaseKind is why a machine is being kept awake.
type LeaseKind string

const (
	LeaseAgentRun   LeaseKind = "agent_run"  // a turn (incl. turn_waiting on background tasks)
	LeaseManual     LeaseKind = "manual"     // "Keep awake 4h"
	LeaseCheckpoint LeaseKind = "checkpoint" // capture in progress
	LeasePrebuild   LeaseKind = "prebuild"   // build machine
	LeaseBoot       LeaseKind = "boot"       // boot hooks running
	LeaseTerminal   LeaseKind = "terminal"   // reserved: open shell tab
	LeasePreview    LeaseKind = "preview"    // reserved: preview URL traffic
)

// Lease keeps a machine awake until ExpiresAt unless renewed (never beyond MaxUntil).
type Lease struct {
	ID         string     `json:"id"`
	MachineID  string     `json:"machineId"`
	Kind       LeaseKind  `json:"kind"`
	Holder     string     `json:"holder,omitempty"`
	Generation int64      `json:"generation"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	MaxUntil   *time.Time `json:"maxUntil,omitempty"`
	ReleasedAt *time.Time `json:"releasedAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// CheckpointKind distinguishes portable (cross-provider, BlobStore) from native (provider) checkpoints.
type CheckpointKind string

const (
	CheckpointPortable CheckpointKind = "portable"
	CheckpointNative   CheckpointKind = "native"
)

// Checkpoint is a recoverable copy of a thread's work (L3): branch, unpushed commits, staged,
// unstaged and untracked changes, small workspace files and the agent session. Portable
// checkpoints are keyed by thread and outlive the thread's sandbox; one is current per thread.
type Checkpoint struct {
	ID           string             `json:"id"`
	MachineID    string             `json:"machineId"`
	ThreadID     string             `json:"threadId,omitempty"`
	Kind         CheckpointKind     `json:"kind"`
	Generation   int64              `json:"generation"`
	Reason       string             `json:"reason"`
	Format       int                `json:"format"`                // 1: blob manifest, 2: one tar.zst object
	ManifestKey  string             `json:"manifestKey,omitempty"` // v1
	ObjectKey    string             `json:"objectKey,omitempty"`   // v2
	NativeRef    string             `json:"nativeRef,omitempty"`
	ContentHash  string             `json:"contentHash,omitempty"`
	BaseCommit   string             `json:"baseCommit,omitempty"` // upstream commit the bundle is relative to
	EnvVersion   int                `json:"envVersion,omitempty"` // environment version the sandbox ran
	SizeBytes    int64              `json:"sizeBytes"`
	FileCount    int                `json:"fileCount"`
	Summary      *CheckpointSummary `json:"summary,omitempty"`
	Status       string             `json:"status"` // pending | committed | failed | superseded | expired
	Error        string             `json:"error,omitempty"`
	ExpiresAt    *time.Time         `json:"expiresAt,omitempty"`
	SupersededAt *time.Time         `json:"supersededAt,omitempty"`
	ExpiredAt    *time.Time         `json:"expiredAt,omitempty"`
	CreatedAt    time.Time          `json:"createdAt"`
}

// CheckpointSummary is what a checkpoint carries, for the read-only checkpoint view.
type CheckpointSummary struct {
	Repos []CheckpointRepoSummary `json:"repos,omitempty"`
	// WorkspaceFiles counts non-repository workspace files kept (scratch, notes).
	WorkspaceFiles int `json:"workspaceFiles,omitempty"`
	// SessionBytes is the size of the agent session directory kept.
	SessionBytes int64 `json:"sessionBytes,omitempty"`
	// SkippedFiles counts files left behind (over the per-file limit).
	SkippedFiles int `json:"skippedFiles,omitempty"`
}

// CheckpointRepoSummary describes one checkout in a checkpoint.
type CheckpointRepoSummary struct {
	Path            string `json:"path"`
	Branch          string `json:"branch,omitempty"`
	Head            string `json:"head,omitempty"`
	UnpushedCommits int    `json:"unpushedCommits"`
	ChangedFiles    int    `json:"changedFiles"`
	UntrackedFiles  int    `json:"untrackedFiles"`
}

// Checkpoint statuses.
const (
	CheckpointStatusPending    = "pending"
	CheckpointStatusCommitted  = "committed"
	CheckpointStatusFailed     = "failed"
	CheckpointStatusSuperseded = "superseded"
	CheckpointStatusExpired    = "expired"
)

// Policy holds lifecycle timers (configurable via TON618_MACHINE_* env vars).
type Policy struct {
	IdleSleepAfter    time.Duration // 2m: no active lease → checkpoint + sleep
	WindDown          time.Duration // 2m: billed after every sleep
	HibernateAfter    time.Duration // 24h asleep → destroy instance, keep volume
	ReclaimAfter      time.Duration // 7d asleep → delete the sandbox disk; the thread's checkpoint is kept
	RunLeaseTTL       time.Duration // 90s; renewed every RunLeaseHeartbeat
	RunLeaseHeartbeat time.Duration // 30s
	RunLeaseMax       time.Duration // 6h
	ManualKeepAwake   time.Duration // 4h
	ReconcileInterval time.Duration // 30s
	BootTimeout       time.Duration // 10m: instance up → daemon connected + boot hooks
	WakeTimeout       time.Duration // how long a turn waits for EnsureReady

	// CheckpointTTL expires a cloud thread's checkpoint this long after the thread was last
	// active (7d); the conversation is kept and the next turn starts from the project snapshot.
	CheckpointTTL time.Duration
	// CheckpointDebounce delays the post-turn checkpoint so a burst of turns writes one (30s).
	CheckpointDebounce time.Duration
	// CrashLoopMax recoveries within CrashLoopWindow move a machine to error (crash_loop)
	// instead of recovering it again (3 in 10m).
	CrashLoopMax    int
	CrashLoopWindow time.Duration
	// DisconnectGrace is how long a machine whose daemon dropped while its instance still runs
	// may reconnect on its own before it is recovered (15s). A dead instance recovers at once.
	DisconnectGrace time.Duration
}

// DefaultPolicy returns the default machine lifecycle timers.
func DefaultPolicy() Policy {
	return Policy{
		IdleSleepAfter:    2 * time.Minute,
		WindDown:          2 * time.Minute,
		HibernateAfter:    24 * time.Hour,
		ReclaimAfter:      7 * 24 * time.Hour,
		RunLeaseTTL:       90 * time.Second,
		RunLeaseHeartbeat: 30 * time.Second,
		RunLeaseMax:       6 * time.Hour,
		ManualKeepAwake:   4 * time.Hour,
		ReconcileInterval: 30 * time.Second,
		BootTimeout:       10 * time.Minute,
		WakeTimeout:       10 * time.Minute,

		CheckpointTTL:      7 * 24 * time.Hour,
		CheckpointDebounce: 30 * time.Second,
		CrashLoopMax:       3,
		CrashLoopWindow:    10 * time.Minute,
		DisconnectGrace:    15 * time.Second,
	}
}

var (
	// ErrNotMachine means the target is not a managed cloud machine (persistent devbox): no gate.
	ErrNotMachine = errors.New("target is not a managed machine")
	// ErrCapacity means no provider could place the machine ("Cloud machine couldn't start").
	ErrCapacity = errors.New("cloud machine couldn't start: no capacity")
	// ErrOutOfCredits means billing admission refused awake time.
	ErrOutOfCredits = errors.New("your workspace is out of credits")
	// ErrStaleGeneration means a fenced operation targeted an old instance generation.
	ErrStaleGeneration = errors.New("stale machine generation")
	// ErrStateConflict means a CAS state transition lost a race.
	ErrStateConflict = errors.New("machine state changed concurrently")
	// ErrDeleted means the machine was deleted.
	ErrDeleted = errors.New("machine deleted")
	// ErrCrashLoop means the sandbox crashed Policy.CrashLoopMax times within
	// Policy.CrashLoopWindow and is left in error (state_reason crash_loop) until a new message
	// or a manual wake clears it.
	ErrCrashLoop = errors.New("the sandbox keeps crashing")
)

// ProgressFunc reports human-readable progress ("Waking machine…", "Restoring checkpoint…").
type ProgressFunc func(stage, message string)

// TurnLease is the run lease a turn holds while it uses a machine. Release is idempotent.
type TurnLease interface {
	Release(ctx context.Context)
	MachineID() string
	Generation() int64
}

// Gate is what the turn Coordinator calls before running on a target. For targets that are
// not managed machines EnsureReady returns ErrNotMachine and the turn proceeds unchanged.
type Gate interface {
	// EnsureReady wakes the machine behind targetID if needed (admission + scheduling), waits
	// until its daemon node is connected, then acquires an agent-run lease that heartbeats
	// until Release. progress receives stage updates for the transcript.
	EnsureReady(ctx context.Context, targetID, threadID, turnID string, progress ProgressFunc) (TurnLease, error)
	// IsAsleep reports whether a target is a managed machine that is not awake (used by
	// gitwatch / target API handlers to skip work instead of waking it).
	IsAsleep(ctx context.Context, targetID string) bool
}

// NoopGate treats every target as a persistent devbox.
type NoopGate struct{}

func (NoopGate) EnsureReady(context.Context, string, string, string, ProgressFunc) (TurnLease, error) {
	return nil, ErrNotMachine
}
func (NoopGate) IsAsleep(context.Context, string) bool { return false }
