package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	proxyHeadTimeout       = 125 * time.Second
	proxyStreamChanCap     = 128
	proxyStreamSendTimeout = 200 * time.Millisecond
)

// ErrProxyStreamBackpressure is returned on a ProxyHTTP response stream when a slow or
// stalled consumer fills the proxy buffer and the stream is aborted to protect readLoop.
var ErrProxyStreamBackpressure = errors.New("remote http proxy stream aborted: consumer backpressure")

type proxyStream struct {
	ch     chan Frame
	cancel chan struct{}
	once   sync.Once

	errMu sync.Mutex
	err   error
}

func newProxyStream() *proxyStream {
	return &proxyStream{
		ch:     make(chan Frame, proxyStreamChanCap),
		cancel: make(chan struct{}),
	}
}

func (ps *proxyStream) abort(err error) {
	ps.once.Do(func() {
		ps.errMu.Lock()
		ps.err = err
		ps.errMu.Unlock()
		close(ps.cancel)
	})
}

func (ps *proxyStream) abortErr() error {
	ps.errMu.Lock()
	defer ps.errMu.Unlock()
	return ps.err
}

type proxyPipeReader struct {
	*io.PipeReader
	onClose func()
}

func (r *proxyPipeReader) Close() error {
	if r.onClose != nil {
		r.onClose()
	}
	return r.PipeReader.Close()
}

func (n *RemoteDaemonNode) deliverProxyStream(f Frame) {
	n.mu.Lock()
	ps, ok := n.proxyStreams[f.ID]
	n.mu.Unlock()
	if !ok {
		return
	}
	// Fast non-blocking send avoids timer overhead for healthy consumers.
	select {
	case ps.ch <- f:
		if f.Type == FrameHTTPProxyEnd || f.Type == FrameHTTPProxyResult || f.Type == FrameError {
			n.removeProxyStream(f.ID)
		}
		return
	case <-ps.cancel:
		return
	case <-n.doneCh:
		ps.abort(errors.New("remote daemon disconnected"))
		return
	default:
	}

	// Buffer is full: allow a brief grace period for transient pauses, then abort ONLY this
	// stalled proxy stream (sending FrameHTTPProxyCancel) so readLoop never blocks past the
	// 8s heartbeat pong deadline and tears down the entire daemon connection.
	timer := time.NewTimer(proxyStreamSendTimeout)
	defer timer.Stop()
	select {
	case ps.ch <- f:
		if f.Type == FrameHTTPProxyEnd || f.Type == FrameHTTPProxyResult || f.Type == FrameError {
			n.removeProxyStream(f.ID)
		}
	case <-ps.cancel:
	case <-n.doneCh:
		ps.abort(errors.New("remote daemon disconnected"))
	case <-timer.C:
		removed := n.removeProxyStream(f.ID)
		ps.abort(ErrProxyStreamBackpressure)
		if removed {
			go func(id string) {
				_ = n.writeFrame(Frame{ID: id, Type: FrameHTTPProxyCancel})
			}(f.ID)
		}
	}
}

func (n *RemoteDaemonNode) removeProxyStream(id string) bool {
	n.mu.Lock()
	_, ok := n.proxyStreams[id]
	delete(n.proxyStreams, id)
	n.mu.Unlock()
	return ok
}

