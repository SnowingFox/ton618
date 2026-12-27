package e2b

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// envd speaks Connect-RPC on port 49983. Streaming calls (process.Process/Start, Connect) use
// application/connect+json where each message is enveloped as [flags:1][len:4 big-endian][json]
// and flag 0x02 marks the end-of-stream message ({"error": {...}} on failure). Unary calls
// (SendInput, Update, SendSignal) use application/json. Shapes follow
// spec/envd/process/process.proto (proto3 JSON: lowerCamelCase, bytes as base64).

const (
	connectContentType     = "application/connect+json"
	connectJSONContentType = "application/json"
	envelopeEndStream      = 0x02
	maxEnvelope            = 8 << 20
	maxCapture             = 256 << 10
	maxPTYInputChunk       = 4096
)

// PTYStartupTimeout bounds initial HTTP dial, response headers, and waiting for the first
// PTY envelope in StartPTY/ConnectPTY without affecting an already-established live session.
var PTYStartupTimeout = 15 * time.Second

type ptySize struct {
	Cols uint32 `json:"cols"`
	Rows uint32 `json:"rows"`
}

type ptySpec struct {
	Size ptySize `json:"size"`
}

type processConfig struct {
	Cmd  string            `json:"cmd"`
	Args []string          `json:"args,omitempty"`
	Envs map[string]string `json:"envs,omitempty"`
	Cwd  string            `json:"cwd,omitempty"`
}

type startRequest struct {
	Process processConfig `json:"process"`
	PTY     *ptySpec      `json:"pty,omitempty"`
	Tag     string        `json:"tag,omitempty"`
	Stdin   *bool         `json:"stdin,omitempty"`
}

type processSelector struct {
	PID uint32 `json:"pid,omitempty"`
	Tag string `json:"tag,omitempty"`
}

type connectRequest struct {
	Process processSelector `json:"process"`
}

type processInput struct {
	Stdin string `json:"stdin,omitempty"`
	PTY   string `json:"pty,omitempty"`
}

type sendInputRequest struct {
	Process processSelector `json:"process"`
	Input   processInput    `json:"input"`
}

type updateRequest struct {
	Process processSelector `json:"process"`
	PTY     *ptySpec        `json:"pty,omitempty"`
}

type sendSignalRequest struct {
	Process processSelector `json:"process"`
	Signal  string          `json:"signal"`
}

type connectError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type processEvent struct {
	Start *struct {
		PID uint32 `json:"pid"`
	} `json:"start,omitempty"`
	Data *struct {
		Stdout string `json:"stdout,omitempty"`
		Stderr string `json:"stderr,omitempty"`
		PTY    string `json:"pty,omitempty"`
	} `json:"data,omitempty"`
	End *struct {
		ExitCode int    `json:"exitCode"`
		Exited   bool   `json:"exited"`
		Status   string `json:"status"`
		Error    string `json:"error,omitempty"`
	} `json:"end,omitempty"`
	Keepalive *struct{} `json:"keepalive,omitempty"`
}

type startResponse struct {
	Event processEvent `json:"event"`
}

type endOfStream struct {
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// envdBase is where envd for conn is reached, and whether header routing is in use.
func (d *Driver) envdBase(c sandbox.Conn) string {
	if d.sandbox != "" {
		return d.sandbox
	}
	domain := c.Domain
	if domain == "" {
		domain = d.domain
	}
	return fmt.Sprintf("https://%d-%s.%s", EnvdPort, c.Ref, domain)
}

func (d *Driver) envdRequest(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, method, path string, body []byte, user string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, d.envdBase(c)+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// Routing headers on every call (the SDK sends them too); a subdomain-routed edge ignores
	// them, a single-endpoint (E2B_SANDBOX_URL) edge needs them.
	req.Header.Set("E2b-Sandbox-Id", c.Ref)
	req.Header.Set("E2b-Sandbox-Port", fmt.Sprint(EnvdPort))
	if c.AccessToken != "" {
		req.Header.Set("X-Access-Token", c.AccessToken)
	}
	if meta.RequestID != "" {
		req.Header.Set("X-Request-Id", meta.RequestID)
	}
	if user == "" {
		user = "user"
	}
	// envd picks the OS user from Basic auth with an empty password.
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":")))
	if d.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", d.cfg.UserAgent)
	}
	return req, nil
}

