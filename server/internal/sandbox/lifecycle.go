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
	WorkspaceID string
	OwnerUserID string
	ThreadID    string // "" for prebuilds
	ProjectID   string
	TurnID      string
	Kind        protocol.CloudSandboxKind
	Size        string // "" = project's or default
	// Repo / Branch / DefaultBranch drive the snapshot lookup (thread branch, then default).
	Repo          string
	Branch        string
	DefaultBranch string
	// NoSnapshot forces a start from the template (prebuilds, broken-snapshot fallback).
	NoSnapshot bool
	// snapshot pins the snapshot to start from (the smoke; normal starts look it up by git key).
	snapshot *db.CloudSnapshotRow
	// Progress receives stage updates for the transcript.
	Progress func(stage, message string, sb *db.CloudSandboxRow)
	// SkipAgentBootstrap skips starting/waiting for the ton618-daemon over /ws/nodes (used by
	// interactive wakes when the server has no inbound URL sandboxes can dial, e.g. local dev).
	SkipAgentBootstrap bool
}

// Started is a ready sandbox: connected, daemon registered.
type Started struct {
	Row      db.CloudSandboxRow
	Conn     Conn
	NodeID   string
	Resumed  bool
	Snapshot *db.CloudSnapshotRow // the snapshot it started from (nil = template)
	// SnapshotUnavailable: a snapshot existed but could not be used (evicted/broken).
	SnapshotUnavailable bool
	// RestartedAgent: the daemon had to be started again (filesystem-only resume).
	RestartedAgent bool
	// Reused: the sandbox was already running (a later turn on the same sandbox).
	Reused bool
}

func (r *StartRequest) progress(stage, msg string, sb *db.CloudSandboxRow) {
	if r.Progress != nil {
		r.Progress(stage, msg, sb)
	}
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

// Ensure returns a ready sandbox for the owner thread: its live one (resumed if paused) or a
// new one. Concurrent calls for the same thread ID (e.g. main + side thread cold-starting
// simultaneously) are serialized so they share one newly created sandbox and never race to
// create two.
func (s *Service) Ensure(ctx context.Context, req StartRequest) (*Started, error) {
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

		for attempt := 0; attempt < 2; attempt++ {
			live, err := s.db.GetLiveThreadSandbox(ctx, req.ThreadID)
			if err == nil && s.datePassed(live) && !s.Busy(live.ID) && live.BusyHolder == "" && !underway(live) {
				// Its date has passed: no new turn starts on it. It ends, and this one gets a fresh one.
				if _, eerr := s.endAt(ctx, live.ID, live.StateVersion, db.CloudPermitDate, Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndRetention); eerr != nil {
					return nil, eerr
				}
				break
			}
			if err == nil {
				started, rerr := s.resume(ctx, req, live)
				if rerr == nil {
					return started, nil
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				// Concurrent state transition (e.g. idle sandbox paused/killed right as we read it):
				// re-read GetLiveThreadSandbox once so we cleanly resume or create fresh.
				if errors.Is(rerr, db.ErrCloudStateConflict) && attempt == 0 {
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
				s.retire(ctx, live, protocol.CloudEndMoved, rerr.Error())
				break
			} else if !errors.Is(err, db.ErrNotFound) {
				return nil, err
			} else {
				break
			}
		}
	}
	return s.create(ctx, req)
}

// retire marks a sandbox that nobody ever used as ended without waiting for its service, which may be down.
// The orphan sweep deletes it once the service is back.
func (s *Service) retire(ctx context.Context, r db.CloudSandboxRow, reason, detail string) {
	unlockOp := s.lockSandboxOp(r.ID)
	end := s.now()
	patch := db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason, BusyHolder: strp(""), ExpiresAt: nilTime(), AgentConnectedAt: nilTime(), Error: strp(detail)}
	out, err := s.db.PermitCloudSandboxEnd(ctx, r.ID, anyVersion, db.CloudPermitUnused, patch, nil)
	if err == nil {
		out, err = s.forceTransition(ctx, r.ID, protocol.CloudSandboxKilled, patch,
			&db.CloudEventRow{Type: protocol.CloudEventKilled, Reason: reason, ActorKind: protocol.CloudActorSystem, Data: map[string]any{"detail": detail}})
	}
	if err != nil {
		unlockOp()
		s.logSandbox(r, "retire: %v", err)
		return
	}
	s.releaseLease(r.ID)
	unlockOp()
	s.teardownNode(ctx, r.ID)
	if e := s.entry(r.ServiceID); e != nil && s.reachable(e, s.now()) {
		s.settleLeftover(ctx, out, e, "delete after a failed start")
	}
}

// Exec runs a command in a sandbox (prebuild setup, checkout helpers).
func (s *Service) Exec(ctx context.Context, st *Started, spec ExecSpec) (ExecResult, error) {
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil {
		return ExecResult{}, errors.New(s.serviceProblem(e))
	}
	return e.driver.Exec(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, spec)
}
