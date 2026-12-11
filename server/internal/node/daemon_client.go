package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// DaemonConfig configures a ton618-daemon edge node connecting to ton618-server.
type DaemonConfig struct {
	ServerWSURL     string
	NodeID          string
	WorkspaceID     string
	Name            string
	SSHControlDir   string
	WorktreeRoot    string
	HomeDirOverride string // optional, primarily for deterministic testing
	Logger          *log.Logger
}

// DaemonClient connects an edge host to ton618-server over `/ws/nodes`,
// serving host targets, local Magpie discovery, local CLIs, and ~/.ssh/config.
type DaemonClient struct {
	cfg         DaemonConfig
	factory     *target.Factory
	httpClient  *http.Client
	proxyClient *http.Client
}

// NewDaemonClient constructs a DaemonClient with safe defaults.
func NewDaemonClient(cfg DaemonConfig) *DaemonClient {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = hostname
	}
	if strings.TrimSpace(cfg.NodeID) == "" {
		cfg.NodeID = "daemon-" + sanitizeNodeID(hostname)
	}
	if strings.TrimSpace(cfg.WorkspaceID) == "" {
		cfg.WorkspaceID = "default"
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stderr, "[ton618-daemon] ", log.LstdFlags)
	}
	return &DaemonClient{
		cfg:     cfg,
		factory: target.NewFactory(cfg.SSHControlDir, cfg.WorktreeRoot),
		httpClient: &http.Client{
			Timeout: 8 * time.Second,
		},
		proxyClient: &http.Client{
			Timeout: 5 * time.Minute,
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout:   8 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: 120 * time.Second,
			},
		},
	}
}

// RunWithReconnect connects to the server and automatically reconnects with exponential backoff until ctx is cancelled.
func (c *DaemonClient) RunWithReconnect(ctx context.Context) error {
	backoff := time.Second
	const maxBackoff = 30 * time.Second

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		start := time.Now()
		err := c.RunOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(start) > 10*time.Second {
			backoff = time.Second
		}
		c.cfg.Logger.Printf("disconnected from %s (%v); reconnecting in %s", c.cfg.ServerWSURL, err, backoff)

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// RunOnce establishes a single session with ton618-server and processes frames until disconnect or ctx cancel.
func (c *DaemonClient) RunOnce(ctx context.Context) error {
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
	}
	conn, _, err := dialer.DialContext(ctx, c.cfg.ServerWSURL, nil)
	if err != nil {
		return fmt.Errorf("dial %s: %w", c.cfg.ServerWSURL, err)
	}
	defer conn.Close()

	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = c.cfg.Name
	}

	regID := uuid.NewString()
	regFrame, err := marshalFrame(regID, FrameNodeRegister, RegisterPayload{
		NodeID:       c.cfg.NodeID,
		WorkspaceID:  c.cfg.WorkspaceID,
		Name:         c.cfg.Name,
		Hostname:     hostname,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Capabilities: []string{"local", "ssh", "docker", "magpie", "worktrees"},
	}, "")
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	if err := conn.WriteJSON(regFrame); err != nil {
		return fmt.Errorf("send node.register: %w", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	var ack Frame
	if err := conn.ReadJSON(&ack); err != nil {
		return fmt.Errorf("read node.registered: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	if ack.Type != FrameNodeRegistered {
		return fmt.Errorf("registration rejected: type=%s err=%s", ack.Type, ack.Error)
	}

	c.cfg.Logger.Printf("connected as node %q (%s) to %s", c.cfg.NodeID, c.cfg.Name, c.cfg.ServerWSURL)

	sessionCtx, sessionCancel := context.WithCancel(ctx)
	defer sessionCancel()

	sess := &daemonSession{
		client:  c,
		conn:    conn,
		ctx:     sessionCtx,
		streams: make(map[string]*target.StreamProcess),
	}

	go func() {
		<-sessionCtx.Done()
		_ = conn.Close()
	}()

	defer sess.cancelAllStreams()

	for {
		var f Frame
		if err := conn.ReadJSON(&f); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		sess.dispatch(f)
	}
}

type daemonSession struct {
	client  *DaemonClient
	conn    *websocket.Conn
	ctx     context.Context
	writeMu sync.Mutex

	streamMu sync.Mutex
	streams  map[string]*target.StreamProcess
}

func (s *daemonSession) writeFrame(f Frame) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	return s.conn.WriteJSON(f)
}

func (s *daemonSession) sendError(id, msg string) {
	_ = s.writeFrame(Frame{ID: id, Type: FrameError, Error: msg})
}

func (s *daemonSession) cancelAllStreams() {
	s.streamMu.Lock()
	procs := make([]*target.StreamProcess, 0, len(s.streams))
	for id, p := range s.streams {
		procs = append(procs, p)
		delete(s.streams, id)
	}
	s.streamMu.Unlock()

	for _, p := range procs {
		_ = p.Cancel()
	}
}

func (s *daemonSession) dispatch(f Frame) {
	switch f.Type {
	case FramePing:
		_ = s.writeFrame(Frame{ID: f.ID, Type: FramePong})

	case FrameExecOnce:
		go s.handleExecOnce(f)

	case FrameExecStreamStart:
		go s.handleExecStreamStart(f)

	case FrameExecStreamStdin:
		s.handleExecStreamStdin(f)

	case FrameExecStreamCancel:
		s.handleExecStreamCancel(f)

	case FrameReadFile:
		go s.handleReadFile(f)

	case FrameHTTPGetLocal:
		go s.handleHTTPGetLocal(f)

	case FrameHTTPProxy:
		go s.handleHTTPProxy(f)

	case FrameDiscoverSSH:
		go s.handleDiscoverSSH(f)

	case FrameDiscoverDocker:
		go s.handleDiscoverDocker(f)
	}
}

func (s *daemonSession) handleExecOnce(f Frame) {
	var req ExecOncePayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid exec_once payload: "+err.Error())
		return
	}
	tgt, err := s.client.factory.Build(req.Target)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	res, err := tgt.ExecOnce(s.ctx, req.Request)
	if err != nil && res == nil {
		s.sendError(f.ID, err.Error())
		return
	}
	out := ExecOnceResultPayload{}
	if res != nil {
		out.Result = *res
	}
	resp, _ := marshalFrame(f.ID, FrameExecOnceResult, out, "")
	_ = s.writeFrame(resp)
}

