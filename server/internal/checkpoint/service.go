package checkpoint

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

//go:embed scripts/capture.sh
var captureScript string

//go:embed scripts/restore.sh
var restoreScript string

// CaptureScript / RestoreScript are the embedded machine-side scripts (tests, diagnostics).
func CaptureScript() string { return captureScript }
func RestoreScript() string { return restoreScript }

// Store is the database side the service needs (satisfied by *db.DB).
type Store interface {
	InsertCheckpoint(ctx context.Context, cp machines.Checkpoint) (machines.Checkpoint, error)
	UpdateCheckpointStatus(ctx context.Context, id, status, errMsg string, sizeBytes int64, fileCount int, manifestKey, contentHash string) error
	ListCheckpoints(ctx context.Context, machineID string, limit int) ([]machines.Checkpoint, error)
	GetCheckpoint(ctx context.Context, id string) (machines.Checkpoint, error)
	LatestCommittedCheckpoint(ctx context.Context, machineID string, kind machines.CheckpointKind) (machines.Checkpoint, error)
	ListThreadCheckpoints(ctx context.Context, threadID string, limit int) ([]machines.Checkpoint, error)
	LatestThreadCheckpoint(ctx context.Context, threadID string) (machines.Checkpoint, error)
}

// Options configures a Service.
type Options struct {
	Telemetry telemetry.Sink // checkpoint.* events (default NoopSink)
	Tracer    *telemetry.Tracer
	Limits    Limits        // default DefaultLimits()
	Timeout   time.Duration // capture/restore script timeout (default 10m)
	Workspace string        // default /workspace
	Now       func() time.Time
}

// Service implements machines.CheckpointService.
type Service struct {
	store     Store
	blobs     blobstore.Store
	exec      machineexec.MachineExec
	sink      telemetry.Sink
	tracer    *telemetry.Tracer
	limits    Limits
	timeout   time.Duration
	workspace string
	now       func() time.Time

	locks sync.Map // machineID → *sync.Mutex: one capture/restore per machine at a time
}

var _ machines.CheckpointService = (*Service)(nil)

// NewService returns the portable checkpoint service. exec resolves a running machine to an
// execution target (machineexec.New(nodeHub) in the server).
func NewService(store Store, blobs blobstore.Store, exec machineexec.MachineExec, opts Options) *Service {
	s := &Service{
		store:     store,
		blobs:     blobs,
		exec:      exec,
		sink:      opts.Telemetry,
		tracer:    opts.Tracer,
		limits:    opts.Limits,
		timeout:   opts.Timeout,
		workspace: strings.TrimRight(opts.Workspace, "/"),
		now:       opts.Now,
	}
	if s.sink == nil {
		s.sink = telemetry.NoopSink{}
	}
	if s.tracer == nil {
		s.tracer = telemetry.Default()
	}
	if s.limits == (Limits{}) {
		s.limits = DefaultLimits()
	}
	if s.timeout <= 0 {
		s.timeout = 10 * time.Minute
	}
	if s.workspace == "" {
		s.workspace = machineexec.Workspace
	}
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	return s
}

