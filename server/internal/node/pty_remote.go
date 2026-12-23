package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

type remotePTY struct {
	id        string
	node      *RemoteDaemonNode
	pid       atomic.Uint32
	cwd       string
	queue     *ptyEventQueue
	closed    atomic.Bool
	closeOnce sync.Once
}

func (p *remotePTY) PID() uint32             { return p.pid.Load() }
func (p *remotePTY) Cwd() string             { return p.cwd }
func (p *remotePTY) Events() <-chan PTYEvent { return p.queue.out }
func (p *remotePTY) Err() error              { return p.queue.Err() }

func (p *remotePTY) Write(ctx context.Context, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.closed.Load() {
		return io.ErrClosedPipe
	}
	cp := append([]byte(nil), data...)
	f, err := marshalFrame(p.id, FramePTYInput, PTYDataPayload{Data: cp}, "")
	if err != nil {
		return err
	}
	return p.node.writeFrame(f)
}

func (p *remotePTY) Resize(ctx context.Context, cols, rows uint16) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.closed.Load() {
		return io.ErrClosedPipe
	}
	cols, rows = ClampPTYSize(cols, rows)
	f, err := marshalFrame(p.id, FramePTYResize, PTYResizePayload{Cols: cols, Rows: rows}, "")
	if err != nil {
		return err
	}
	return p.node.writeFrame(f)
}

func (p *remotePTY) Signal(ctx context.Context, sig string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.closed.Load() {
		return io.ErrClosedPipe
	}
	f, err := marshalFrame(p.id, FramePTYSignal, PTYSignalPayload{Signal: sig}, "")
	if err != nil {
		return err
	}
	return p.node.writeFrame(f)
}

func (p *remotePTY) Close() error {
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		p.node.removePTY(p.id)
		_ = p.node.writeFrame(Frame{ID: p.id, Type: FramePTYClose})
		p.queue.stop()
	})
	return nil
}

// SupportsPTY reports whether the connected daemon advertised the "pty" capability in node.register.
func (n *RemoteDaemonNode) SupportsPTY() bool {
	return HasCapability(n.Info(), CapabilityPTY)
}

// StartPTY opens an interactive PTY shell on the connected daemon over /ws/nodes.
func (n *RemoteDaemonNode) StartPTY(ctx context.Context, spec PTYSpec) (PTYSession, error) {
	if !n.SupportsPTY() {
		return nil, ErrPTYUnsupported
	}
	sessionID := uuid.NewString()
	rp := &remotePTY{
		id:    sessionID,
		node:  n,
		queue: newPTYEventQueue(),
	}
	ackCh := make(chan Frame, 1)

	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		rp.queue.stop()
		return nil, errors.New("remote daemon disconnected")
	}
	if n.ptys == nil {
		n.ptys = make(map[string]*remotePTY)
	}
	n.ptys[sessionID] = rp
	n.pending[sessionID] = ackCh
	n.mu.Unlock()

	cleanup := func() {
		n.mu.Lock()
		delete(n.ptys, sessionID)
		delete(n.pending, sessionID)
		n.mu.Unlock()
		rp.queue.stop()
	}

	cols, rows := ClampPTYSize(spec.Cols, spec.Rows)
	payload := PTYStartPayload{
		Cwd:  spec.Cwd,
		Cols: cols,
		Rows: rows,
		Env:  SanitizePTYEnv(spec.Env),

		KeepWhileRunning: spec.KeepWhileRunning,
	}
	if spec.IdleTimeout > 0 {
		payload.IdleTimeoutMS = spec.IdleTimeout.Milliseconds()
	}
	f, err := marshalFrame(sessionID, FramePTYStart, payload, "")
	if err != nil {
		cleanup()
		return nil, err
	}
	if err := n.writeFrame(f); err != nil {
		cleanup()
		return nil, err
	}

	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case ack, ok := <-ackCh:
		if !ok {
			cleanup()
			return nil, errors.New("remote daemon disconnected while starting shell")
		}
		if ack.Error != "" {
			cleanup()
			return nil, errors.New(ack.Error)
		}
		if ack.Type != FramePTYStarted {
			cleanup()
			return nil, fmt.Errorf("unexpected pty start reply %q", ack.Type)
		}
		var started PTYStartedPayload
		if len(ack.Payload) > 0 {
			_ = json.Unmarshal(ack.Payload, &started)
		}
		rp.pid.Store(started.PID)
		rp.cwd = started.Cwd
		return rp, nil
	case <-startCtx.Done():
		cleanup()
		_ = n.writeFrame(Frame{ID: sessionID, Type: FramePTYClose})
		return nil, startCtx.Err()
	case <-n.doneCh:
		cleanup()
		return nil, errors.New("remote daemon disconnected")
	}
}

func (n *RemoteDaemonNode) removePTY(id string) {
	n.mu.Lock()
	delete(n.ptys, id)
	n.mu.Unlock()
}

func (n *RemoteDaemonNode) handlePTYOutput(f Frame) {
	var chunk PTYDataPayload
	if err := json.Unmarshal(f.Payload, &chunk); err != nil || len(chunk.Data) == 0 {
		return
	}
	n.mu.Lock()
	rp := n.ptys[f.ID]
	n.mu.Unlock()
	if rp != nil {
		rp.queue.push(PTYEvent{PID: rp.pid.Load(), Data: chunk.Data})
	}
}

func (n *RemoteDaemonNode) handlePTYExit(f Frame) {
	var payload PTYExitPayload
	if len(f.Payload) > 0 {
		_ = json.Unmarshal(f.Payload, &payload)
	}
	n.mu.Lock()
	rp := n.ptys[f.ID]
	delete(n.ptys, f.ID)
	n.mu.Unlock()
	if rp == nil {
		return
	}
	rp.closed.Store(true)
	rp.queue.push(PTYEvent{
		PID:      rp.pid.Load(),
		Exited:   true,
		ExitCode: payload.ExitCode,
		Status:   payload.Status,
		Error:    payload.Error,
	})
	var ferr error
	if payload.Status == "idle_timeout" {
		ferr = ErrPTYIdleTimeout
	} else if payload.Error != "" {
		ferr = errors.New(payload.Error)
	}
	rp.queue.finish(ferr)
}

func (n *RemoteDaemonNode) closeAllPTYs(ptys map[string]*remotePTY) {
	for _, rp := range ptys {
		rp.closed.Store(true)
		rp.queue.finish(errors.New("device disconnected"))
	}
}
