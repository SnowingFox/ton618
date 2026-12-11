package checkpoint

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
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
	CommitCheckpoint(ctx context.Context, cp machines.Checkpoint) (machines.Checkpoint, []machines.Checkpoint, error)
	FailCheckpoint(ctx context.Context, id, errMsg string) error
	GetCheckpoint(ctx context.Context, id string) (machines.Checkpoint, error)
	ListThreadCheckpoints(ctx context.Context, threadID string, limit int) ([]machines.Checkpoint, error)
	LatestThreadCheckpoint(ctx context.Context, threadID string) (machines.Checkpoint, error)

	// Retention (gc.go).
	ExpiredThreadCheckpoints(ctx context.Context, cutoff, deletedCutoff time.Time, limit int) ([]machines.Checkpoint, error)
	SupersededCheckpoints(ctx context.Context, before time.Time, limit int) ([]machines.Checkpoint, error)
	MarkCheckpointExpired(ctx context.Context, id string, now time.Time) error
	ClearCheckpointObject(ctx context.Context, id string) error
	LiveCheckpointKeys(ctx context.Context) (map[string]struct{}, error)
	SetThreadCheckpointExpiry(ctx context.Context, threadID string, at *time.Time) error
}

// Options configures a Service.
type Options struct {
	Telemetry telemetry.Sink // checkpoint.* events (default NoopSink)
	Tracer    *telemetry.Tracer
	Limits    Limits        // default DefaultLimits()
	Timeout   time.Duration // capture/restore script timeout (default 10m)
	Workspace string        // default /workspace
	Now       func() time.Time
	// TTL is how long a thread's checkpoint is kept after its last activity; each commit sets
	// threads.checkpoint_expires_at to now+TTL (default machines.DefaultPolicy().CheckpointTTL).
	TTL time.Duration
	// TempDir holds capture/restore spools (default os.TempDir()).
	TempDir string
}

// Service implements machines.CheckpointService and machines.CheckpointRetention.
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
	ttl       time.Duration
	tempDir   string

	locks sync.Map // thread key → *sync.Mutex: one capture/restore per thread at a time

	sweepMu   sync.Mutex
	lastSweep time.Time
}

var (
	_ machines.CheckpointService   = (*Service)(nil)
	_ machines.CheckpointRetention = (*Service)(nil)
)

// NewService returns the checkpoint service. exec resolves a running machine to an execution
// target (machineexec.New(nodeHub) in the server).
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
		ttl:       opts.TTL,
		tempDir:   opts.TempDir,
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
	if s.ttl <= 0 {
		s.ttl = machines.DefaultPolicy().CheckpointTTL
	}
	return s
}

