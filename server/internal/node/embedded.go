package node

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// EmbeddedLocalNode implements NodeRuntime directly in-process for single-binary native mode.
type EmbeddedLocalNode struct {
	info            protocol.NodeInfo
	factory         *target.Factory
	httpClient      *http.Client
	proxyClient     *http.Client
	homeDirOverride string
	allowDockerHost bool
	cloudSync       cloudsync.Endpoint
	ptys            embeddedPTYTracker
}

// NewEmbeddedLocalNode constructs an EmbeddedLocalNode backed by the local host OS.
func NewEmbeddedLocalNode(nodeID, workspaceID, sshControlDir, worktreeRoot string) *EmbeddedLocalNode {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	caps := []string{"local", "ssh", "docker", "magpie", "worktrees"}
	if ptySupportedOnOS() {
		caps = append(caps, CapabilityPTY)
	}
	return &EmbeddedLocalNode{
		info: protocol.NodeInfo{
			ID:           nodeID,
			WorkspaceID:  workspaceID,
			Name:         "Local Machine",
			Hostname:     hostname,
			OS:           runtime.GOOS,
			Arch:         runtime.GOARCH,
			Embedded:     true,
			Status:       protocol.NodeStatusOnline,
			Capabilities: caps,
			LastSeenAt:   nowStr,
			CreatedAt:    nowStr,
		},
		factory: target.NewFactory(sshControlDir, worktreeRoot),
		httpClient: &http.Client{
			Timeout: 8 * time.Second,
		},
		proxyClient: &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout:   8 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: 120 * time.Second,
			},
		},
		allowDockerHost: true,
	}
}

// SetHomeDirOverride configures a custom home directory (primarily for deterministic testing).
func (e *EmbeddedLocalNode) SetHomeDirOverride(homeDir string) {
	e.homeDirOverride = homeDir
}

func (e *EmbeddedLocalNode) Info() protocol.NodeInfo {
	info := e.info
	info.LastSeenAt = time.Now().UTC().Format(time.RFC3339Nano)
	return info
}

func (e *EmbeddedLocalNode) Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return e.factory.Build(cfg)
}

// CloudSync handles TON-213 device-side folder/git handoff locally (never in sandbox mode).
func (e *EmbeddedLocalNode) CloudSync(ctx context.Context, req cloudsync.Request) (cloudsync.Response, error) {
	return e.cloudSync.Handle(ctx, req, false)
}

// SupportsPTY reports whether this embedded local node supports interactive PTY shell sessions.
func (e *EmbeddedLocalNode) SupportsPTY() bool {
	return ptySupportedOnOS() && HasCapability(e.info, CapabilityPTY)
}

// StartPTY opens a local interactive PTY shell on the host OS (TON-246), enforcing the same
// per-node session cap as remote daemons and registering it for shutdown/drain cleanup.
func (e *EmbeddedLocalNode) StartPTY(ctx context.Context, spec PTYSpec) (PTYSession, error) {
	if !e.SupportsPTY() {
		return nil, ErrPTYUnsupported
	}
	return e.ptys.start(ctx, spec, e.homeDirOverride)
}

// SetMaxPTYSessions overrides the per-node PTY session cap (default MaxDaemonPTYSessions; tests).
func (e *EmbeddedLocalNode) SetMaxPTYSessions(n int) { e.ptys.setMax(n) }

// ActivePTYSessions returns the number of live interactive PTY sessions on this embedded node.
func (e *EmbeddedLocalNode) ActivePTYSessions() int { return e.ptys.activeCount() }

// ClosePTYs terminates all live local PTY sessions and blocks new ones during drain/shutdown.
func (e *EmbeddedLocalNode) ClosePTYs() { e.ptys.closeAll(true) }

func (e *EmbeddedLocalNode) ReadFile(ctx context.Context, rawPath string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var (
		safePath string
		err      error
	)
	if e.homeDirOverride != "" {
		safePath, err = ValidateAllowlistedReadPathForHome(e.homeDirOverride, rawPath)
	} else {
		safePath, err = ValidateAllowlistedReadPath(rawPath)
	}
	if err != nil {
		return nil, err
	}

	f, err := os.Open(safePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, MaxReadFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxReadFileBytes {
		return nil, fmt.Errorf("file %q exceeds %d byte limit", rawPath, MaxReadFileBytes)
	}
	return data, nil
}

func (e *EmbeddedLocalNode) HTTPGetLocal(ctx context.Context, rawURL string) ([]byte, int, error) {
	if err := ValidateLocalHTTPURL(rawURL, e.allowDockerHost); err != nil {
		return nil, 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build http request: %w", err)
	}

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxHTTPBodyBytes+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if len(body) > MaxHTTPBodyBytes {
		return nil, resp.StatusCode, fmt.Errorf("response from %s exceeds %d byte limit", rawURL, MaxHTTPBodyBytes)
	}
	return body, resp.StatusCode, nil
}

func (e *EmbeddedLocalNode) ProxyHTTP(ctx context.Context, req ProxyHTTPRequest) (*ProxyHTTPResponse, error) {
	if err := ValidateLocalHTTPURL(req.URL, e.allowDockerHost); err != nil {
		return nil, err
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyReader io.Reader
	if len(req.Body) > 0 {
		bodyReader = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, req.URL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build proxy http request: %w", err)
	}
	for k, v := range req.Headers {
		if isHopByHopHeader(k) {
			continue
		}
		httpReq.Header.Set(k, v)
	}

	resp, err := e.proxyClient.Do(httpReq)
	if err != nil {
		return nil, err
	}

	outHeaders := make(map[string]string, len(resp.Header))
	for k, vals := range resp.Header {
		if isHopByHopHeader(k) || len(vals) == 0 {
			continue
		}
		outHeaders[k] = strings.Join(vals, ", ")
	}

	// Preserve direct SSE streaming pass-through for text/event-stream responses on EmbeddedLocalNode.
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		return &ProxyHTTPResponse{
			StatusCode: resp.StatusCode,
			Headers:    outHeaders,
			Stream:     resp.Body,
		}, nil
	}

	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxProxyBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > MaxProxyBodyBytes {
		return nil, fmt.Errorf("proxy response from %s exceeds %d byte limit", req.URL, MaxProxyBodyBytes)
	}
	return &ProxyHTTPResponse{
		StatusCode: resp.StatusCode,
		Headers:    outHeaders,
		Body:       body,
	}, nil
}

func (e *EmbeddedLocalNode) DiscoverDocker(ctx context.Context) ([]protocol.DockerContainerInfo, error) {
	return target.DiscoverContainers(ctx)
}
