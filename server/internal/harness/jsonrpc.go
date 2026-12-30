package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// errLineTooLong: past this size nothing can read what the agent sent.
var errLineTooLong = fmt.Errorf("a line longer than %d MB", MaxScannerBufferBytes>>20)

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcResponse struct {
	Result json.RawMessage
	Err    *rpcError
	Closed bool
}

// jsonRPCConn multiplexes newline-delimited JSON-RPC 2.0 over a StreamProcess's stdin/stdout pipes.
type jsonRPCConn struct {
	proc   *target.StreamProcess
	stderr *cappedBuffer

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan rpcResponse

	handlerMu       sync.RWMutex
	onNotification  func(method string, params json.RawMessage)
	onServerRequest func(id json.RawMessage, method string, params json.RawMessage)

	doneCh   chan struct{}
	closeSeq sync.Once
	readErr  error
}

func newJSONRPCConn(proc *target.StreamProcess) *jsonRPCConn {
	c := &jsonRPCConn{
		proc:    proc,
		stderr:  newCappedBuffer(DefaultStderrCapBytes),
		pending: make(map[string]chan rpcResponse),
		doneCh:  make(chan struct{}),
	}
	go func() {
		if proc.Stderr != nil {
			_, _ = io.Copy(c.stderr, proc.Stderr)
			_ = proc.Stderr.Close()
		}
	}()
	go c.readLoop()
	return c
}

func (c *jsonRPCConn) SetHandlers(
	onNotif func(method string, params json.RawMessage),
	onReq func(id json.RawMessage, method string, params json.RawMessage),
) {
	c.handlerMu.Lock()
	c.onNotification = onNotif
	c.onServerRequest = onReq
	c.handlerMu.Unlock()
}

func (c *jsonRPCConn) Alive() bool {
	select {
	case <-c.doneCh:
		return false
	default:
		return true
	}
}

func (c *jsonRPCConn) Done() <-chan struct{} {
	return c.doneCh
}

func (c *jsonRPCConn) Stderr() string {
	return c.stderr.String()
}

func (c *jsonRPCConn) readLoop() {
	defer func() {
		if c.proc.Stdout != nil {
			_ = c.proc.Stdout.Close()
		}
		// In this order: a call that starts in between sees the end instead of waiting for its answer.
		close(c.doneCh)
		c.failAllPending()
	}()

	scanner := bufio.NewScanner(c.proc.Stdout)
	scanner.Buffer(make([]byte, InitialScannerBufferBytes), MaxScannerBufferBytes)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg rpcEnvelope
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}

		hasID := len(msg.ID) > 0 && string(msg.ID) != "null"
		if msg.Method != "" {
			if hasID {
				c.handlerMu.RLock()
				reqFn := c.onServerRequest
				c.handlerMu.RUnlock()
				if reqFn != nil {
					idCopy := append(json.RawMessage(nil), msg.ID...)
					paramsCopy := append(json.RawMessage(nil), msg.Params...)
					go reqFn(idCopy, msg.Method, paramsCopy)
				} else {
					_ = c.Respond(msg.ID, nil, &rpcError{Code: -32601, Message: "no request handler active"})
				}
			} else {
				c.handlerMu.RLock()
				notifFn := c.onNotification
				c.handlerMu.RUnlock()
				if notifFn != nil {
					notifFn(msg.Method, msg.Params)
				}
			}
			continue
		}

		if hasID {
			key := canonicalRPCID(msg.ID)
			c.pendingMu.Lock()
			ch, ok := c.pending[key]
			if ok {
				delete(c.pending, key)
			}
			c.pendingMu.Unlock()
			if ok {
				ch <- rpcResponse{Result: msg.Result, Err: msg.Error}
			}
		}
	}
	c.readErr = scanner.Err()
	if errors.Is(c.readErr, bufio.ErrTooLong) {
		c.readErr = errLineTooLong
	}
}

func (c *jsonRPCConn) failAllPending() {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for k, ch := range c.pending {
		delete(c.pending, k)
		ch <- rpcResponse{Closed: true}
	}
}

func canonicalRPCID(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return "s:" + s
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return "n:" + strconv.FormatInt(n, 10)
	}
	return trimmed
}

func (c *jsonRPCConn) writeLine(v any) error { return c.writeLineAs(nil, v) }