func (s *Service) lock(machineID string) func() {
	v, _ := s.locks.LoadOrStore(machineID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (s *Service) scriptEnv() map[string]string {
	return map[string]string{
		"TON618_WORKSPACE":     s.workspace,
		"TON618_CP_MAX_FILE":   fmt.Sprint(s.limits.MaxFileBytes),
		"TON618_CP_MAX_CLAUDE": fmt.Sprint(s.limits.MaxClaudeBytes),
		"TON618_CP_MAX_TOTAL":  fmt.Sprint(s.limits.MaxTotalBytes),
	}
}

// Capture runs the capture script in the running machine and commits a portable checkpoint.
// When the content is identical to the latest committed checkpoint, that one is returned and
// no new row is written.
func (s *Service) Capture(ctx context.Context, m machines.Machine, reason string) (machines.Checkpoint, error) {
	unlock := s.lock(m.ID)
	defer unlock()
	ctx, end := s.tracer.StartSpan(ctx, "checkpoint.capture")
	started := s.now()

	tgt, err := s.exec.Target(ctx, m)
	if err != nil {
		err = fmt.Errorf("checkpoint %s: %w", m.ID, err)
		s.failed(m, "capture", "", err)
		end(err, map[string]any{"machineId": m.ID, "reason": reason})
		return machines.Checkpoint{}, err
	}
	man, err := s.captureManifest(ctx, tgt)
	if err != nil {
		s.failed(m, "capture", "", err)
		end(err, map[string]any{"machineId": m.ID, "reason": reason})
		return machines.Checkpoint{}, err
	}
	man.MachineID = m.ID
	man.Generation = m.Generation
	man.CreatedAt = started
	hash := ContentHash(man)
	stats := man.Stats()

	if latest, ok := s.Latest(ctx, machines.CheckpointKey(m)); ok && latest.ContentHash == hash {
		end(nil, map[string]any{"machineId": m.ID, "reason": reason, "skipped": true, "checkpointId": latest.ID})
		return latest, nil
	}

	cp, err := s.store.InsertCheckpoint(ctx, machines.Checkpoint{
		ID:         uuid.NewString(),
		MachineID:  m.ID,
		ThreadID:   machines.CheckpointKey(m),
		Kind:       machines.CheckpointPortable,
		Generation: m.Generation,
		Reason:     reason,
		Status:     db.CheckpointPending,
		CreatedAt:  started,
	})
	if err != nil {
		s.failed(m, "capture", "", err)
		end(err, map[string]any{"machineId": m.ID, "reason": reason})
		return machines.Checkpoint{}, err
	}
	key := ManifestKey(m.ID, cp.ID)
	body, _ := json.MarshalIndent(man, "", "  ")
	if _, err := s.blobs.Put(ctx, key, bytes.NewReader(body)); err != nil {
		err = fmt.Errorf("store checkpoint manifest: %w", err)
		_ = s.store.UpdateCheckpointStatus(context.WithoutCancel(ctx), cp.ID, db.CheckpointFailed, err.Error(), 0, 0, "", "")
		s.failed(m, "capture", cp.ID, err)
		end(err, map[string]any{"machineId": m.ID, "reason": reason, "checkpointId": cp.ID})
		return machines.Checkpoint{}, err
	}
	if err := s.store.UpdateCheckpointStatus(ctx, cp.ID, db.CheckpointCommitted, "", stats.SizeBytes, stats.FileCount, key, hash); err != nil {
		s.failed(m, "capture", cp.ID, err)
		end(err, map[string]any{"machineId": m.ID, "reason": reason, "checkpointId": cp.ID})
		return machines.Checkpoint{}, err
	}
	cp.Status, cp.SizeBytes, cp.FileCount, cp.ManifestKey, cp.ContentHash = db.CheckpointCommitted, stats.SizeBytes, stats.FileCount, key, hash
	s.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: telemetry.EventCheckpointCommitted, Source: "checkpoint", Time: s.now(),
		WorkspaceID: m.WorkspaceID, MachineID: m.ID, Severity: "info",
		Data: map[string]any{"checkpointId": cp.ID, "sizeBytes": stats.SizeBytes, "fileCount": stats.FileCount,
			"reason": reason, "generation": m.Generation, "repos": len(man.Repos), "durationMs": s.now().Sub(started).Milliseconds()},
	})
	end(nil, map[string]any{"machineId": m.ID, "reason": reason, "checkpointId": cp.ID, "sizeBytes": stats.SizeBytes})
	return cp, nil
}