func (s *Service) lock(key string) func() {
	v, _ := s.locks.LoadOrStore(key, &sync.Mutex{})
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

// spool is a throwaway local blob store for one capture or restore.
func (s *Service) spool() (*blobstore.LocalFS, func(), error) {
	dir, err := os.MkdirTemp(s.tempDir, "ton618-checkpoint-*")
	if err != nil {
		return nil, nil, err
	}
	fs, err := blobstore.NewLocalFS(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, err
	}
	return fs, func() { _ = os.RemoveAll(dir) }, nil
}

// Capture runs the capture script in the running machine and stores the thread's checkpoint
// as one tar.zst object (format 2). When the content equals the thread's current checkpoint,
// that one is returned and nothing is written. After the commit, the thread's previous
// checkpoint is superseded and its object deleted.
func (s *Service) Capture(ctx context.Context, m machines.Machine, reason string) (machines.Checkpoint, error) {
	threadKey := machines.CheckpointKey(m)
	unlock := s.lock(threadKey)
	defer unlock()
	ctx, end := s.tracer.StartSpan(ctx, "checkpoint.capture")
	started := s.now()
	attrs := map[string]any{"machineId": m.ID, "threadId": threadKey, "reason": reason}

	tgt, err := s.exec.Target(ctx, m)
	if err != nil {
		err = fmt.Errorf("checkpoint %s: %w", m.ID, err)
		s.failed(m, "capture", "", err)
		end(err, attrs)
		return machines.Checkpoint{}, err
	}
	spool, cleanup, err := s.spool()
	if err != nil {
		s.failed(m, "capture", "", err)
		end(err, attrs)
		return machines.Checkpoint{}, err
	}
	defer cleanup()
	man, err := s.captureManifest(ctx, tgt, spool)
	if err != nil {
		s.failed(m, "capture", "", err)
		end(err, attrs)
		return machines.Checkpoint{}, err
	}
	man.Version = ManifestVersion
	man.ThreadID = threadKey
	man.MachineID = m.ID
	man.Generation = m.Generation
	man.CreatedAt = started
	hash := ContentHash(man)
	stats := man.Stats()

	if latest, ok := s.Latest(ctx, threadKey); ok && latest.ContentHash == hash {
		attrs["skipped"], attrs["checkpointId"] = true, latest.ID
		end(nil, attrs)
		return latest, nil
	}

	cp, err := s.store.InsertCheckpoint(ctx, machines.Checkpoint{
		ID:         uuid.NewString(),
		MachineID:  m.ID,
		ThreadID:   threadKey,
		Kind:       machines.CheckpointPortable,
		Generation: m.Generation,
		Reason:     reason,
		Format:     ObjectFormat,
		Status:     db.CheckpointPending,
		CreatedAt:  started,
	})
	if err != nil {
		s.failed(m, "capture", "", err)
		end(err, attrs)
		return machines.Checkpoint{}, err
	}
	attrs["checkpointId"] = cp.ID
	fail := func(err error) (machines.Checkpoint, error) {
		_ = s.store.FailCheckpoint(context.WithoutCancel(ctx), cp.ID, err.Error())
		s.failed(m, "capture", cp.ID, err)
		end(err, attrs)
		return machines.Checkpoint{}, err
	}

	key, size, err := s.putObject(ctx, threadKey, started, hash, man, spool)
	if err != nil {
		return fail(fmt.Errorf("store checkpoint object: %w", err))
	}
	summary := man.Summary()
	cp.Format, cp.ObjectKey, cp.ContentHash = ObjectFormat, key, hash
	cp.BaseCommit, cp.EnvVersion, cp.Summary = man.BaseCommit(), envVersion(m), &summary
	cp.SizeBytes, cp.FileCount = size, stats.FileCount
	committed, superseded, err := s.store.CommitCheckpoint(ctx, cp)
	if err != nil {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
		return fail(err)
	}
	cp = committed
	s.dropSuperseded(context.WithoutCancel(ctx), superseded)
	if m.ThreadID != "" {
		exp := s.now().Add(s.ttl)
		if err := s.store.SetThreadCheckpointExpiry(ctx, m.ThreadID, &exp); err != nil {
			attrs["expiryError"] = err.Error()
		}
	}
	s.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: telemetry.EventCheckpointCommitted, Source: "checkpoint", Time: s.now(),
		WorkspaceID: m.WorkspaceID, MachineID: m.ID, ThreadID: m.ThreadID, Severity: "info",
		Data: map[string]any{"checkpointId": cp.ID, "sizeBytes": size, "rawBytes": stats.SizeBytes, "fileCount": stats.FileCount,
			"reason": reason, "generation": m.Generation, "repos": len(man.Repos), "format": ObjectFormat,
			"superseded": len(superseded), "durationMs": s.now().Sub(started).Milliseconds()},
	})
	attrs["sizeBytes"] = size
	end(nil, attrs)
	return cp, nil
}

// putObject writes the format-2 object for man (spooled to a temp file so the upload knows its
// length) and returns its key and compressed size. A key collision (same thread, millisecond
// and content) retries with the next millisecond.
func (s *Service) putObject(ctx context.Context, threadKey string, at time.Time, hash string, man Manifest, spool blobstore.Store) (string, int64, error) {
	f, err := os.CreateTemp(s.tempDir, "ton618-checkpoint-*.tar.zst")
	if err != nil {
		return "", 0, err
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	if err := WriteArchive(ctx, f, man, spool); err != nil {
		return "", 0, err
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return "", 0, err
	}
	for attempt := 0; attempt < 5; attempt++ {
		key := ObjectKey(threadKey, at.Add(time.Duration(attempt)*time.Millisecond), hash)
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return "", 0, err
		}
		if cp, ok := s.blobs.(blobstore.ConditionalPutter); ok {
			_, err = cp.PutIfAbsent(ctx, key, f)
			if errors.Is(err, blobstore.ErrExists) {
				continue
			}
		} else {
			_, err = s.blobs.Put(ctx, key, f)
		}
		if err != nil {
			return "", 0, err
		}
		return key, size, nil
	}
	return "", 0, fmt.Errorf("checkpoint object key for %s is taken", threadKey)
}

// dropSuperseded deletes the stored data of checkpoints a commit superseded. A v1 checkpoint
// only loses its manifest: its content-addressed blobs may be shared and are left alone. A
// failed delete is retried by retention (SupersededCheckpoints).
func (s *Service) dropSuperseded(ctx context.Context, rows []machines.Checkpoint) {
	for _, old := range rows {
		if err := s.deleteStored(ctx, old); err != nil {
			continue
		}
		_ = s.store.ClearCheckpointObject(ctx, old.ID)
	}
}