func (s *daemonSession) handleExecStreamStart(f Frame) {
	var req ExecStreamStartPayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid exec_stream.start payload: "+err.Error())
		return
	}
	tgt, err := s.client.factory.Build(req.Target)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}

	proc, err := tgt.ExecStream(s.ctx, req.Request)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}

	s.streamMu.Lock()
	s.streams[f.ID] = proc
	s.streamMu.Unlock()

	_ = s.writeFrame(Frame{ID: f.ID, Type: FrameExecStreamStarted})

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)

	forward := func(r io.ReadCloser, frameType string) {
		defer pipeWG.Done()
		defer r.Close()
		buf := make([]byte, 16*1024)
		for {
			n, readErr := r.Read(buf)
			if n > 0 {
				chunk := append([]byte(nil), buf[:n]...)
				fr, _ := marshalFrame(f.ID, frameType, StreamChunkPayload{Data: chunk}, "")
				if writeErr := s.writeFrame(fr); writeErr != nil {
					return
				}
			}
			if readErr != nil {
				eofFrame, _ := marshalFrame(f.ID, frameType, StreamChunkPayload{EOF: true}, "")
				_ = s.writeFrame(eofFrame)
				return
			}
		}
	}

	go forward(proc.Stdout, FrameExecStreamStdout)
	go forward(proc.Stderr, FrameExecStreamStderr)

	waitErr := proc.Wait()
	// Ensure all buffered stdout/stderr chunks are flushed before emitting exit.
	pipeWG.Wait()

	s.streamMu.Lock()
	delete(s.streams, f.ID)
	s.streamMu.Unlock()

	exitPayload := StreamExitPayload{}
	if waitErr != nil {
		exitPayload.ExitCode = 1
		exitPayload.Error = waitErr.Error()
	}
	exitFrame, _ := marshalFrame(f.ID, FrameExecStreamExit, exitPayload, "")
	_ = s.writeFrame(exitFrame)
}

func (s *daemonSession) handleExecStreamStdin(f Frame) {
	var chunk StreamChunkPayload
	if err := json.Unmarshal(f.Payload, &chunk); err != nil {
		return
	}
	s.streamMu.Lock()
	proc := s.streams[f.ID]
	s.streamMu.Unlock()
	if proc == nil || proc.Stdin == nil {
		return
	}
	if len(chunk.Data) > 0 {
		_, _ = proc.Stdin.Write(chunk.Data)
	}
	if chunk.EOF {
		_ = proc.Stdin.Close()
	}
}

