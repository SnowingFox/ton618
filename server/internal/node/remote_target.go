package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// remoteExecutionTarget proxies target.ExecutionTarget operations over a RemoteDaemonNode tunnel.
type remoteExecutionTarget struct {
	target.GitOps
	node *RemoteDaemonNode
	cfg  protocol.ExecutionTarget
}

func (r *remoteExecutionTarget) Kind() string {
	if r.cfg.Kind == "" {
		return string(protocol.TargetKindLocal)
	}
	return string(r.cfg.Kind)
}

func (r *remoteExecutionTarget) CheckHealth(ctx context.Context) target.HealthStatus {
	start := time.Now()
	res, err := r.ExecOnce(ctx, target.ExecRequest{
		Command: "echo ok",
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	latency := time.Since(start).Milliseconds()
	if err != nil || res == nil || res.ExitCode != 0 {
		msg := "remote target unhealthy"
		if err != nil {
			msg = err.Error()
		} else if res != nil && res.Stderr != "" {
			msg = res.Stderr
		}
		return target.HealthStatus{
			Healthy:   false,
			LatencyMS: latency,
			Message:   msg,
			CheckedAt: time.Now().UTC(),
		}
	}
	return target.HealthStatus{
		Healthy:   true,
		LatencyMS: latency,
		Message:   "remote daemon target ready",
		CheckedAt: time.Now().UTC(),
	}
}

func (r *remoteExecutionTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if !req.Shell {
		req.Command = target.SanitizeRemoteCommand(req.Command)
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout+5*time.Second)
		defer cancel()
	}
	resp, err := r.node.callRPC(ctx, FrameExecOnce, ExecOncePayload{
		Target:  WireTarget(r.cfg),
		Request: req,
	})
	if err != nil {
		return nil, err
	}
	var out ExecOnceResultPayload
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return nil, fmt.Errorf("decode exec_once response: %w", err)
	}
	return &out.Result, nil
}

func (r *remoteExecutionTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	if !req.Shell {
		req.Command = target.SanitizeRemoteCommand(req.Command)
	}
	streamID := uuid.NewString()
	st := &remoteStream{
		id:     streamID,
		stdout: newAsyncPipe(),
		stderr: newAsyncPipe(),
		done:   make(chan error, 1),
	}

	ackCh := make(chan Frame, 1)
	r.node.mu.Lock()
	if r.node.closed {
		r.node.mu.Unlock()
		return nil, errors.New("remote daemon disconnected")
	}
	r.node.streams[streamID] = st
	r.node.pending[streamID] = ackCh
	r.node.mu.Unlock()

	f, err := marshalFrame(streamID, FrameExecStreamStart, ExecStreamStartPayload{
		Target:  WireTarget(r.cfg),
		Request: req,
	}, "")
	if err != nil {
		r.cleanupStream(streamID)
		return nil, err
	}
	if err := r.node.writeFrame(f); err != nil {
		r.cleanupStream(streamID)
		return nil, err
	}

	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case ack, ok := <-ackCh:
		if !ok {
			r.cleanupStream(streamID)
			return nil, errors.New("remote daemon disconnected while starting stream")
		}
		if ack.Error != "" {
			r.cleanupStream(streamID)
			return nil, errors.New(ack.Error)
		}
	case <-startCtx.Done():
		r.cleanupStream(streamID)
		return nil, startCtx.Err()
	case <-r.node.doneCh:
		r.cleanupStream(streamID)
		return nil, errors.New("remote daemon disconnected")
	}

	stdin := &remoteStdinWriter{node: r.node, streamID: streamID}

	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = r.node.writeFrame(Frame{ID: streamID, Type: FrameExecStreamCancel})
		case <-stopWatch:
		case <-r.node.doneCh:
		}
	}()

	waitFn := func() error {
		err := <-st.done
		close(stopWatch)
		return err
	}
	cancelFn := func() error {
		_ = stdin.Close()
		return r.node.writeFrame(Frame{ID: streamID, Type: FrameExecStreamCancel})
	}

	return target.NewStreamProcess(st.stdout, st.stderr, stdin, waitFn, cancelFn), nil
}

func (r *remoteExecutionTarget) cleanupStream(streamID string) {
	r.node.mu.Lock()
	delete(r.node.streams, streamID)
	delete(r.node.pending, streamID)
	r.node.mu.Unlock()
}

func (r *remoteExecutionTarget) ProbeHarnesses(ctx context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return target.ProbeHarnessesViaExec(ctx, r.ExecOnce)
}

func (r *remoteExecutionTarget) ListFiles(ctx context.Context, cwd, query string, limit int) ([]string, error) {
	return target.ListFilesViaExec(ctx, r.ExecOnce, cwd, query, limit)
}

func (r *remoteExecutionTarget) ListDirs(ctx context.Context, query string, limit int) ([]protocol.DirEntry, error) {
	return target.ListDirsViaExec(ctx, r.ExecOnce, query, limit)
}

func (r *remoteExecutionTarget) ListBranches(ctx context.Context, cwd string) (*protocol.BranchList, error) {
	return target.ListBranchesViaExec(ctx, r.ExecOnce, cwd)
}

func (r *remoteExecutionTarget) GitStatusAndDiff(ctx context.Context, cwd string) (*protocol.GitStatusAndDiff, error) {
	return target.GitStatusAndDiffViaExec(ctx, r.ExecOnce, cwd)
}