func envelope(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 5+len(b))
	binary.BigEndian.PutUint32(out[1:5], uint32(len(b)))
	copy(out[5:], b)
	return out, nil
}

func readEnvelope(r *bufio.Reader) (flags byte, payload []byte, err error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > maxEnvelope {
		return 0, nil, fmt.Errorf("envd message too large (%d bytes)", n)
	}
	payload = make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return hdr[0], payload, nil
}

// Exec implements sandbox.Driver.
//   - Background: the command is detached inside the sandbox (nohup … &) so it survives the
//     RPC ending on any envd version; Exec returns once envd reports the wrapper started.
//   - Foreground: stdout/stderr are captured (tail-capped) until the process ends or ctx/the
//     spec timeout ends.
func (d *Driver) Exec(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if len(spec.Cmd) == 0 {
		return sandbox.ExecResult{}, errors.New("exec: empty command")
	}
	cfg := processConfig{Cmd: spec.Cmd[0], Args: spec.Cmd[1:], Envs: spec.Env, Cwd: spec.Cwd}
	if spec.Background {
		cfg = processConfig{
			Cmd:  "/bin/bash",
			Args: []string{"-c", "nohup " + shellJoin(spec.Cmd) + " >/tmp/ton618-bg.log 2>&1 < /dev/null &"},
			Envs: spec.Env,
			Cwd:  spec.Cwd,
		}
	}
	body, err := envelope(startRequest{Process: cfg})
	if err != nil {
		return sandbox.ExecResult{}, err
	}
	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}
	req, err := d.envdRequest(ctx, meta, c, http.MethodPost, "/process.Process/Start", body, spec.User)
	if err != nil {
		return sandbox.ExecResult{}, err
	}
	req.Header.Set("Content-Type", connectContentType)
	req.Header.Set("Connect-Protocol-Version", "1")
	resp, err := d.client.Do(req)
	if err != nil {
		return sandbox.ExecResult{}, &sandbox.ProviderError{Op: "exec", Message: transportMessage(err), Kind: sandbox.ErrRetryable}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return sandbox.ExecResult{}, &sandbox.ProviderError{Op: "exec", Status: resp.StatusCode, Message: strings.TrimSpace(string(raw)),
			ProviderRequestID: providerRequestID(resp.Header, meta.RequestID), Kind: kindFor(resp.StatusCode)}
	}
	br := bufio.NewReader(resp.Body)
	var res sandbox.ExecResult
	var stdout, stderr capBuffer
	for {
		flags, payload, err := readEnvelope(br)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				if ctx.Err() != nil {
					return res, fmt.Errorf("exec: %w", ctx.Err())
				}
				return res, errors.New("exec: envd closed the stream before the process ended")
			}
			if ctx.Err() != nil {
				return res, fmt.Errorf("exec: %w", ctx.Err())
			}
			return res, fmt.Errorf("exec: read stream: %w", err)
		}
		if flags&envelopeEndStream != 0 {
			var eos endOfStream
			_ = json.Unmarshal(payload, &eos)
			if eos.Error != nil {
				return res, &sandbox.ProviderError{Op: "exec", Message: eos.Error.Code + ": " + eos.Error.Message}
			}
			res.Stdout, res.Stderr = stdout.String(), stderr.String()
			return res, nil
		}
		var msg startResponse
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		ev := msg.Event
		switch {
		case ev.Start != nil:
			res.PID = int(ev.Start.PID)
			if spec.Background {
				// The wrapper shell started and backgrounds the command; read to its end so its
				// exit code (0 = nohup accepted) is known, but never wait for the command.
				continue
			}
		case ev.Data != nil:
			if ev.Data.Stdout != "" {
				b, _ := base64.StdEncoding.DecodeString(ev.Data.Stdout)
				stdout.Write(b)
			}
			if ev.Data.Stderr != "" {
				b, _ := base64.StdEncoding.DecodeString(ev.Data.Stderr)
				stderr.Write(b)
			}
		case ev.End != nil:
			res.ExitCode = ev.End.ExitCode
			res.Stdout, res.Stderr = stdout.String(), stderr.String()
			if ev.End.Error != "" && res.ExitCode == 0 {
				res.ExitCode = -1
				res.Stderr += ev.End.Error
			}
			return res, nil
		}
	}
}