func (s *daemonSession) handleExecStreamCancel(f Frame) {
	s.streamMu.Lock()
	proc := s.streams[f.ID]
	s.streamMu.Unlock()
	if proc != nil {
		go func() { _ = proc.Cancel() }()
	}
}

func (s *daemonSession) handleReadFile(f Frame) {
	var req ReadFilePayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid read_file payload: "+err.Error())
		return
	}

	var (
		safePath string
		err      error
	)
	if s.client.cfg.HomeDirOverride != "" {
		safePath, err = ValidateAllowlistedReadPathForHome(s.client.cfg.HomeDirOverride, req.Path)
	} else {
		safePath, err = ValidateAllowlistedReadPath(req.Path)
	}
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}

	fp, err := os.Open(safePath)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	defer fp.Close()

	data, err := io.ReadAll(io.LimitReader(fp, MaxReadFileBytes+1))
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	if len(data) > MaxReadFileBytes {
		s.sendError(f.ID, fmt.Sprintf("file exceeds %d byte limit", MaxReadFileBytes))
		return
	}

	resp, _ := marshalFrame(f.ID, FrameReadFileResult, ReadFileResultPayload{Data: data}, "")
	_ = s.writeFrame(resp)
}

func (s *daemonSession) handleHTTPGetLocal(f Frame) {
	var req HTTPGetLocalPayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid http_get_local payload: "+err.Error())
		return
	}
	if err := ValidateLocalHTTPURL(req.URL, false); err != nil {
		s.sendError(f.ID, err.Error())
		return
	}

	httpReq, err := http.NewRequestWithContext(s.ctx, http.MethodGet, req.URL, nil)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	resp, err := s.client.httpClient.Do(httpReq)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxHTTPBodyBytes+1))
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	if len(body) > MaxHTTPBodyBytes {
		s.sendError(f.ID, errors.New("response body exceeds limit").Error())
		return
	}

	out, _ := marshalFrame(f.ID, FrameHTTPGetLocalResult, HTTPGetLocalResultPayload{
		StatusCode: resp.StatusCode,
		Body:       body,
	}, "")
	_ = s.writeFrame(out)
}

func (s *daemonSession) handleHTTPProxy(f Frame) {
	var req ProxyHTTPRequest
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid http_proxy payload: "+err.Error())
		return
	}
	if err := ValidateLocalHTTPURL(req.URL, false); err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyReader io.Reader
	if len(req.Body) > 0 {
		bodyReader = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(s.ctx, method, req.URL, bodyReader)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	for k, v := range req.Headers {
		if isHopByHopHeader(k) {
			continue
		}
		httpReq.Header.Set(k, v)
	}

	resp, err := s.client.proxyClient.Do(httpReq)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxProxyBodyBytes+1))
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	if len(body) > MaxProxyBodyBytes {
		s.sendError(f.ID, errors.New("proxy response body exceeds limit").Error())
		return
	}

	outHeaders := make(map[string]string, len(resp.Header))
	for k, vals := range resp.Header {
		if isHopByHopHeader(k) || len(vals) == 0 {
			continue
		}
		outHeaders[k] = strings.Join(vals, ", ")
	}

	out, _ := marshalFrame(f.ID, FrameHTTPProxyResult, ProxyHTTPResponse{
		StatusCode: resp.StatusCode,
		Headers:    outHeaders,
		Body:       body,
	}, "")
	_ = s.writeFrame(out)
}

func (s *daemonSession) handleDiscoverSSH(f Frame) {
	hosts, err := target.ParseSSHConfig(s.ctx, "~/.ssh/config")
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	out, _ := marshalFrame(f.ID, FrameDiscoverSSHResult, DiscoverSSHResultPayload{Hosts: hosts}, "")
	_ = s.writeFrame(out)
}

func (s *daemonSession) handleDiscoverDocker(f Frame) {
	containers, err := target.DiscoverContainers(s.ctx)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	out, _ := marshalFrame(f.ID, FrameDiscoverDockerResult, DiscoverDockerResultPayload{Containers: containers}, "")
	_ = s.writeFrame(out)
}

func sanitizeNodeID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "host"
	}
	return res
}
