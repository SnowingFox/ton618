package node

import (
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// Takeover (TON-374): the server process that started a stream is gone, and another one continues
// it from the journal. The daemon keeps such a stream only if the new server says it wants it.

// goneServer is the answer that the server process the daemon asked for is gone, with the streams
// of it the answering process wants to take over.
type goneServer struct{ adopt []string }

func (goneServer) Error() string        { return errUnknownServer.Error() }
func (goneServer) Is(target error) bool { return target == errUnknownServer }

// serverGone stops the processes of a server that is gone, except those its successor takes over.
func (c *DaemonClient) serverGone(serverID string, err error) {
	var gone goneServer
	_ = errors.As(err, &gone)
	kept := 0
	stop := c.streamsWhere(func(st *daemonStream) bool {
		if !st.ofServer(serverID) || !isDetached(st) {
			return false
		}
		if slices.Contains(gone.adopt, st.id) && st.link.canStartOver() {
			st.handedOver = true
			kept++
			return false
		}
		return true
	})
	if kept > 0 {
		c.cfg.Logger.Printf("the server was replaced; %d running process(es) wait for the new one", kept)
	}
	if len(stop) > 0 {
		c.cfg.Logger.Printf("the server that started them is gone; stopping %d process(es)", len(stop))
		stopStreams(stop)
	}
}

// adoptStream gives a stream to the server on this session, from message req.From on.
func (s *daemonSession) adoptStream(f Frame) {
	c := s.client
	req := StreamAdoptPayload{From: 1}
	_ = json.Unmarshal(f.Payload, &req)
	req.From = max(req.From, 1)
	c.streamMu.Lock()
	st := c.streams[f.ID]
	c.streamMu.Unlock()
	answer := StreamAdoptedPayload{Missing: streamGone}
	if st != nil {
		answer.Missing = streamBusy // its own server is still connected
		if isDetached(st) {
			answer.Missing = streamGone
			if input, ok := st.link.startOver(req.From); ok {
				st.mu.Lock()
				if st.graceStop != nil {
					st.graceStop.Stop()
					st.graceStop = nil
				}
				st.mu.Unlock()
				answer = StreamAdoptedPayload{Input: input, Tags: st.inputTags()}
			}
		}
	}
	reply, err := marshalFrame(f.ID, FrameExecStreamAdopted, answer, "")
	if err != nil || s.writeFrame(reply) != nil || answer.Missing != "" {
		return
	}
	// It belongs to this server once the server confirms something (claim): if the answer above is
	// lost, the server asks again and the stream starts over once more.
	st.link.attachAt(s, req.From-1)
	c.cfg.Logger.Printf("the new server continues process %s", st.id)
}

// claim records which server process a stream belongs to now.
func (c *DaemonClient) claim(st *daemonStream, serverID string) {
	c.streamMu.Lock()
	st.serverID, st.handedOver = serverID, false
	c.streamMu.Unlock()
}

func (st *daemonStream) rememberTag(f Frame) {
	var chunk struct {
		Tag string `json:"tag"`
	}
	if json.Unmarshal(f.Payload, &chunk) == nil && chunk.Tag != "" {
		st.mu.Lock()
		st.tags = append(st.tags, chunk.Tag)
		st.mu.Unlock()
	}
}

func (st *daemonStream) inputTags() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.tags)
}

func (st *daemonStream) release() { st.releaseOnce.Do(func() { close(st.released) }) }

// unreleasedWait bounds how long a finished process's journal waits for a connected server to say
// it is done with it.
const unreleasedWait = 10 * time.Minute

// waitReleased keeps a finished stream until the server saved its result: a server that dies in
// between is replaced by one that reads it again.
func (st *daemonStream) waitReleased() {
	if !st.link.canStartOver() {
		return
	}
	select {
	case <-st.released:
	case <-time.After(unreleasedWait):
	}
}
