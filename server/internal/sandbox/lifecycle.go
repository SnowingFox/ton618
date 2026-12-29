package sandbox

import (
	"context"
	"errors"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// StartRequest asks for a thread's sandbox (the turn gate) or a prebuild sandbox.
type StartRequest struct {
	// Fresh: a paused sandbox starts without the programs that ran before its pause, when its service can do that.
	Fresh       bool
	WorkspaceID string
	OwnerUserID string
	ThreadID    string // "" for prebuilds
	ProjectID   string
	TurnID      string
	Kind        protocol.CloudSandboxKind
	Size        string // "" = project's or default
	// Repo and DefaultBranch are what the project's snapshot has to be of. Branch is the thread's own.
	Repo          string
	Branch        string
	DefaultBranch string
	// NoSnapshot forces a start from the template (prebuilds, broken-snapshot fallback).
	NoSnapshot bool
	// MayRead asks whether the person this starts for may read Repo with their own account. A snapshot holds its code, and a
	// whole workspace shares it: without this question, or without a clear yes, the sandbox starts from the template.
	MayRead func(ctx context.Context) error
	// snapshot pins the snapshot to start from (the smoke; normal starts look it up by git key).
	snapshot *db.CloudSnapshotRow
	// image is the project's own base image, looked up for each create.
	image string
	// Progress receives stage updates for the transcript.
	Progress func(stage, message string, sb *db.CloudSandboxRow)
	// SkipAgentBootstrap skips starting/waiting for the ton618-daemon over /ws/nodes (used by
	// interactive wakes when the server has no inbound URL sandboxes can dial, e.g. local dev).
	SkipAgentBootstrap bool
	// Waits: the caller waits for a place and asks again (place_queue.go).
	Waits bool
	// WaitThread is the thread of the turn that waits ("" = ThreadID): a side thread waits by itself for its parent's sandbox.
	WaitThread string
	// OnlyKept: the thread goes on in the sandbox that it has. Without one it gets ErrNoneKept and never a new one.
	OnlyKept bool
}

// ErrNoneKept: the thread has no sandbox any more, and may not get a new one.
var ErrNoneKept = errors.New("this thread has no sandbox any more")

// Started is a ready sandbox: connected, daemon registered.
type Started struct {
	Row      db.CloudSandboxRow
	Conn     Conn
	NodeID   string
	Resumed  bool
	Snapshot *db.CloudSnapshotRow // the snapshot it started from (nil = template)
	// SnapshotUnavailable: a snapshot existed but could not be used (evicted/broken).
	SnapshotUnavailable bool
	// SnapshotNotTheirs: there is one at its service, and MayRead didn't say yes.
	SnapshotNotTheirs bool
	// Image is the project's own base image that a new sandbox started from. ImageLeftOut: the project has one, and no service
	// could use it, so the sandbox has the default one.
	Image        string
	ImageLeftOut bool
	ImageError   string // why its service refused the image ("" = it wasn't asked)
	// RestartedAgent: the daemon had to be started again. That alone says nothing about the other programs: after a pause with
	// memory they still run, and only the agent didn't come back in time.
	RestartedAgent bool
	// MemoryLost: it was paused or started without its memory, so no program from before runs any more.
	MemoryLost bool
	// CommandsStopped: what the thread had left running was stopped for a save (replaceOlder).
	CommandsStopped bool
	// Reused: the sandbox was already running (a later turn on the same sandbox).
	Reused bool
	// agentFile is the version that the agent's file was settled for in this start ("" = it wasn't), see uploadAgent.
	agentFile string
	forCopy   bool // only to copy the disk: nobody hears that its agent is connected
}

func (r *StartRequest) progress(stage, msg string, sb *db.CloudSandboxRow) {
	if r.Progress != nil {
		r.Progress(stage, msg, sb)
	}
}

// gateCode is the code of a refusal.
func gateCode(err error) string {
	var ge *GateError
	if errors.As(err, &ge) && ge.Code != "" {
		return ge.Code
	}
	return protocol.CloudErrUnavailable
}

func gateErr(code string, r db.CloudSandboxRow, err error) error {
	return &GateError{Code: code, RequestID: r.RequestID, SandboxID: r.ID, Err: err}
}

// threadLock serializes concurrent Ensure calls for the same owner thread (main + side threads
// cold-starting simultaneously) while still honouring caller cancellation.
type threadLock struct {
	ch   chan struct{}
	refs int
}

func (s *Service) lockThread(ctx context.Context, threadID string) (func(), error) {
	if threadID == "" {
		return func() {}, nil
	}
	s.mu.Lock()
	if s.threadLocks == nil {
		s.threadLocks = map[string]*threadLock{}
	}
	tl := s.threadLocks[threadID]
	if tl == nil {
		tl = &threadLock{ch: make(chan struct{}, 1)}
		s.threadLocks[threadID] = tl
	}
	tl.refs++
	s.mu.Unlock()

	select {
	case tl.ch <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-tl.ch
				s.mu.Lock()
				tl.refs--
				if tl.refs == 0 && s.threadLocks[threadID] == tl {
					delete(s.threadLocks, threadID)
				}
				s.mu.Unlock()
			})
		}, nil
	case <-ctx.Done():
		s.mu.Lock()
		tl.refs--
		if tl.refs == 0 && s.threadLocks[threadID] == tl {
			delete(s.threadLocks, threadID)
		}
		s.mu.Unlock()
		return nil, ctx.Err()
	}
}