// capBuffer keeps the last maxCapture bytes.
type capBuffer struct{ b []byte }

func (c *capBuffer) Write(p []byte) {
	c.b = append(c.b, p...)
	c.b = textcut.End(c.b, maxCapture)
}
func (c *capBuffer) String() string { return string(c.b) }

// shellJoin quotes args for /bin/bash -c.
func shellJoin(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r == '-' || r == '_' || r == '.' || r == '/' || r == ':' || r == '=' || r == ',' || r == '@' ||
				(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
		}) < 0 {
			q[i] = a
			continue
		}
		q[i] = "'" + strings.ReplaceAll(a, "'", `'"'"'`) + "'"
	}
	return strings.Join(q, " ")
}

// pollAfter is how long Exec callers wait between envd readiness probes (create → envd up).
const pollAfter = 500 * time.Millisecond

// WriteFile implements sandbox.FileWriter: envd POST /files?path=&username= with the raw body
// (parent directories are created; an existing file is replaced).
func (d *Driver) WriteFile(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, path string, data []byte, user string) error {
	if user == "" {
		user = "user"
	}
	q := url.Values{"path": {path}, "username": {user}}
	req, err := d.envdRequest(ctx, meta, c, http.MethodPost, "/files?"+q.Encode(), data, user)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := d.client.Do(req)
	if err != nil {
		return &sandbox.ProviderError{Op: "write file", Message: transportMessage(err), Kind: sandbox.ErrRetryable}
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &sandbox.ProviderError{Op: "write file", Status: resp.StatusCode, Message: strings.TrimSpace(string(raw)),
			ProviderRequestID: providerRequestID(resp.Header, meta.RequestID), Kind: kindFor(resp.StatusCode)}
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// ---------------------------------------------------------------------------
// envd PTY (TON-224): process.Process/{Start,Connect,SendInput,Update,SendSignal}
// ---------------------------------------------------------------------------

func clampPTYSize(cols, rows uint32) (uint32, uint32) {
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	if cols < 1 {
		cols = 1
	} else if cols > 500 {
		cols = 500
	}
	if rows < 1 {
		rows = 1
	} else if rows > 200 {
		rows = 200
	}
	return cols, rows
}

func connectErrKind(code string, status int) error {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "not_found":
		return sandbox.ErrNotFound
	case "unimplemented":
		return sandbox.ErrUnsupported
	case "unauthenticated", "permission_denied":
		return sandbox.ErrAuth
	case "unavailable", "resource_exhausted", "deadline_exceeded":
		return sandbox.ErrRetryable
	}
	return kindFor(status)
}

func (d *Driver) envdUnary(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, op, path string, reqBody any, user string) error {
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}
	req, err := d.envdRequest(ctx, meta, c, http.MethodPost, path, raw, user)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", connectJSONContentType)
	req.Header.Set("Connect-Protocol-Version", "1")
	resp, err := d.client.Do(req)
	if err != nil {
		return &sandbox.ProviderError{Op: op, Message: transportMessage(err), Kind: sandbox.ErrRetryable}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	var ce connectError
	_ = json.Unmarshal(body, &ce)
	msg := strings.TrimSpace(ce.Message)
	if msg == "" {
		msg = textcut.Start(strings.TrimSpace(string(body)), 200)
	}
	if ce.Code != "" && msg != "" {
		msg = ce.Code + ": " + msg
	} else if ce.Code != "" {
		msg = ce.Code
	}
	return &sandbox.ProviderError{
		Op:                op,
		Status:            resp.StatusCode,
		Message:           msg,
		ProviderRequestID: providerRequestID(resp.Header, meta.RequestID),
		Kind:              connectErrKind(ce.Code, resp.StatusCode),
	}
}

type ptySession struct {
	d    *Driver
	meta sandbox.CallMeta
	conn sandbox.Conn
	user string
	tag  string

	pid    atomic.Uint32
	events chan sandbox.PTYEvent

	cancel context.CancelFunc
	body   io.ReadCloser

	writeMu sync.Mutex

	errMu   sync.Mutex
	readErr error

	closeOnce sync.Once
}

func (p *ptySession) PID() uint32                    { return p.pid.Load() }
func (p *ptySession) Events() <-chan sandbox.PTYEvent { return p.events }

func (p *ptySession) Err() error {
	p.errMu.Lock()
	defer p.errMu.Unlock()
	return p.readErr
}

func (p *ptySession) setErr(err error) {
	if err == nil {
		return
	}
	p.errMu.Lock()
	if p.readErr == nil {
		p.readErr = err
	}
	p.errMu.Unlock()
}

func (p *ptySession) selector() processSelector {
	if pid := p.pid.Load(); pid != 0 {
		return processSelector{PID: pid}
	}
	return processSelector{Tag: p.tag}
}

// Write sends raw terminal bytes to envd via unary SendInput calls, serialized and chunked so
// fast typing or large pastes never reorder or exceed frame limits.
func (p *ptySession) Write(ctx context.Context, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	sel := p.selector()
	if sel.PID == 0 && sel.Tag == "" {
		return errors.New("pty write: process has no pid or tag")
	}
	for len(data) > 0 {
		chunk := data
		if len(chunk) > maxPTYInputChunk {
			chunk = data[:maxPTYInputChunk]
		}
		data = data[len(chunk):]
		req := sendInputRequest{
			Process: sel,
			Input:   processInput{PTY: base64.StdEncoding.EncodeToString(chunk)},
		}
		if err := p.d.envdUnary(ctx, p.meta, p.conn, "pty input", "/process.Process/SendInput", req, p.user); err != nil {
			return err
		}
	}
	return nil
}

// Resize updates the PTY size via process.Process/Update.
func (p *ptySession) Resize(ctx context.Context, cols, rows uint32) error {
	cols, rows = clampPTYSize(cols, rows)
	sel := p.selector()
	if sel.PID == 0 && sel.Tag == "" {
		return errors.New("pty resize: process has no pid or tag")
	}
	req := updateRequest{
		Process: sel,
		PTY:     &ptySpec{Size: ptySize{Cols: cols, Rows: rows}},
	}
	return p.d.envdUnary(ctx, p.meta, p.conn, "pty resize", "/process.Process/Update", req, p.user)
}

// Signal delivers SIGTERM or SIGKILL to the PTY process via process.Process/SendSignal.
func (p *ptySession) Signal(ctx context.Context, sig string) error {
	sel := p.selector()
	if sel.PID == 0 && sel.Tag == "" {
		return errors.New("pty signal: process has no pid or tag")
	}
	wire := "SIGNAL_SIGTERM"
	switch strings.ToUpper(strings.TrimSpace(sig)) {
	case "SIGKILL", "KILL", "9", "SIGNAL_SIGKILL":
		wire = "SIGNAL_SIGKILL"
	case "SIGTERM", "TERM", "15", "SIGNAL_SIGTERM", "":
		wire = "SIGNAL_SIGTERM"
	default:
		return fmt.Errorf("pty signal: unsupported signal %q", sig)
	}
	req := sendSignalRequest{Process: sel, Signal: wire}
	return p.d.envdUnary(ctx, p.meta, p.conn, "pty signal", "/process.Process/SendSignal", req, p.user)
}

func (p *ptySession) Close() error {
	var err error
	p.closeOnce.Do(func() {
		if p.cancel != nil {
			p.cancel()
		}
		if p.body != nil {
			err = p.body.Close()
		}
	})
	return err
}

func (d *Driver) openPTYStream(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, op, path string, reqPayload any, user string, initialPID uint32, tag string) (*ptySession, error) {
	body, err := envelope(reqPayload)
	if err != nil {
		return nil, err
	}
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	req, err := d.envdRequest(streamCtx, meta, c, http.MethodPost, path, body, user)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Content-Type", connectContentType)
	req.Header.Set("Connect-Protocol-Version", "1")

	// Bound the initial HTTP dial + response headers + first PTY envelope by both caller's ctx
	// and PTYStartupTimeout without cancelling the live stream once startup completes.
	initTimeout := PTYStartupTimeout
	if initTimeout <= 0 {
		initTimeout = 15 * time.Second
	}
	initCtx, initCancel := context.WithTimeout(ctx, initTimeout)
	var (
		initMu       sync.Mutex
		initDone     bool
		initTimedOut bool
		initBody     io.Closer
	)
	stopWatch := context.AfterFunc(initCtx, func() {
		initMu.Lock()
		if !initDone {
			initTimedOut = true
			cancel()
			if initBody != nil {
				_ = initBody.Close()
			}
		}
		initMu.Unlock()
	})
	finishInit := func() bool {
		initMu.Lock()
		timedOut := initTimedOut
		initDone = true
		initMu.Unlock()
		stopWatch()
		initCancel()
		return !timedOut
	}
	startupErr := func(fallback error) error {
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w", op, ctx.Err())
		}
		if initCtx.Err() != nil {
			return fmt.Errorf("%s: %w", op, initCtx.Err())
		}
		return fallback
	}

	resp, err := d.client.Do(req)
	if err != nil {
		finishInit()
		cancel()
		if ctx.Err() != nil || initCtx.Err() != nil {
			return nil, startupErr(err)
		}
		return nil, &sandbox.ProviderError{Op: op, Message: transportMessage(err), Kind: sandbox.ErrRetryable}
	}
	initMu.Lock()
	if initTimedOut {
		initMu.Unlock()
		_ = resp.Body.Close()
		finishInit()
		cancel()
		return nil, startupErr(context.DeadlineExceeded)
	}
	initBody = resp.Body
	initMu.Unlock()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		finishInit()
		cancel()
		if ctx.Err() != nil || initCtx.Err() != nil {
			return nil, startupErr(context.DeadlineExceeded)
		}
		return nil, &sandbox.ProviderError{
			Op:                op,
			Status:            resp.StatusCode,
			Message:           strings.TrimSpace(string(raw)),
			ProviderRequestID: providerRequestID(resp.Header, meta.RequestID),
			Kind:              kindFor(resp.StatusCode),
		}
	}

	br := bufio.NewReader(resp.Body)
	sess := &ptySession{
		d:      d,
		meta:   meta,
		conn:   c,
		user:   user,
		tag:    tag,
		events: make(chan sandbox.PTYEvent, 64),
		cancel: cancel,
		body:   resp.Body,
	}
	if initialPID != 0 {
		sess.pid.Store(initialPID)
	}

	// Read initial envelopes until we either see StartEvent (or Data/Keepalive) or an early
	// EndStream error (e.g. Connect on a gone PID returns HTTP 200 + EndStream{not_found}).
	var initialEvents []sandbox.PTYEvent
	streamEnded := false
	for {
		flags, payload, rerr := readEnvelope(br)
		if rerr != nil {
			_ = resp.Body.Close()
			finishInit()
			cancel()
			return nil, startupErr(fmt.Errorf("%s: %w", op, rerr))
		}
		if flags&envelopeEndStream != 0 {
			var eos endOfStream
			_ = json.Unmarshal(payload, &eos)
			if eos.Error != nil {
				_ = resp.Body.Close()
				finishInit()
				cancel()
				return nil, &sandbox.ProviderError{
					Op:      op,
					Message: eos.Error.Code + ": " + eos.Error.Message,
					Kind:    connectErrKind(eos.Error.Code, http.StatusOK),
				}
			}
			streamEnded = true
			break
		}
		var msg startResponse
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		ev := msg.Event
		if ev.Start != nil {
			if ev.Start.PID != 0 {
				sess.pid.Store(ev.Start.PID)
			}
			break
		}
		if ev.Keepalive != nil {
			// Some envd Connect versions emit keepalive right after attaching.
			if sess.pid.Load() != 0 || tag != "" {
				break
			}
			continue
		}
		if pe, ok := decodePTYEvent(ev, sess.pid.Load()); ok {
			initialEvents = append(initialEvents, pe)
			if pe.Exited {
				streamEnded = true
				break
			}
			if sess.pid.Load() != 0 || tag != "" {
				break
			}
		}
	}
	if !finishInit() {
		_ = resp.Body.Close()
		cancel()
		return nil, startupErr(context.DeadlineExceeded)
	}

	// Pump remaining events until stream closes or Close() is called.
	go func() {
		defer close(sess.events)
		defer cancel()
		defer func() { _ = resp.Body.Close() }()
		for _, ie := range initialEvents {
			select {
			case sess.events <- ie:
			case <-streamCtx.Done():
				return
			}
		}
		if streamEnded {
			return
		}
		for {
			flags, payload, rerr := readEnvelope(br)
			if rerr != nil {
				if streamCtx.Err() == nil && !errors.Is(rerr, io.EOF) {
					sess.setErr(rerr)
				}
				return
			}
			if flags&envelopeEndStream != 0 {
				var eos endOfStream
				_ = json.Unmarshal(payload, &eos)
				if eos.Error != nil {
					sess.setErr(&sandbox.ProviderError{
						Op:      op,
						Message: eos.Error.Code + ": " + eos.Error.Message,
						Kind:    connectErrKind(eos.Error.Code, http.StatusOK),
					})
				}
				return
			}
			var msg startResponse
			if json.Unmarshal(payload, &msg) != nil {
				continue
			}
			ev := msg.Event
			if ev.Start != nil && ev.Start.PID != 0 {
				sess.pid.Store(ev.Start.PID)
				continue
			}
			if pe, ok := decodePTYEvent(ev, sess.pid.Load()); ok {
				select {
				case sess.events <- pe:
				case <-streamCtx.Done():
					return
				}
				if pe.Exited {
					return
				}
			}
		}
	}()
	return sess, nil
}

