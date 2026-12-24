package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A sandbox has one agent (TON-429). Two share one node id, so they replace each other for ever and every turn ends
// with "disconnected by the server". An agent is replaced only under a claim in the database (db.ClaimCloudAgent):
// nobody gets it while a turn holds the sandbox, on this server or another one, and no turn gets the sandbox while it
// is open. Whoever doesn't get it waits for the agent that is there.

// agentReturn is how long a woken agent has to connect again by itself.
const agentReturn = 8 * time.Second

// agentSettles is how long a start watches for a second process, in a sandbox where commands have run before.
const agentSettles = 3 * time.Second

// What the newcomer reads. The turn that holds the sandbox, or the start under way, goes on.
var (
	errAgentAway     = errors.New("another turn is using this sandbox, and its connection is lost. Try again when that turn has ended")
	errAgentStarting = errors.New("this sandbox is still being connected. Try again in a few minutes")
)

// bootstrap makes sure the one agent inside is connected. It starts one when there is none, or when the one there
// does not come back and nobody works with it.
func (s *Service) bootstrap(ctx context.Context, req StartRequest, st *Started) error {
	if req.SkipAgentBootstrap {
		return s.ensureWorkspaceDir(ctx, st)
	}
	if s.nodes == nil {
		return s.startAgent(ctx, req, st, false)
	}
	var patience time.Duration
	if st.Resumed || (st.Reused && st.Row.LastRunningAt != nil && s.now().Sub(*st.Row.LastRunningAt) < agentReturn) {
		patience = agentReturn // with a memory resume the agent is running and reconnects on its own
	}
	begun := time.Now()
	for told := false; ; {
		two := s.mayHaveTwoAgents(ctx, st) || s.outdatedAgent(st)
		connected := s.nodes.Connected(st.NodeID)
		cur, err := s.db.GetCloudSandbox(ctx, st.Row.ID)
		if err != nil {
			return err
		}
		starting := cur.OpOpen && cur.State == protocol.CloudSandboxRunning // somebody has the claim: no turn gets in yet
		if connected && !two && !starting {
			return s.markAgent(ctx, st, false)
		}
		if two || starting || time.Since(begun) >= patience {
			claim, err := s.claimAgent(ctx, st.Row.ID)
			switch {
			case err == nil:
				return s.replaceAgent(ctx, req, st, claim)
			case !errors.Is(err, db.ErrConflict):
				return err
			case connected && !starting: // two agents or an old one, and a running turn: it is put right later
				return s.markAgent(ctx, st, false)
			case time.Since(begun) >= patience+s.cfg.AgentWait+agentSettles: // the start under way takes that long
				why := errAgentAway
				if starting {
					why = errAgentStarting
				}
				return &GateError{Code: protocol.CloudErrSandboxStartFailed, RequestID: st.Row.RequestID, SandboxID: st.Row.ID, Err: why, transient: true}
			}
			if !told {
				told = true
				req.progress(protocol.SandboxStageConnecting, "Waiting for the agent", &st.Row)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// agentClaim covers the longest start: prepare, stop, start, and the wait for the connection.
func (s *Service) agentClaim() time.Duration { return 5*time.Minute + s.cfg.AgentWait }

// claimAgent asks for the claim under the lock that gives out the hold on this server; the database decides for all servers.
func (s *Service) claimAgent(ctx context.Context, id string) (db.CloudSandboxRow, error) {
	unlockOp := s.lockSandboxOp(id)
	defer unlockOp()
	if s.Busy(id) {
		return db.CloudSandboxRow{}, fmt.Errorf("%w: the sandbox is in use", db.ErrConflict)
	}
	return s.db.ClaimCloudAgent(ctx, id, s.agentClaim())
}

// branchClaim is longer than a switch of the branch may take.
const branchClaim = 2 * time.Minute

// KeepTurnsOut lets nobody start a turn in a running sandbox until done, on any server. db.ErrConflict: one runs there, or
// something else changes the sandbox.
func (s *Service) KeepTurnsOut(ctx context.Context, id string) (done func(), err error) {
	unlockOp := s.lockSandboxOp(id)
	defer unlockOp()
	if s.Busy(id) {
		return nil, fmt.Errorf("%w: the sandbox is in use", db.ErrConflict)
	}
	claim, err := s.db.ClaimCloudAgent(ctx, id, branchClaim)
	if err != nil {
		return nil, err
	}
	return func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, err := s.forceTransition(bg, id, "", db.CloudSandboxPatch{Op: &claim.OpSeq}, nil); err != nil && !errors.Is(err, db.ErrCloudStateConflict) {
			s.logSandbox(claim, "let turns in again: %v", err) // the claim ends by itself
		}
	}, nil
}

// replaceAgent starts the agent under claim and gives the claim back. What was true before the claim is looked at again.
func (s *Service) replaceAgent(ctx context.Context, req StartRequest, st *Started, claim db.CloudSandboxRow) error {
	defer func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		row, err := s.forceTransition(bg, claim.ID, "", db.CloudSandboxPatch{Op: &claim.OpSeq}, nil)
		if err == nil {
			st.Row = row
		} else if !errors.Is(err, db.ErrCloudStateConflict) {
			s.logSandbox(claim, "give back the claim on its agent: %v", err)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, s.agentClaim()-15*time.Second) // never longer than the claim
	defer cancel()
	if s.nodes.Connected(st.NodeID) && !s.mayHaveTwoAgents(ctx, st) && !s.outdatedAgent(st) {
		return s.markAgent(ctx, st, false) // it came back, or another server has just started one
	}
	return s.startAgent(ctx, req, st, st.Resumed || st.Reused)
}

// startAgent starts an agent with a token of its own. earlier: there may be one already, which ends first.
func (s *Service) startAgent(ctx context.Context, req StartRequest, st *Started, earlier bool) error {
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil {
		return gateErr(protocol.CloudErrUnavailable, st.Row, errors.New(s.serviceProblem(e)))
	}
	req.progress(protocol.SandboxStageConnecting, "Starting the agent", &st.Row)
	failed := func(what string) {
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventAgentDisconnected, Data: map[string]any{"error": what}})
	}
	if err := s.prepare(ctx, st, e); err != nil {
		failed("prepare: " + err.Error())
		return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, fmt.Errorf("%w: prepare: %v", ErrStartFailed, err))
	}
	env := map[string]string{
		"TON618_SERVER_WS":     s.serverWS,
		"TON618_NODE_ID":       st.NodeID,
		"TON618_SANDBOX_ID":    st.Row.ID,
		"TON618_REQUEST_ID":    st.Row.RequestID,
		"TON618_WORKSPACE_ID":  st.Row.WorkspaceID,
		"TON618_NO_SELFUPDATE": "1", // sandbox daemons never self-update; the template pins them
	}
	spec := ExecSpec{Cmd: s.daemonCmd, Env: env, Background: true, Cwd: "/workspace"}
	if s.tokens != nil {
		err := s.endEarlierAgent(ctx, st, e, earlier)
		if err == nil {
			spec, err = s.withToken(ctx, st, e, spec)
		}
		if err != nil {
			failed(err.Error())
			return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, err)
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, spec)
	cancel()
	if err != nil || res.ExitCode != 0 {
		msg := "exec failed"
		if err != nil {
			msg = err.Error()
		} else if strings.TrimSpace(res.Stderr) != "" {
			msg = strings.TrimSpace(res.Stderr)
		}
		failed("start agent: " + msg)
		return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, fmt.Errorf("%w: start agent: %s", ErrStartFailed, msg))
	}
	if st.Resumed {
		st.RestartedAgent = true
	}
	if s.nodes == nil {
		return s.markAgent(ctx, st, true)
	}
	why := error(nil)
	if !s.waitAgent(ctx, st.NodeID, s.cfg.AgentWait) {
		why = ErrAgentTimeout
		failed("the agent did not connect within " + s.cfg.AgentWait.String())
	} else if s.agentTaken(ctx, st, earlier) {
		why = ErrAgentTaken
		failed("a second process came with the token of the new agent")
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case why != nil:
		s.refuseAgent(ctx, st)
		return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, why)
	}
	if st.agentFile != "" {
		s.exchanged.Store(st.Row.ID, st.agentFile)
	}
	return s.markAgent(ctx, st, true)
}

