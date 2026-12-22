package node

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

var (
	// ErrCannotAdopt: the device can't give this process to another server process.
	ErrCannotAdopt = errors.New("the device no longer has this process")
	// ErrAdoptLater: the process's own server is still connected, or the device just went away.
	ErrAdoptLater = errors.New("the process can't be taken over yet")
)

// SetAdoptable installs which streams of a server process that is gone (serverID) this one takes
// over for a device. The device stops the others.
func (h *NodeHub) SetAdoptable(fn func(id NodeIdentity, serverID string) []string) {
	h.mu.Lock()
	h.adoptable = fn
	h.mu.Unlock()
}

func (h *NodeHub) unknownServerFrame(id string, identity NodeIdentity, serverID string) Frame {
	h.mu.RLock()
	fn := h.adoptable
	h.mu.RUnlock()
	var out UnknownServerPayload
	if fn != nil {
		out.Adopt = fn(identity, serverID)
	}
	f, _ := marshalFrame(id, FrameError, out, unknownServer)
	return f
}

// AdoptStream takes over a process another server process started. Its output comes again from
// message from on. tags names the input the process already got (target.TaggedWriter).
func (n *RemoteDaemonNode) AdoptStream(ctx context.Context, id string, from uint64) (proc *target.StreamProcess, tags []string, err error) {
	if !n.adopts {
		return nil, nil, ErrCannotAdopt
	}
	from = max(from, 1)
	st, err := n.addStream(id, false, func(st *remoteStream) {
		st.adopting = true
		st.link.received, st.link.acked, st.link.ackSent, st.link.wrote = from-1, from-1, from-1, true
	})
	if err != nil {
		return nil, nil, ErrAdoptLater
	}
	f, err := marshalFrame(id, FrameExecStreamAdopt, StreamAdoptPayload{From: from}, "")
	if err == nil {
		err = n.writeFrame(f)
	}
	if err != nil {
		st.finish(err)
		return nil, nil, ErrAdoptLater
	}
	timer := time.NewTimer(streamStartTimeout)
	defer timer.Stop()
	select {
	case err := <-st.started:
		if err != nil {
			return nil, nil, err
		}
		return n.process(ctx, st, true), st.tags, nil
	case <-st.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	st.finish(ErrAdoptLater) // not a cancel: the process goes on
	return nil, nil, ErrAdoptLater
}

func (s *remoteStream) adopted(f Frame) {
	var answer StreamAdoptedPayload
	err := json.Unmarshal(f.Payload, &answer)
	switch {
	case err == nil && answer.Missing == streamBusy:
		err = ErrAdoptLater
	case err != nil || answer.Missing != "":
		err = ErrCannotAdopt
	}
	if err != nil {
		s.reply(err)
		s.finish(err)
		return
	}
	s.mu.Lock()
	s.adopting = false
	s.mu.Unlock()
	s.tags = answer.Tags
	s.link.continueAfter(answer.Input)
	s.reply(nil)
}

// process is the caller's handle on a stream.
func (n *RemoteDaemonNode) process(ctx context.Context, st *remoteStream, durable bool) *target.StreamProcess {
	go func() {
		select {
		case <-ctx.Done():
			st.cancel()
		case <-st.done:
		}
	}()
	// Never through stdin: a write there may wait for the very process this stops.
	proc := target.NewStreamProcess(st.stdout, st.stderr, &remoteStdinWriter{st: st}, st.wait, func() error { st.cancel(); return nil })
	if durable && n.adopts {
		proc.Durable = &target.DurableStream{
			NodeID: st.identity.NodeID, WorkspaceID: st.identity.WorkspaceID, CredentialID: st.identity.CredentialID,
			ServerID: n.serverID, StreamID: st.id,
			Position: st.link.lastReceived,
			Release:  func() { n.releaseStream(st) },
		}
	}
	return proc
}

// releaseStream tells the device that the result is saved, so it deletes the journal.
func (n *RemoteDaemonNode) releaseStream(st *remoteStream) {
	ctx, cancel := context.WithTimeout(context.Background(), wsWriteTimeout)
	defer cancel()
	if cur, err := n.live(ctx); err == nil {
		_ = cur.writeFrame(Frame{ID: st.id, Type: FrameExecStreamRelease})
	}
}
