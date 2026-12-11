package machines

import (
	"errors"
	"time"
)

// ErrLeaseGone means a lease was already released or expired (renewals must re-acquire).
var ErrLeaseGone = errors.New("machine lease released or expired")

// MachinePatch updates machine fields that are not lifecycle state (no state_version bump).
// Nil fields are left unchanged. Metadata is merged: an empty value deletes its key.
type MachinePatch struct {
	Name             *string
	Size             *string
	KeepAwakeUntil   *time.Time
	ClearKeepAwake   bool
	LastActiveAt     *time.Time
	LastCheckpointID *string
	Metadata         map[string]string
}