func (n *RemoteDaemonNode) ProxyHTTP(ctx context.Context, req ProxyHTTPRequest) (*ProxyHTTPResponse, error) {
	if err := ValidateLocalHTTPURL(req.URL, false); err != nil {
		return nil, err
	}

	reqID := uuid.NewString()
	ps := newProxyStream()

	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil, errors.New("remote daemon disconnected")
	}
	n.proxyStreams[reqID] = ps
	n.mu.Unlock()

	reqFrame, err := marshalFrame(reqID, FrameHTTPProxy, req, "")
	if err != nil {
		n.removeProxyStream(reqID)
		ps.abort(err)
		return nil, err
	}
	if err := n.writeFrame(reqFrame); err != nil {
		n.removeProxyStream(reqID)
		ps.abort(err)
		return nil, err
	}

	// Only bound waiting for the response headers when ctx has no deadline; never impose a hard
	// total timeout on the subsequent streaming response body.
	var headTimerC <-chan time.Time
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		headTimer := time.NewTimer(proxyHeadTimeout)
		headTimerC = headTimer.C
		defer headTimer.Stop()
	}

	var first Frame
	select {
	case first = <-ps.ch:
	default:
		select {
		case first = <-ps.ch:
		case <-ps.cancel:
			n.removeProxyStream(reqID)
			if err := ps.abortErr(); err != nil {
				return nil, err
			}
			return nil, errors.New("remote daemon disconnected")
		case <-ctx.Done():
			n.removeProxyStream(reqID)
			ps.abort(ctx.Err())
			go func() {
				_ = n.writeFrame(Frame{ID: reqID, Type: FrameHTTPProxyCancel})
			}()
			return nil, ctx.Err()
		case <-headTimerC:
			n.removeProxyStream(reqID)
			ps.abort(context.DeadlineExceeded)
			go func() {
				_ = n.writeFrame(Frame{ID: reqID, Type: FrameHTTPProxyCancel})
			}()
			return nil, context.DeadlineExceeded
		}
	}

	if first.Type == FrameError || first.Error != "" {
		n.removeProxyStream(reqID)
		msg := first.Error
		if msg == "" {
			msg = "remote http proxy error"
		}
		ps.abort(errors.New(msg))
		return nil, errors.New(msg)
	}

	// Backward compatibility: older daemons reply with a single buffered FrameHTTPProxyResult.
	if first.Type == FrameHTTPProxyResult {
		n.removeProxyStream(reqID)
		var out ProxyHTTPResponse
		if err := json.Unmarshal(first.Payload, &out); err != nil {
			return nil, fmt.Errorf("decode http_proxy response: %w", err)
		}
		return &out, nil
	}

	if first.Type != FrameHTTPProxyHead {
		n.removeProxyStream(reqID)
		err := fmt.Errorf("unexpected http_proxy frame %q", first.Type)
		ps.abort(err)
		return nil, err
	}

	var head HTTPProxyHeadPayload
	if err := json.Unmarshal(first.Payload, &head); err != nil {
		n.removeProxyStream(reqID)
		ps.abort(err)
		go func() {
			_ = n.writeFrame(Frame{ID: reqID, Type: FrameHTTPProxyCancel})
		}()
		return nil, fmt.Errorf("decode http_proxy head: %w", err)
	}

	pr, pw := io.Pipe()
	readerClosed := make(chan struct{})
	var closeReaderOnce sync.Once
	pumpDone := make(chan struct{})
	var cancelOnce sync.Once
	sendCancel := func() {
		cancelOnce.Do(func() {
			_ = n.writeFrame(Frame{ID: reqID, Type: FrameHTTPProxyCancel})
		})
	}

	// Pump incoming FrameHTTPProxyChunk frames into pw until FrameHTTPProxyEnd, error, cancel, or disconnect.
	go func() {
		defer ps.abort(io.ErrClosedPipe)
		defer n.removeProxyStream(reqID)
		defer close(pumpDone)

		for {
			var f Frame
			// Drain buffered frames before observing cancel/disconnect so a completed stream
			// whose End frame already arrived before WS teardown still finishes cleanly.
			select {
			case f = <-ps.ch:
			default:
				select {
				case f = <-ps.ch:
				case <-ps.cancel:
					err := ps.abortErr()
					if err == nil {
						err = errors.New("remote daemon disconnected")
					}
					_ = pw.CloseWithError(err)
					return
				}
			}

			switch f.Type {
			case FrameHTTPProxyChunk:
				var chunk HTTPProxyChunkPayload
				if err := json.Unmarshal(f.Payload, &chunk); err != nil {
					_ = pw.CloseWithError(fmt.Errorf("decode http_proxy chunk: %w", err))
					sendCancel()
					return
				}
				if len(chunk.Data) > 0 {
					if _, err := pw.Write(chunk.Data); err != nil {
						select {
						case <-ps.cancel:
						default:
							n.removeProxyStream(reqID)
							ps.abort(err)
							sendCancel()
						}
						return
					}
				}
			case FrameHTTPProxyEnd:
				var end HTTPProxyEndPayload
				if len(f.Payload) > 0 {
					_ = json.Unmarshal(f.Payload, &end)
				}
				if end.Error != "" {
					_ = pw.CloseWithError(errors.New(end.Error))
				} else {
					_ = pw.Close()
				}
				return
			case FrameError:
				msg := f.Error
				if msg == "" {
					msg = "remote http proxy error"
				}
				_ = pw.CloseWithError(errors.New(msg))
				return
			}
		}
	}()

	// Watch caller context, early reader close, and WS disconnect so blocked writes/reads
	// always unblock promptly and the daemon aborts the upstream request when cancelled.
	go func() {
		select {
		case <-ctx.Done():
			n.removeProxyStream(reqID)
			ps.abort(ctx.Err())
			_ = pw.CloseWithError(ctx.Err())
			sendCancel()
		case <-readerClosed:
			select {
			case <-pumpDone:
				return
			default:
			}
			n.removeProxyStream(reqID)
			ps.abort(io.ErrClosedPipe)
			_ = pw.CloseWithError(io.ErrClosedPipe)
			sendCancel()
		case <-ps.cancel:
			select {
			case <-pumpDone:
				return
			default:
			}
			err := ps.abortErr()
			if err == nil {
				err = errors.New("remote daemon disconnected")
			}
			_ = pw.CloseWithError(err)
		case <-pumpDone:
		}
	}()

	stream := &proxyPipeReader{
		PipeReader: pr,
		onClose: func() {
			closeReaderOnce.Do(func() {
				close(readerClosed)
			})
		},
	}

	return &ProxyHTTPResponse{
		StatusCode: head.StatusCode,
		Headers:    head.Headers,
		Stream:     stream,
	}, nil
}