func (c *jsonRPCConn) writeLineAs(w *inputWrite, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.proc.Stdin == nil {
		return errors.New("stdin closed")
	}
	if !w.begin() {
		return errInputDropped
	}
	_, err = c.proc.Stdin.Write(data)
	return err
}

// Call sends a JSON-RPC 2.0 request and waits for its matching response. When ctx ends first, the
// error is ctx's own if the request was never sent, else ErrInputUnknown.
func (c *jsonRPCConn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.CallWritten(ctx, method, params, nil)
}

// CallWritten is Call that also tells when the whole request is on its way to the agent, before the answer.
func (c *jsonRPCConn) CallWritten(ctx context.Context, method string, params any, written func()) (json.RawMessage, error) {
	result, err := c.call(ctx, method, params, written)
	if err != nil {
		if c.proc.ConnectionLost() {
			err = fmt.Errorf("%w: %w", target.ErrConnectionLost, err)
		}
		return nil, c.callFailed(method, err)
	}
	return result, nil
}

func (c *jsonRPCConn) call(ctx context.Context, method string, params any, written func()) (json.RawMessage, error) {
	idNum := c.nextID.Add(1)
	idRaw := json.RawMessage(strconv.FormatInt(idNum, 10))
	key := "n:" + strconv.FormatInt(idNum, 10)

	ch := make(chan rpcResponse, 1)
	c.pendingMu.Lock()
	select {
	case <-c.doneCh:
		c.pendingMu.Unlock()
		return nil, c.closedErr(method)
	default:
		c.pending[key] = ch
	}
	c.pendingMu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      idNum,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}

	if err := writeWithin(ctx, func(w *inputWrite) error { return c.writeLineAs(w, req) }); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		if errors.Is(err, ErrInputUnknown) || errors.Is(err, ctx.Err()) {
			return nil, err
		}
		return nil, fmt.Errorf("jsonrpc send %s (id=%s): %w", method, string(idRaw), err)
	}
	if written != nil {
		written()
	}

	select {
	case resp := <-ch:
		if resp.Closed {
			return nil, c.closedErr(method)
		}
		if resp.Err != nil {
			return nil, resp.Err
		}
		return resp.Result, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		return nil, ErrInputUnknown
	}
}

// closedErr says why the connection ended. Only for use after it did.
func (c *jsonRPCConn) closedErr(method string) error {
	if c.readErr != nil {
		return fmt.Errorf("jsonrpc connection closed during %s: %w", method, c.readErr)
	}
	if stderr := c.Stderr(); stderr != "" {
		return fmt.Errorf("jsonrpc connection closed during %s: %s", method, stderr)
	}
	return fmt.Errorf("jsonrpc connection closed during %s", method)
}

// Notify sends a JSON-RPC 2.0 notification (no response expected).
func (c *jsonRPCConn) Notify(method string, params any) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	return c.writeLine(msg)
}

// Respond replies to a server-initiated JSON-RPC 2.0 request.
func (c *jsonRPCConn) Respond(id json.RawMessage, result any, rpcErr *rpcError) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
	}
	if rpcErr != nil {
		msg["error"] = rpcErr
	} else {
		if result == nil {
			result = map[string]any{}
		}
		msg["result"] = result
	}
	return c.writeLine(msg)
}

// Close terminates the underlying process group cleanly.
// turnEndCloseWait bounds how long a finished turn waits for its agent process to stop. It takes
// well under 100 ms on a computer that answers; a device that is away must not hold the turn open.
const turnEndCloseWait = 2 * time.Second

// closeAtTurnEnd stops the agent process together with its turn (TON-388). A process keeps the
// variables it was started with (the turn's token, turn id, git identity, route key), and the token
// dies with the turn, so no later turn may run on it: the next one starts its own and resumes the
// session.
func (c *jsonRPCConn) closeAtTurnEnd() {
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = c.Close()
	}()
	timer := time.NewTimer(turnEndCloseWait)
	defer timer.Stop()
	select {
	case <-stopped:
	case <-timer.C:
	}
}

func (c *jsonRPCConn) Close() error {
	var err error
	c.closeSeq.Do(func() {
		c.SetHandlers(nil, nil)
		err = c.proc.Cancel()
		_ = c.proc.Wait()
	})
	return err
}