// opLock serializes Hold/release DB & provider timeout transitions for one sandbox ID so a
// 1->0 release never races with a concurrent 0->1 Hold.
type opLock struct {
	mu   sync.Mutex
	refs int
}

func (s *Service) lockSandboxOp(id string) func() {
	s.mu.Lock()
	if s.sandboxOpLocks == nil {
		s.sandboxOpLocks = map[string]*opLock{}
	}
	ol := s.sandboxOpLocks[id]
	if ol == nil {
		ol = &opLock{}
		s.sandboxOpLocks[id] = ol
	}
	ol.refs++
	s.mu.Unlock()

	ol.mu.Lock()
	var once sync.Once
	return func() {
		once.Do(func() {
			ol.mu.Unlock()
			s.mu.Lock()
			ol.refs--
			if ol.refs == 0 && s.sandboxOpLocks[id] == ol {
				delete(s.sandboxOpLocks, id)
			}
			s.mu.Unlock()
		})
	}
}

// ensure makes one try. An endingError says that it has to wait first (Ensure).
func (s *Service) ensure(ctx context.Context, req StartRequest) (*Started, error) {
	if !s.Enabled() {
		return nil, &GateError{Code: protocol.CloudErrUnavailable, Err: ErrCloudOff}
	}
	if s.serverWS == "" && !req.SkipAgentBootstrap {
		return nil, &GateError{Code: protocol.CloudErrUnavailable, Err: ErrNoServerURL}
	}
	if req.Kind == "" {
		req.Kind = protocol.CloudSandboxKindThread
	}
	if req.ThreadID != "" && req.Kind == protocol.CloudSandboxKindThread {
		unlock, err := s.lockThread(ctx, req.ThreadID)
		if err != nil {
			return nil, err
		}
		defer unlock()

		for attempt := 0; attempt < 3; attempt++ {
			live, err := s.db.GetLiveThreadSandbox(ctx, req.ThreadID)
			if err == nil {
				// Other threads may work in it too. Always after the lock of the thread.
				unlockShared, lerr := s.lockThread(ctx, live.ID)
				if lerr != nil {
					return nil, lerr
				}
				moved, merr := s.moveOut(ctx, req, live)
				if merr != nil || moved {
					unlockShared()
					if merr != nil {
						return nil, merr
					}
					break // it starts one of its own
				}
				started, rerr := s.resume(ctx, req, live)
				replaced := rerr == nil && s.replaceOlder(ctx, req, live, started)
				unlockShared()
				if replaced {
					break
				}
				if rerr == nil {
					return started, nil
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if errors.As(rerr, &endingError{}) {
					return nil, rerr
				}
				// Concurrent state transition (e.g. idle sandbox paused/killed right as we read it):
				// re-read GetLiveThreadSandbox so we cleanly resume or create fresh.
				if errors.Is(rerr, db.ErrCloudStateConflict) && attempt < 2 {
					continue
				}
				var ge *GateError
				if errors.As(rerr, &ge) && (ge.Code != protocol.CloudErrUnavailable || ge.transient) {
					return nil, rerr
				}
				// Never retire a sandbox that still has active turn holders (e.g. main turn running)
				// or hit a transient CAS version bump from a heartbeat.
				if s.Busy(live.ID) || errors.Is(rerr, db.ErrCloudStateConflict) {
					return nil, rerr
				}
				// It may have the only copy of the thread's work: wait for its service. A person can end it.
				if cur, cerr := s.db.GetCloudSandbox(ctx, live.ID); cerr != nil || (cur.UseCount > 0 && !cur.State.Terminal()) {
					return nil, rerr
				}
				// Its service is down or the sandbox is gone: end it (moved) and start fresh elsewhere.
				s.logSandbox(live, "unusable (%v); starting a fresh sandbox", rerr)
				req.progress(protocol.SandboxStageUnavailable, "Sandbox unavailable · starting a fresh one", &live)
				s.discard(live, protocol.CloudEndMoved, rerr.Error())
				break
			} else if !errors.Is(err, db.ErrNotFound) {
				return nil, err
			} else {
				break
			}
		}
	}
	if req.OnlyKept {
		return nil, ErrNoneKept
	}
	return s.create(ctx, req)
}

// Exec runs a command in a sandbox (prebuild setup, checkout helpers).
func (s *Service) Exec(ctx context.Context, st *Started, spec ExecSpec) (ExecResult, error) {
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil {
		return ExecResult{}, errors.New(s.serviceProblem(e))
	}
	return e.driver.Exec(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, spec)
}
