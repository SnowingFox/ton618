package node

import (
	"bytes"
	"fmt"
	"io"
	"sync"
)

// asyncPipe is a non-blocking-write, blocking-read io.ReadCloser so the WebSocket
// readLoop never deadlocks when a caller ignores stderr or reads slowly.
type asyncPipe struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
	err    error
	// limit caps what a slow reader can leave here. A device that resumes streams waits long
	// before it is reached; an older one can't be told to, so its output is cut.
	limit int
	cut   int // bytes cut since the last note about it
	// drained runs (without the lock) when a read brings the buffer below streamWindowBytes.
	drained func()
}

func newAsyncPipe() *asyncPipe {
	p := &asyncPipe{limit: maxAsyncPipeBufBytes}
	p.cond = sync.NewCond(&p.mu)
	return p
}

// cutNote stands in the output where a part of it is missing.
func cutNote(n int) string {
	return fmt.Sprintf("\n[ton618: %d bytes of output are missing here]\n", n)
}

// cutResumeRoom is the room a pipe needs before it takes output again after a cut, so a slow
// reader sees a few notes and not one per chunk.
const cutResumeRoom = 1 << 20

func (p *asyncPipe) push(data []byte) {
	if len(data) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	room := p.limit - p.buf.Len()
	if p.cut > 0 {
		if room < cutResumeRoom {
			p.cut += len(data)
			return
		}
		p.noteCutLocked()
		room = p.limit - p.buf.Len()
	}
	n := min(len(data), max(room, 0))
	_, _ = p.buf.Write(data[:n])
	p.cut += len(data) - n
	p.cond.Broadcast()
}

func (p *asyncPipe) noteCutLocked() {
	if p.cut > 0 {
		_, _ = p.buf.WriteString(cutNote(p.cut))
		p.cut = 0
	}
}

func (p *asyncPipe) closeWithError(err error) {
	p.mu.Lock()
	if !p.closed {
		p.noteCutLocked()
		p.closed = true
		p.err = err
		p.cond.Broadcast()
	}
	p.mu.Unlock()
}

func (p *asyncPipe) Read(dst []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.buf.Len() == 0 && !p.closed {
		p.cond.Wait()
	}
	if before := p.buf.Len(); before > 0 {
		n, err := p.buf.Read(dst)
		if p.drained != nil && before >= streamWindowBytes && p.buf.Len() < streamWindowBytes {
			go p.drained()
		}
		return n, err
	}
	if p.err != nil {
		return 0, p.err
	}
	return 0, io.EOF
}

// hasRoom reports whether the sender may go on. A pipe that ended or whose reader left takes no
// more output, so it holds nobody up.
func (p *asyncPipe) hasRoom() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed || p.buf.Len() < streamWindowBytes
}

func (p *asyncPipe) Close() error {
	p.closeWithError(io.ErrClosedPipe)
	if p.drained != nil {
		go p.drained() // nobody reads any more: let the sender go on
	}
	return nil
}
