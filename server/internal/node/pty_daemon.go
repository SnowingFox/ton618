package node

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

type daemonPTY struct {
	id   string
	sess PTYSession

	inMu     sync.Mutex
	inBuf    []byte
	inClosed bool
	inWake   chan struct{}
	inStop   chan struct{}
	stopOnce sync.Once
}

func newDaemonPTY(id string, sess PTYSession) *daemonPTY {
	p := &daemonPTY{
		id:     id,
		sess:   sess,
		inWake: make(chan struct{}, 1),
		inStop: make(chan struct{}),
	}
	go p.inputLoop()
	return p
}

func (p *daemonPTY) enqueueInput(data []byte) {
	if len(data) == 0 {
		return
	}
	p.inMu.Lock()
	if p.inClosed || len(p.inBuf)+len(data) > maxDaemonPTYInputBytes {
		p.inMu.Unlock()
		return
	}
	p.inBuf = append(p.inBuf, data...)
	p.inMu.Unlock()
	select {
	case p.inWake <- struct{}{}:
	default:
	}
}

func (p *daemonPTY) inputLoop() {
	for {
		select {
		case <-p.inStop:
			return
		case <-p.inWake:
			for {
				p.inMu.Lock()
				if p.inClosed || len(p.inBuf) == 0 {
					p.inMu.Unlock()
					break
				}
				chunk := p.inBuf
				p.inBuf = nil
				p.inMu.Unlock()

				wctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				err := p.sess.Write(wctx, chunk)
				cancel()
				if err != nil {
					return
				}
			}
		}
	}
}

func (p *daemonPTY) stop() {
	p.stopOnce.Do(func() {
		p.inMu.Lock()
		p.inClosed = true
		p.inBuf = nil
		p.inMu.Unlock()
		close(p.inStop)
		if p.sess != nil {
			_ = p.sess.Close()
		}
	})
}

func (c *DaemonClient) ptyCap() int {
	if c.cfg.MaxPTYSessions > 0 {
		return c.cfg.MaxPTYSessions
	}
	return MaxDaemonPTYSessions
}

func (c *DaemonClient) supportsPTYCapability() bool {
	if !ptySupportedOnOS() {
		return false
	}
	for _, cap := range c.cfg.Capabilities {
		if cap == CapabilityPTY {
			return true
		}
	}
	return false
}

func (s *daemonSession) activePTYCount() int {
	s.ptyMu.Lock()
	defer s.ptyMu.Unlock()
	return len(s.ptys)
}

func (s *daemonSession) lookupPTY(id string) *daemonPTY {
	s.ptyMu.Lock()
	defer s.ptyMu.Unlock()
	return s.ptys[id]
}

func (s *daemonSession) closePTYs() {
	s.ptyMu.Lock()
	s.ptyClosed = true
	list := make([]*daemonPTY, 0, len(s.ptys))
	for id, p := range s.ptys {
		if p != nil {
			list = append(list, p)
		}
		delete(s.ptys, id)
	}
	s.ptyMu.Unlock()
	for _, p := range list {
		p.stop()
	}
}