// agentTaken reports whether two processes came with the token that was just given out (TON-436). The first one has it,
// and nobody can tell here whether that is the agent. After the start, the first one is the agent.
func (s *Service) agentTaken(ctx context.Context, st *Started, earlier bool) bool {
	until := time.Now()
	if earlier {
		until = until.Add(agentSettles)
	}
	for !s.mayHaveTwoAgents(ctx, st) {
		if ctx.Err() != nil || !time.Now().Before(until) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
	return true
}

// refuseAgent ends a start that failed: its token is worth nothing any more, and whoever is connected with it is cut off.
func (s *Service) refuseAgent(ctx context.Context, st *Started) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if s.tokens != nil {
		if err := s.tokens.RevokeNodeTokens(ctx, st.NodeID); err != nil {
			s.logSandbox(st.Row, "revoke the token of an agent that failed to start: %v", err)
		}
	}
	s.nodes.Disconnect(st.NodeID)
}

// endEarlierAgent makes room for a new agent. Without its token the earlier one is refused, whatever happens to its
// process; stopping the process as well keeps it from using memory and holding the agent's socket.
func (s *Service) endEarlierAgent(ctx context.Context, st *Started, e *svcEntry, earlier bool) error {
	if err := s.tokens.RevokeNodeTokens(ctx, st.NodeID); err != nil {
		return fmt.Errorf("revoke the earlier agent's token: %w", err)
	}
	if !earlier {
		return nil
	}
	if s.nodes != nil {
		s.nodes.Disconnect(st.NodeID) // it may have connected since we looked
	}
	if s.noPrepare || e.driver.Capabilities().Isolation == IsolationNone {
		return nil // without isolation these are the server's own processes
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", stopAgentScript}, User: "root", Cwd: "/", Timeout: 20 * time.Second})
	if err != nil || res.ExitCode != 0 {
		s.logSandbox(st.Row, "stop the earlier agent: exit %d, %v (its token is revoked)", res.ExitCode, err)
	}
	return nil
}

// mayHaveTwoAgents finds a sandbox from before TON-429, whose second agent got a token beside the first one's, and one
// where a second process came with the token of an agent that had just been started.
func (s *Service) mayHaveTwoAgents(ctx context.Context, st *Started) bool {
	if s.tokens == nil {
		return false
	}
	n, err := s.tokens.LiveNodeTokens(ctx, st.NodeID)
	if err != nil && ctx.Err() == nil {
		s.logSandbox(st.Row, "count agent tokens: %v", err)
	}
	return n > 1
}

// stopAgentScript stops every "ton618-daemon sandbox" by its exact program name and first argument, and waits
// until it is gone: SIGTERM first, SIGKILL after 5 s.
const stopAgentScript = `agents() {
  for d in /proc/[0-9]*; do
    { mapfile -d '' -t a < "$d/cmdline"; } 2>/dev/null || continue
    [ "${a[0]##*/}" = ton618-daemon ] && [ "${a[1]:-}" = sandbox ] && echo "${d#/proc/}"
  done
  return 0
}
pids=$(agents); [ -n "$pids" ] || exit 0
kill -TERM $pids 2>/dev/null
for _ in $(seq 1 25); do pids=$(agents); [ -n "$pids" ] || exit 0; sleep 0.2; done
kill -KILL $pids 2>/dev/null; sleep 0.2
[ -z "$(agents)" ]`
