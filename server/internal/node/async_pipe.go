package node

import (
	"bytes"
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
}

func newAsyncPipe() *asyncPipe {
	p := &asyncPipe{}
	p.cond = sync.NewCond(&p.mu)
	return p
}

func (p *asyncPipe) push(data []byte) {
	if len(data) == 0 {
		return
	}
	p.mu.Lock()
	if !p.closed {
		if p.buf.Len()+len(data) <= maxAsyncPipeBufBytes {
			_, _ = p.buf.Write(data)
		} else if remain := maxAsyncPipeBufBytes - p.buf.Len(); remain > 0 {
			_, _ = p.buf.Write(data[:remain])
		}
		p.cond.Broadcast()
	}
	p.mu.Unlock()
}

func (p *asyncPipe) closeWithError(err error) {
	p.mu.Lock()
	if !p.closed {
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
	if p.buf.Len() > 0 {
		return p.buf.Read(dst)
	}
	if p.err != nil {
		return 0, p.err
	}
	return 0, io.EOF
}

func (p *asyncPipe) Close() error {
	p.closeWithError(io.ErrClosedPipe)
	return nil
}
