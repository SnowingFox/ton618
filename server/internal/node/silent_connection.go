package node

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// A connection can go silent: a network changed, nothing is closed, and nothing arrives any more. The heartbeats
// need about a minute to notice. Whoever is about to start something on the device asks at once (TON-518).

// comeBackWithin is how long after losing its connection a device is expected back. Nobody can tell the daemon about
// a silent connection. It notices after 75 s; one before v0.2.8 only when its system gives the connection up, which
// can take Linux a quarter of an hour.
const comeBackWithin = 20 * time.Minute

// questionID begins the id of a question for a sign of life, so that it doesn't count as work on the connection.
const questionID = "alive-"

// maxSendBacklog bounds how long data that was handed to the network may still be on its way.
const maxSendBacklog = 30 * time.Second

// heardReader notes every part of a message as it arrives, so a large one on a slow network is a sign of life too.
type heardReader struct {
	r io.Reader
	n *RemoteDaemonNode
}

func (h heardReader) Read(p []byte) (int, error) {
	c, err := h.r.Read(p)
	if c > 0 {
		h.n.lastHeard.Store(time.Now().UnixNano())
	}
	return c, err
}

// noteSending estimates until when size bytes are on their way on the slowest network. Callers hold writeMu.
func (n *RemoteDaemonNode) noteSending(size int) {
	now := time.Now()
	from := now
	if until := time.Unix(0, n.sendingUntil.Load()); until.After(now) {
		from = until
	}
	until := from.Add(time.Duration(size) * time.Second / slowestUplink)
	if most := now.Add(maxSendBacklog); until.After(most) {
		until = most
	}
	n.sendingUntil.Store(until.UnixNano())
}

// hears asks the device for a sign of life. Anything that arrives after the question counts. The wait begins when
// the question is out and what was sent before it had time to arrive.
func (n *RemoteDaemonNode) hears(ctx context.Context, wait time.Duration) bool {
	asked := time.Now().UnixNano()
	id, pong := questionID+uuid.NewString(), make(chan Frame, 1)
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return false
	}
	n.pending[id] = pong
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.pending, id)
		n.mu.Unlock()
	}()
	sent := make(chan error, 1)
	go func() { sent <- n.writeFrame(Frame{ID: id, Type: FramePing}) }()
	look := time.NewTicker(max(wait/20, time.Millisecond))
	defer look.Stop()
	var late <-chan time.Time
	for {
		select {
		case err := <-sent:
			if err != nil {
				return false
			}
			sent = nil
			backlog := max(time.Until(time.Unix(0, n.sendingUntil.Load())), 0)
			timer := time.NewTimer(wait + backlog)
			defer timer.Stop()
			late = timer.C
		case f := <-pong:
			return f.Type == FramePong
		case <-look.C:
			if n.lastHeard.Load() > asked {
				return true
			}
		case <-late:
			return n.lastHeard.Load() > asked
		case <-ctx.Done():
			return false
		case <-n.doneCh:
			return false
		}
	}
}

// answers reports whether the connection still carries anything, and drops one that doesn't: the device's streams
// then wait for it. What would end with the connection gets a second question. An older daemon stops its processes
// with the connection, so while one runs there only the heartbeats decide.
func (n *RemoteDaemonNode) answers(ctx context.Context) bool {
	if n.hears(ctx, n.timing.answerWait) {
		return true
	}
	if n.carriesSomething() && n.hears(ctx, n.timing.answerWait) {
		return true
	}
	if ctx.Err() == nil && (n.resumes || !n.runsSomething()) {
		n.drop("no answer when asked before a start")
	}
	return false
}

// carriesSomething reports whether a terminal, a model call or a request would end with this connection.
func (n *RemoteDaemonNode) carriesSomething() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for id := range n.pending {
		if !strings.HasPrefix(id, questionID) {
			return true
		}
	}
	return len(n.ptys) > 0 || len(n.proxyStreams) > 0
}

// runsSomething is carriesSomething with the processes that run on the device. A start that nobody has answered is
// not one: it is what the question is about.
func (n *RemoteDaemonNode) runsSomething() bool {
	return n.carriesSomething() || slices.ContainsFunc(n.keeper.of(n.identity.NodeID), func(s *remoteStream) bool { return s.begun.Load() })
}

func (n *RemoteDaemonNode) endedForGood() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ended
}

// lostWithDevice reports whether a process ended because of its device or the connection to it, not by itself.
func lostWithDevice(err error) bool {
	return slices.ContainsFunc([]error{target.ErrConnectionLost, ErrStreamLost, ErrDeviceAway, ErrOutcomeUnknown, ErrDeviceRevoked}, func(lost error) bool { return errors.Is(err, lost) })
}

// connectionAnswers asks the connection that the stream is on now.
func (s *remoteStream) connectionAnswers(ctx context.Context) bool {
	n, ok := s.link.current().(*RemoteDaemonNode)
	return ok && n.answers(ctx)
}

// Answers reports whether a connected device answers right now. A connection that has gone silent is dropped, so
// the device counts as away until it dials again. Nodes without a connection of their own always answer.
func (h *NodeHub) Answers(ctx context.Context, nodeID string) bool {
	rt, ok := h.GetNode(nodeID)
	if !ok {
		return false
	}
	remote, ok := rt.(*RemoteDaemonNode)
	return !ok || remote.answers(ctx)
}

// Expects reports whether a device is connected, or away only since a moment: its connection was lost, and nobody
// ended it.
func (h *NodeHub) Expects(nodeID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if _, online := h.nodes[nodeID]; online {
		return true
	}
	at, lost := h.lostAt[nodeID]
	return lost && time.Since(at) < comeBackWithin
}

// noteGoneLocked remembers when a device lost its connection, or that it was ended for good. Callers hold h.mu.
func (h *NodeHub) noteGoneLocked(nodeID string, ended bool) {
	for id, at := range h.lostAt {
		if time.Since(at) >= comeBackWithin {
			delete(h.lostAt, id)
		}
	}
	delete(h.lostAt, nodeID)
	if !ended {
		h.lostAt[nodeID] = time.Now()
	}
}

// SetSilenceLimits changes after how long a start without an answer makes the server ask, and how long the device
// may take to answer. Call it before a device connects (tests).
func (h *NodeHub) SetSilenceLimits(ask, answer time.Duration) {
	h.timing.startAsk, h.timing.answerWait = ask, answer
}