// deleteStored deletes a checkpoint's object (v2) or manifest (v1).
func (s *Service) deleteStored(ctx context.Context, cp machines.Checkpoint) error {
	for _, key := range []string{cp.ObjectKey, cp.ManifestKey} {
		if key == "" {
			continue
		}
		if err := s.blobs.Delete(ctx, key); err != nil && !errors.Is(err, blobstore.ErrNotFound) {
			return err
		}
	}
	return nil
}

// envVersion is the environment version the machine booted with (metadata envVersion), or 0.
func envVersion(m machines.Machine) int {
	n, err := strconv.Atoi(strings.TrimSpace(m.Metadata["envVersion"]))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// captureManifest streams the capture tar from the machine into spool.
func (s *Service) captureManifest(ctx context.Context, tgt target.ExecutionTarget, spool blobstore.Store) (Manifest, error) {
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
			man, parseErr = ParseCaptureTar(ctx, r, spool, s.workspace, s.limits)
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

// LoadManifest reads a committed checkpoint's manifest (either format) without its content.
func (s *Service) LoadManifest(ctx context.Context, cp machines.Checkpoint) (Manifest, error) {
	if cp.ObjectKey != "" {
		rc, err := s.blobs.Get(ctx, cp.ObjectKey)
		if err != nil {
			return Manifest{}, fmt.Errorf("read checkpoint object %s: %w", cp.ObjectKey, err)
		}
		defer rc.Close()
		return ReadArchive(ctx, rc, nil, 0)
	}
	if cp.ManifestKey == "" {
		return Manifest{}, fmt.Errorf("checkpoint %s has no stored data", cp.ID)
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
	if man.Version != ManifestVersionV1 {
		return Manifest{}, fmt.Errorf("checkpoint manifest version %d is not supported", man.Version)
	}
	return man, nil
}

// load returns cp's manifest and the store holding its blobs: the shared blob store for a v1
// checkpoint, or a local spool unpacked from the v2 object (cleanup removes it).
func (s *Service) load(ctx context.Context, cp machines.Checkpoint) (Manifest, blobstore.Store, func(), error) {
	if cp.ObjectKey == "" {
		man, err := s.LoadManifest(ctx, cp)
		return man, s.blobs, func() {}, err
	}
	rc, err := s.blobs.Get(ctx, cp.ObjectKey)
	if err != nil {
		return Manifest{}, nil, nil, fmt.Errorf("read checkpoint object %s: %w", cp.ObjectKey, err)
	}
	defer rc.Close()
	spool, cleanup, err := s.spool()
	if err != nil {
		return Manifest{}, nil, nil, err
	}
	man, err := ReadArchive(ctx, rc, spool, s.limits.MaxTotalBytes)
	if err != nil {
		cleanup()
		return Manifest{}, nil, nil, err
	}
	return man, spool, cleanup, nil
}

// Restore streams cp into the running machine. A failed restore leaves existing checkouts
// as they were (the script validates everything before it changes anything) and records
// checkpoint.restore_failed.
func (s *Service) Restore(ctx context.Context, m machines.Machine, cp machines.Checkpoint) error {
	unlock := s.lock(machines.CheckpointKey(m))
	defer unlock()
	ctx, end := s.tracer.StartSpan(ctx, "checkpoint.restore")
	attrs := map[string]any{"machineId": m.ID, "checkpointId": cp.ID, "format": cp.Format}
	err := s.restore(ctx, m, cp)
	if err != nil {
		s.sink.Event(telemetry.Event{
			ID: uuid.NewString(), Type: telemetry.EventCheckpointRestoreFailed, Source: "checkpoint", Time: s.now(),
			WorkspaceID: m.WorkspaceID, MachineID: m.ID, ThreadID: m.ThreadID, Severity: "error",
			Data: map[string]any{"checkpointId": cp.ID, "phase": "restore", "error": err.Error()},
		})
		end(err, attrs)
		return err
	}
	s.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: telemetry.EventCheckpointRestored, Source: "checkpoint", Time: s.now(),
		WorkspaceID: m.WorkspaceID, MachineID: m.ID, ThreadID: m.ThreadID, Severity: "info",
		Data: map[string]any{"checkpointId": cp.ID, "sizeBytes": cp.SizeBytes, "generation": m.Generation, "format": cp.Format},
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
	man, blobs, cleanup, err := s.load(ctx, cp)
	if err != nil {
		return err
	}
	defer cleanup()
	tgt, err := s.exec.Target(ctx, m)
	if err != nil {
		return fmt.Errorf("restore checkpoint on %s: %w", m.ID, err)
	}
	pr, pw := io.Pipe()
	writeDone := make(chan error, 1)
	go func() {
		werr := WriteRestoreTar(ctx, pw, man, blobs)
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
		WorkspaceID: m.WorkspaceID, MachineID: m.ID, ThreadID: m.ThreadID, Severity: "error", Data: data,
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
