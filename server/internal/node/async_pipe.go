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
	// drained runs (without the lock) when a read brings the buffer below streamWindowBytes.
	drained func()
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

// size is what a reader has yet to read (0 once nobody will).
func (p *asyncPipe) size() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0
	}
	return p.buf.Len()
}

func (p *asyncPipe) Close() error {
	p.closeWithError(io.ErrClosedPipe)
	if p.drained != nil {
		go p.drained() // nobody reads any more: let the sender go on
	}
	return nil
}
