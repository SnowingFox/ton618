package node

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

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
	n, err := r.node.live(ctx)
	if err != nil {
		return nil, err
	}
	if n.resumes {
		return r.execOnceResumable(ctx, n, req)
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout+5*time.Second)
		defer cancel()
	}
	resp, err := n.callRPC(ctx, FrameExecOnce, ExecOncePayload{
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

// commandAnswerSlack is how much longer than the command's limit a connected device may take to
// answer.
const commandAnswerSlack = 15 * time.Second

// execOnceResumable runs a one-shot command as a stream with a single result. Its time limit
// counts on the device, so a lost connection does not use it up. The caller's own ctx still ends
// the wait at once.
func (r *remoteExecutionTarget) execOnceResumable(ctx context.Context, n *RemoteDaemonNode, req target.ExecRequest) (*target.ExecResult, error) {
	if req.Timeout <= 0 {
		req.Timeout = n.timing.commandLimit
		if deadline, ok := ctx.Deadline(); ok {
			req.Timeout = max(time.Until(deadline), time.Millisecond)
		}
	}
	st, err := r.start(n, req, true)
	if err != nil {
		return nil, err
	}
	const tick = time.Second
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	var connected, unconfirmed time.Duration
	for {
		select {
		case <-st.done:
			return st.result, st.err
		case <-ctx.Done():
			st.cancel()
			st.finish(ctx.Err())
			return nil, ctx.Err()
		case <-ticker.C:
			if away, _ := st.link.detached(); away {
				continue
			}
			// The device confirms a command before it runs it. Without that, the connection may be silent.
			if st.link.unconfirmedStart() {
				if unconfirmed += tick; unconfirmed >= n.timing.startAsk {
					unconfirmed = 0
					go st.connectionAnswers(ctx)
				}
			}
			if connected += tick; connected > req.Timeout+commandAnswerSlack {
				st.cancel()
				st.finish(context.DeadlineExceeded)
				return nil, context.DeadlineExceeded
			}
		}
	}
}

func (r *remoteExecutionTarget) start(n *RemoteDaemonNode, req target.ExecRequest, once bool) (*remoteStream, error) {
	st, err := n.openStream(once)
	if err != nil {
		return nil, err
	}
	f, err := marshalFrame(st.id, FrameExecStreamStart, ExecStreamStartPayload{Target: WireTarget(r.cfg), Request: req, Once: once}, "")
	if err == nil {
		err = st.link.push(f, len(f.Payload), false)
	}
	if err != nil {
		st.finish(err)
		return nil, err
	}
	return st, nil
}

func (r *remoteExecutionTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	if !req.Shell {
		req.Command = target.SanitizeRemoteCommand(req.Command)
	}
	n, err := r.node.live(ctx)
	if err != nil {
		return nil, err
	}
	st, err := r.start(n, req, false)
	if err != nil {
		return nil, err
	}
	if err := st.waitStarted(ctx, n.timing); err != nil {
		return nil, err
	}

	stdin := &remoteStdinWriter{st: st}
	go func() {
		select {
		case <-ctx.Done():
			st.cancel()
		case <-st.done:
		}
	}()
	// Never through stdin: a write there may wait for the very process this stops.
	cancelFn := func() error { st.cancel(); return nil }
	proc := target.NewStreamProcess(st.stdout, st.stderr, stdin, st.wait, cancelFn)
	proc.Lost = func() bool {
		select {
		case <-st.done:
			return lostWithDevice(st.err)
		default:
			return false
		}
	}
	if r.cfg.Kind == protocol.TargetKindLocal || r.cfg.Kind == "" { // else it is the end of a docker client
		proc.Exited = func() bool { <-st.done; return st.exit }
	}
	return proc, nil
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