func decodePTYEvent(ev processEvent, pid uint32) (sandbox.PTYEvent, bool) {
	switch {
	case ev.Data != nil:
		var raw []byte
		switch {
		case ev.Data.PTY != "":
			raw, _ = base64.StdEncoding.DecodeString(ev.Data.PTY)
		case ev.Data.Stdout != "":
			raw, _ = base64.StdEncoding.DecodeString(ev.Data.Stdout)
		case ev.Data.Stderr != "":
			raw, _ = base64.StdEncoding.DecodeString(ev.Data.Stderr)
		}
		if len(raw) == 0 {
			return sandbox.PTYEvent{}, false
		}
		return sandbox.PTYEvent{PID: pid, Data: raw}, true
	case ev.End != nil:
		return sandbox.PTYEvent{
			PID:      pid,
			Exited:   true,
			ExitCode: ev.End.ExitCode,
			Status:   ev.End.Status,
			Error:    ev.End.Error,
		}, true
	}
	return sandbox.PTYEvent{}, false
}

// StartPTY implements sandbox.PTYRunner: starts an interactive PTY process via envd
// process.Process/Start with pty size.
func (d *Driver) StartPTY(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.PTYSpec) (sandbox.PTYSession, error) {
	cmd := spec.Cmd
	if len(cmd) == 0 {
		cmd = []string{"/bin/bash", "-l"}
	}
	cwd := strings.TrimSpace(spec.Cwd)
	if cwd == "" {
		cwd = "/workspace"
	}
	user := strings.TrimSpace(spec.User)
	if user == "" {
		user = "user"
	}
	cols, rows := clampPTYSize(spec.Cols, spec.Rows)
	envs := make(map[string]string, len(spec.Env)+2)
	envs["TERM"] = "xterm-256color"
	envs["COLORTERM"] = "truecolor"
	for k, v := range spec.Env {
		envs[k] = v
	}
	req := startRequest{
		Process: processConfig{
			Cmd:  cmd[0],
			Args: cmd[1:],
			Envs: envs,
			Cwd:  cwd,
		},
		PTY: &ptySpec{Size: ptySize{Cols: cols, Rows: rows}},
		Tag: spec.Tag,
	}
	sess, err := d.openPTYStream(ctx, meta, c, "start pty", "/process.Process/Start", req, user, 0, spec.Tag)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

// ConnectPTY implements sandbox.PTYRunner: attaches to an existing PTY process via envd
// process.Process/Connect.
func (d *Driver) ConnectPTY(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, pid uint32, tag string) (sandbox.PTYSession, error) {
	if pid == 0 && strings.TrimSpace(tag) == "" {
		return nil, errors.New("connect pty: pid or tag is required")
	}
	req := connectRequest{Process: processSelector{PID: pid, Tag: strings.TrimSpace(tag)}}
	sess, err := d.openPTYStream(ctx, meta, c, "connect pty", "/process.Process/Connect", req, "user", pid, strings.TrimSpace(tag))
	if err != nil {
		return nil, err
	}
	return sess, nil
}