// captureManifest streams the capture tar from the machine and stores its blobs.
func (s *Service) captureManifest(ctx context.Context, tgt target.ExecutionTarget) (Manifest, error) {
	var man Manifest
	var parseErr error
	res, err := machineexec.Stream(ctx, tgt, target.ExecRequest{
		Command: "bash",
		Args:    []string{"-c", captureScript, "ton618-checkpoint-capture"},
		Cwd:     s.workspace,
		Env:     s.scriptEnv(),
	}, machineexec.StreamIO{
		Timeout: s.timeout,
		Stdout: func(r io.Reader) error {
			man, parseErr = ParseCaptureTar(ctx, r, s.blobs, s.workspace, s.limits)
			return parseErr
		},
	})
	if err != nil && parseErr == nil {
		return Manifest{}, fmt.Errorf("checkpoint capture: %w", err)
	}
	if res.TimedOut {
		return Manifest{}, fmt.Errorf("checkpoint capture timed out after %s", s.timeout)
	}
	if res.ExitCode != 0 {
		return Manifest{}, fmt.Errorf("checkpoint capture failed: %s", scriptMessage(res))
	}
	if parseErr != nil {
		return Manifest{}, fmt.Errorf("checkpoint capture: %w", parseErr)
	}
	return man, nil
}

// LoadManifest reads a committed checkpoint's manifest.
func (s *Service) LoadManifest(ctx context.Context, cp machines.Checkpoint) (Manifest, error) {
	if cp.ManifestKey == "" {
		return Manifest{}, fmt.Errorf("checkpoint %s has no manifest", cp.ID)
	}
	rc, err := s.blobs.Get(ctx, cp.ManifestKey)
	if err != nil {
		return Manifest{}, fmt.Errorf("read checkpoint manifest %s: %w", cp.ManifestKey, err)
	}
	defer rc.Close()
	var man Manifest
	if err := json.NewDecoder(rc).Decode(&man); err != nil {
		return Manifest{}, fmt.Errorf("decode checkpoint manifest %s: %w", cp.ManifestKey, err)
	}
	if man.Version != ManifestVersion {
		return Manifest{}, fmt.Errorf("checkpoint manifest version %d is not supported", man.Version)
	}
	return man, nil
}

// Restore streams cp into the running machine. A failed restore leaves existing checkouts
// as they were (the script validates everything before it changes anything) and records
// checkpoint.restore_failed.
func (s *Service) Restore(ctx context.Context, m machines.Machine, cp machines.Checkpoint) error {
	unlock := s.lock(m.ID)
	defer unlock()
	ctx, end := s.tracer.StartSpan(ctx, "checkpoint.restore")
	attrs := map[string]any{"machineId": m.ID, "checkpointId": cp.ID}
	err := s.restore(ctx, m, cp)
	if err != nil {
		s.sink.Event(telemetry.Event{
			ID: uuid.NewString(), Type: telemetry.EventCheckpointRestoreFailed, Source: "checkpoint", Time: s.now(),
			WorkspaceID: m.WorkspaceID, MachineID: m.ID, Severity: "error",
			Data: map[string]any{"checkpointId": cp.ID, "phase": "restore", "error": err.Error()},
		})
		end(err, attrs)
		return err
	}
	s.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: telemetry.EventCheckpointRestored, Source: "checkpoint", Time: s.now(),
		WorkspaceID: m.WorkspaceID, MachineID: m.ID, Severity: "info",
		Data: map[string]any{"checkpointId": cp.ID, "sizeBytes": cp.SizeBytes, "generation": m.Generation},
	})
	end(nil, attrs)
	return nil
}

