package machines

import (
	"context"
	"errors"
)

// BootPlan is what the controller needs to create an instance for a machine: the image (or
// provider snapshot of a ready prebuild) and the environment variables of its dev environment.
type BootPlan struct {
	Image          string
	NativeSnapshot string
	PrebuildID     string
	Size           string
	Env            map[string]string
}

// CheckpointService captures and restores portable checkpoints (internal/checkpoint). Checkpoints
// are keyed by thread: Capture stores the thread's latest work (m.ThreadID; machines without a
// thread fall back to their machine id), supersedes and deletes the previous one, and skips
// writing when nothing changed. Latest/List look checkpoints up by thread id.
type CheckpointService interface {
	Capture(ctx context.Context, m Machine, reason string) (Checkpoint, error)
	Restore(ctx context.Context, m Machine, cp Checkpoint) error
	// Latest returns the thread's current (committed, not expired) checkpoint.
	Latest(ctx context.Context, threadID string) (Checkpoint, bool)
	// List returns the thread's checkpoints newest first, superseded and expired ones included
	// (the read-only history view).
	List(ctx context.Context, threadID string, limit int) ([]Checkpoint, error)
	Get(ctx context.Context, id string) (Checkpoint, error)
}

// CheckpointKey returns the key checkpoints of m are stored under: its thread, or the machine
// itself for machines without a thread (legacy and prebuild build machines).
func CheckpointKey(m Machine) string {
	if m.ThreadID != "" {
		return m.ThreadID
	}
	return m.ID
}

// EnvironmentService resolves boot plans and runs boot hooks (internal/envs).
type EnvironmentService interface {
	ResolveBoot(ctx context.Context, m Machine) (BootPlan, error)
	RunBoot(ctx context.Context, m Machine, plan BootPlan, fresh bool, progress ProgressFunc) error
}

// ErrCheckpointNotFound is returned by checkpoint lookups that find nothing.
var ErrCheckpointNotFound = errors.New("checkpoint not found")

// NoopCheckpoints is a CheckpointService that keeps nothing (portable checkpoints disabled).
type NoopCheckpoints struct{}

func (NoopCheckpoints) Capture(context.Context, Machine, string) (Checkpoint, error) {
	return Checkpoint{}, errors.New("portable checkpoints are not configured")
}
func (NoopCheckpoints) Restore(context.Context, Machine, Checkpoint) error {
	return errors.New("portable checkpoints are not configured")
}
func (NoopCheckpoints) Latest(context.Context, string) (Checkpoint, bool) { return Checkpoint{}, false }
func (NoopCheckpoints) List(context.Context, string, int) ([]Checkpoint, error) {
	return []Checkpoint{}, nil
}
func (NoopCheckpoints) Get(context.Context, string) (Checkpoint, error) {
	return Checkpoint{}, ErrCheckpointNotFound
}

// BaseImageEnvironment boots every machine from one image with no setup hooks.
type BaseImageEnvironment struct{ Image string }

func (e BaseImageEnvironment) ResolveBoot(context.Context, Machine) (BootPlan, error) {
	return BootPlan{Image: e.Image}, nil
}
func (BaseImageEnvironment) RunBoot(context.Context, Machine, BootPlan, bool, ProgressFunc) error {
	return nil
}