func (s *daemonSession) handlePTYStart(f Frame) {
	if !s.client.supportsPTYCapability() {
		s.sendError(f.ID, ErrPTYUnsupported.Error())
		return
	}
	var req PTYStartPayload
	if len(f.Payload) > 0 {
		if err := json.Unmarshal(f.Payload, &req); err != nil {
			s.sendError(f.ID, "invalid pty.start payload: "+err.Error())
			return
		}
	}

	// Atomically reserve a slot under ptyMu before spawning the shell to enforce the per-daemon cap.
	s.ptyMu.Lock()
	if s.ptyClosed {
		s.ptyMu.Unlock()
		s.sendError(f.ID, ErrNotConnected.Error())
		return
	}
	if _, exists := s.ptys[f.ID]; exists {
		s.ptyMu.Unlock()
		s.sendError(f.ID, "duplicate pty session id")
		return
	}
	if len(s.ptys) >= s.client.ptyCap() {
		s.ptyMu.Unlock()
		s.sendError(f.ID, ErrPTYSessionCap.Error())
		return
	}
	s.ptys[f.ID] = nil // reserved slot
	s.ptyMu.Unlock()

	releaseSlot := func() {
		s.ptyMu.Lock()
		delete(s.ptys, f.ID)
		s.ptyMu.Unlock()
	}

	idleTimeout := s.client.cfg.PTYIdleTimeout
	if req.IdleTimeoutMS > 0 {
		reqIdle := time.Duration(req.IdleTimeoutMS) * time.Millisecond
		if idleTimeout <= 0 || reqIdle < idleTimeout {
			idleTimeout = reqIdle
		}
	}

	sess, err := StartLocalPTY(s.ctx, PTYSpec{
		Cwd:             req.Cwd,
		Cols:            req.Cols,
		Rows:            req.Rows,
		Env:             req.Env,
		IdleTimeout:     idleTimeout,
		HomeDirOverride: s.client.cfg.HomeDirOverride,

		KeepWhileRunning: req.KeepWhileRunning,
	})
	if err != nil {
		releaseSlot()
		s.sendError(f.ID, err.Error())
		return
	}

	dp := newDaemonPTY(f.ID, sess)
	s.ptyMu.Lock()
	if s.ptyClosed || s.ctx.Err() != nil {
		delete(s.ptys, f.ID)
		s.ptyMu.Unlock()
		dp.stop()
		return
	}
	s.ptys[f.ID] = dp
	s.ptyMu.Unlock()

	shellName := ""
	if withShell, ok := sess.(interface{ Shell() string }); ok {
		shellName = withShell.Shell()
	}
	started, err := marshalFrame(f.ID, FramePTYStarted, PTYStartedPayload{
		PID:   sess.PID(),
		Cwd:   sess.Cwd(),
		Shell: shellName,
	}, "")
	if err != nil || s.writeFrame(started) != nil {
		releaseSlot()
		dp.stop()
		return
	}

	var exitPayload *PTYExitPayload
	for ev := range sess.Events() {
		if len(ev.Data) > 0 {
			out, mErr := marshalFrame(f.ID, FramePTYOutput, PTYDataPayload{Data: ev.Data}, "")
			if mErr != nil || s.writeFrame(out) != nil {
				break
			}
		}
		if ev.Exited {
			exitPayload = &PTYExitPayload{
				ExitCode: ev.ExitCode,
				Status:   ev.Status,
				Error:    ev.Error,
			}
		}
	}

	s.ptyMu.Lock()
	if cur, ok := s.ptys[f.ID]; ok && cur == dp {
		delete(s.ptys, f.ID)
	}
	s.ptyMu.Unlock()
	dp.stop()

	if s.ctx.Err() != nil {
		return
	}
	if exitPayload == nil {
		exitPayload = &PTYExitPayload{}
		if serr := sess.Err(); serr != nil {
			exitPayload.Error = serr.Error()
		}
	}
	if exitFrame, mErr := marshalFrame(f.ID, FramePTYExit, *exitPayload, ""); mErr == nil {
		_ = s.writeFrame(exitFrame)
	}
}

func (s *daemonSession) handlePTYInput(f Frame) {
	var chunk PTYDataPayload
	if err := json.Unmarshal(f.Payload, &chunk); err != nil || len(chunk.Data) == 0 {
		return
	}
	if dp := s.lookupPTY(f.ID); dp != nil {
		dp.enqueueInput(chunk.Data)
	}
}

func (s *daemonSession) handlePTYResize(f Frame) {
	var req PTYResizePayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		return
	}
	if dp := s.lookupPTY(f.ID); dp != nil && dp.sess != nil {
		go func() {
			rctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			defer cancel()
			_ = dp.sess.Resize(rctx, req.Cols, req.Rows)
		}()
	}
}

func (s *daemonSession) handlePTYSignal(f Frame) {
	var req PTYSignalPayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		return
	}
	if dp := s.lookupPTY(f.ID); dp != nil && dp.sess != nil {
		go func() {
			sctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			defer cancel()
			_ = dp.sess.Signal(sctx, req.Signal)
		}()
	}
}

func (s *daemonSession) handlePTYClose(f Frame) {
	s.ptyMu.Lock()
	dp := s.ptys[f.ID]
	delete(s.ptys, f.ID)
	s.ptyMu.Unlock()
	if dp != nil {
		go dp.stop()
	}
}

func (s *daemonSession) dispatchPTY(f Frame) bool {
	switch f.Type {
	case FramePTYStart:
		go s.handlePTYStart(f)
	case FramePTYInput:
		s.handlePTYInput(f)
	case FramePTYResize:
		s.handlePTYResize(f)
	case FramePTYSignal:
		s.handlePTYSignal(f)
	case FramePTYClose:
		s.handlePTYClose(f)
	default:
		return false
	}
	return true
}