func (s *Service) restore(ctx context.Context, m machines.Machine, cp machines.Checkpoint) error {
	if cp.Kind != "" && cp.Kind != machines.CheckpointPortable {
		return fmt.Errorf("checkpoint %s is a %s checkpoint, not portable", cp.ID, cp.Kind)
	}
	if cp.Status != "" && cp.Status != db.CheckpointCommitted {
		return fmt.Errorf("checkpoint %s is %s, not committed", cp.ID, cp.Status)
	}
	man, err := s.LoadManifest(ctx, cp)
	if err != nil {
		return err
	}
	tgt, err := s.exec.Target(ctx, m)
	if err != nil {
		return fmt.Errorf("restore checkpoint on %s: %w", m.ID, err)
	}
	pr, pw := io.Pipe()
	writeDone := make(chan error, 1)
	go func() {
		werr := WriteRestoreTar(ctx, pw, man, s.blobs)
		_ = pw.CloseWithError(werr)
		writeDone <- werr
	}()
	res, err := machineexec.Stream(ctx, tgt, target.ExecRequest{
		Command: "bash",
		Args:    []string{"-c", restoreScript, "ton618-checkpoint-restore"},
		Cwd:     "/",
		Env:     map[string]string{"TON618_WORKSPACE": s.workspace},
	}, machineexec.StreamIO{Stdin: pr, Timeout: s.timeout})
	_ = pr.Close()
	writeErr := <-writeDone
	switch {
	case writeErr != nil && !errors.Is(writeErr, io.ErrClosedPipe):
		return fmt.Errorf("restore checkpoint %s: %w", cp.ID, writeErr)
	case res.TimedOut:
		return fmt.Errorf("restore checkpoint %s timed out after %s", cp.ID, s.timeout)
	case res.ExitCode > 0:
		return fmt.Errorf("restore checkpoint %s failed: %s", cp.ID, scriptMessage(res))
	case err != nil:
		return fmt.Errorf("restore checkpoint %s: %w", cp.ID, err)
	case res.ExitCode != 0:
		return fmt.Errorf("restore checkpoint %s failed: %s", cp.ID, scriptMessage(res))
	}
	return nil
}

// Latest returns the thread's current (committed) portable checkpoint. threadID is
// machines.CheckpointKey: the thread id, or a machine id for machines without a thread.
func (s *Service) Latest(ctx context.Context, threadID string) (machines.Checkpoint, bool) {
	cp, err := s.store.LatestThreadCheckpoint(ctx, threadID)
	if err != nil {
		return machines.Checkpoint{}, false
	}
	return cp, true
}

// List returns a thread's checkpoints, newest first (superseded and expired included).
func (s *Service) List(ctx context.Context, threadID string, limit int) ([]machines.Checkpoint, error) {
	return s.store.ListThreadCheckpoints(ctx, threadID, limit)
}

// Get returns one checkpoint (machines.ErrCheckpointNotFound when unknown).
func (s *Service) Get(ctx context.Context, id string) (machines.Checkpoint, error) {
	cp, err := s.store.GetCheckpoint(ctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return machines.Checkpoint{}, machines.ErrCheckpointNotFound
	}
	return cp, err
}

func (s *Service) failed(m machines.Machine, phase, checkpointID string, err error) {
	data := map[string]any{"phase": phase, "error": err.Error()}
	if checkpointID != "" {
		data["checkpointId"] = checkpointID
	}
	s.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: telemetry.EventCheckpointFailed, Source: "checkpoint", Time: s.now(),
		WorkspaceID: m.WorkspaceID, MachineID: m.ID, Severity: "error", Data: data,
	})
}

// scriptMessage picks the script's own message ("checkpoint: ..." / "restore: ...") from stderr.
func scriptMessage(res machineexec.Result) string {
	lines := strings.Split(strings.TrimSpace(res.Stderr), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "checkpoint: ") || strings.HasPrefix(l, "restore: ") {
			return strings.TrimPrefix(strings.TrimPrefix(l, "checkpoint: "), "restore: ")
		}
	}
	msg := strings.TrimSpace(res.Stderr)
	if len(msg) > 2000 {
		msg = msg[len(msg)-2000:]
	}
	if msg == "" {
		msg = fmt.Sprintf("exit code %d", res.ExitCode)
	}
	return msg
}
