package machines

import (
	"context"
	"time"
)

// Checkpoint capture reasons (machines.Checkpoint.Reason).
const (
	CheckpointReasonIdle          = "idle"           // idle sleep (the reconciler)
	CheckpointReasonSleep         = "sleep"          // any other sleep
	CheckpointReasonTurn          = "turn"           // debounced, after a completed turn
	CheckpointReasonBeforeReclaim = "before_reclaim" // reserved: the disk is asleep then, see lifecycle.reclaimOp
	CheckpointReasonManual        = "manual"
)

// CheckpointScheduler is implemented by the lifecycle controller. The turn coordinator calls
// ScheduleCheckpoint after a turn completes on a cloud machine. The controller debounces the
// calls per machine (Policy.CheckpointDebounce) and then captures the thread's checkpoint if
// the machine is still ready, connected and idle. It never blocks.
type CheckpointScheduler interface {
	ScheduleCheckpoint(machineID string)
}

// CheckpointRetention is implemented by the checkpoint service. The lifecycle controller runs it
// hourly with Policy.CheckpointTTL. It expires the checkpoints of threads unused for ttl, deletes
// the objects of superseded and failed checkpoints, and at most daily sweeps orphaned objects.
type CheckpointRetention interface {
	RunRetention(ctx context.Context, now time.Time, ttl time.Duration) CheckpointRetentionResult
}

// CheckpointRetentionResult counts what one retention pass removed.
type CheckpointRetentionResult struct {
	Expired    int      `json:"expired"`    // checkpoints of unused or deleted threads (object deleted, row expired)
	Superseded int      `json:"superseded"` // objects of superseded / failed checkpoints deleted
	Orphans    int      `json:"orphans"`    // stored objects no checkpoint row referenced
	Swept      bool     `json:"swept"`      // the orphan sweep ran in this pass
	Errors     []string `json:"errors,omitempty"`
}
