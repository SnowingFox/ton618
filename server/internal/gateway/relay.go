package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

const (
	defaultMagpieFallbackURL = "http://127.0.0.1:3425"
	magpieGatewayConfigPath  = "~/.config/magpie/gateway.json"
	nodeProbeCacheTTL        = 5 * time.Second
)

// NodeOwnerInfo describes ownership and access metadata for a node, used to enforce strict
// owner-only isolation for personal Magpie relays.
type NodeOwnerInfo struct {
	WorkspaceID string
	OwnerUserID string
	Access      string
	Embedded    bool
}

// Config configures the local/daemon Magpie Gateway Relay.
type Config struct {
	NodeHub         *node.NodeHub
	Aggregator      *provider.Aggregator
	MagpieURL       string
	RelayBaseURL    string
	NodeOwnerLookup func(nodeID string) (NodeOwnerInfo, bool)
	Auth            TokenResolver
	LocalMode       bool
}

type cachedNodeMagpie struct {
	url       string
	reachable bool
	checkedAt time.Time
	// on is the connection the check ran on: a result from before a reconnect is not reused.
	on node.NodeRuntime
}

// Relay forwards `/gateway/v1/*` model API requests through an online NodeRuntime
// (EmbeddedLocalNode or RemoteDaemonNode) to the user's local Magpie gateway without
// ever hosting credentials on ton618-server.
type Relay struct {
	nodeHub           *node.NodeHub
	aggregator        *provider.Aggregator
	magpieURLOverride string
	relayBaseURL      string
	nodeOwners        func(nodeID string) (NodeOwnerInfo, bool)
	auth              TokenResolver
	localMode         bool

	mu    sync.RWMutex
	cache map[string]cachedNodeMagpie
}

// NewRelay constructs a Gateway Relay backed by nodeHub and an optional provider aggregator.
func NewRelay(cfg Config) *Relay {
	base := strings.TrimRight(strings.TrimSpace(cfg.RelayBaseURL), "/")
	if base == "" {
		base = "http://127.0.0.1:8618/gateway"
	}
	return &Relay{
		nodeHub:           cfg.NodeHub,
		aggregator:        cfg.Aggregator,
		magpieURLOverride: magpieBase(cfg.MagpieURL),
		relayBaseURL:      base,
		nodeOwners:        cfg.NodeOwnerLookup,
		auth:              cfg.Auth,
		localMode:         cfg.LocalMode,
		cache:             make(map[string]cachedNodeMagpie),
	}
}

// RelayBaseURL returns the configured relay base URL (e.g. http://127.0.0.1:8618/gateway).
func (r *Relay) RelayBaseURL() string {
	return r.relayBaseURL
}

// RelayURLForTarget returns a reachable relay base URL suitable for the given ExecutionTarget kind.
// Returns "" for LocalTarget (which talks to local Magpie directly) or when the relay is offline.
func (r *Relay) RelayURLForTarget(ctx context.Context, kind protocol.TargetKind) string {
	if kind == protocol.TargetKindLocal {
		return ""
	}
	st := r.Status(ctx)
	if !st.DaemonOnline || !st.MagpieReachable {
		return ""
	}
	base := r.relayBaseURL
	if kind == protocol.TargetKindDocker {
		base = rewriteLoopbackForDocker(base)
	}
	return base
}

func rewriteLoopbackForDocker(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		if port := u.Port(); port != "" {
			u.Host = "host.docker.internal:" + port
		} else {
			u.Host = "host.docker.internal"
		}
		return u.String()
	}
	return raw
}

// Status reports live daemon connectivity and local Magpie reachability (backward-compatible
// unscoped helper for local mode).
func (r *Relay) Status(ctx context.Context) protocol.GatewayRelayStatus {
	return r.StatusFor(ctx, "", "")
}

// StatusFor reports live daemon connectivity and Magpie reachability strictly scoped to the
// given (workspaceID, userID) owner.
func (r *Relay) StatusFor(ctx context.Context, workspaceID, userID string) protocol.GatewayRelayStatus {
	status := protocol.GatewayRelayStatus{
		Mode:              "relay",
		RelayBaseURL:      r.relayBaseURL,
		OfficialAvailable: false,
	}

	rt, magpieURL, reachable := r.resolveNodeFor(ctx, workspaceID, userID, false)
	if rt == nil {
		return status
	}
	info := rt.Info()
	status.DaemonOnline = true
	status.ActiveNodeID = info.ID
	status.ActiveNodeName = info.Name
	status.MagpieURL = magpieURL
	status.MagpieReachable = reachable
	return status
}

// ServeHTTP handles `/gateway/v1/*` relay requests, authenticating callers and enforcing
// strict per-(workspace, user) isolation when not in local mode.
func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	p := auth.FromContext(req.Context())
	if p.Kind == auth.PrincipalAnonymous && r.auth != nil {
		if tok := auth.BearerToken(req); tok != "" {
			resolved, err := r.auth.ResolveToken(req.Context(), tok)
			if err == nil {
				p = resolved
			} else if !r.localMode {
				if errors.Is(err, auth.ErrUnauthorized) {
					writeRelayJSON(w, http.StatusUnauthorized, map[string]any{
						"code":    auth.UnauthorizedCode(err),
						"error":   auth.UnauthorizedCode(err),
						"message": err.Error(),
					})
					return
				}
				writeRelayJSON(w, http.StatusServiceUnavailable, map[string]any{
					"code":    "auth_unavailable",
					"error":   "auth_unavailable",
					"message": "could not verify the token",
				})
				return
			}
		}
	}
	if !r.localMode && (p.Kind == auth.PrincipalAnonymous || strings.TrimSpace(p.WorkspaceID) == "") {
		writeRelayJSON(w, http.StatusUnauthorized, map[string]any{
			"code":    "unauthorized",
			"error":   "unauthorized",
			"message": "authentication required for gateway relay",
		})
		return
	}
	r.ServeHTTPFor(w, req, p.WorkspaceID, p.UserID)
}

// ServeHTTPFor handles `/gateway/v1/*` relay requests strictly scoped to the given
// (workspaceID, userID) owner.
func (r *Relay) ServeHTTPFor(w http.ResponseWriter, req *http.Request, workspaceID, userID string) {
	subpath := req.URL.Path
	if strings.HasPrefix(subpath, "/gateway/") {
		subpath = strings.TrimPrefix(subpath, "/gateway")
	} else if subpath == "/gateway" {
		subpath = "/"
	}

	allowedMethod, ok := allowedGatewayRoute(subpath)
	if !ok {
		writeRelayJSON(w, http.StatusNotFound, map[string]any{
			"error":   "not_found",
			"message": "unsupported gateway endpoint",
		})
		return
	}
	if req.Method != allowedMethod {
		writeRelayJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error":   "method_not_allowed",
			"message": "method not allowed for gateway endpoint",
		})
		return
	}

	rt, magpieURL, reachable := r.resolveNodeFor(req.Context(), workspaceID, userID, false)
	if rt == nil || !reachable || magpieURL == "" {
		writeDaemonOffline(w)
		return
	}

	var bodyBytes []byte
	if req.Body != nil {
		var err error
		bodyBytes, err = io.ReadAll(io.LimitReader(req.Body, node.MaxProxyBodyBytes+1))
		if err != nil {
			writeRelayJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_body",
				"message": err.Error(),
			})
			return
		}
		if len(bodyBytes) > node.MaxProxyBodyBytes {
			writeRelayJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
				"error":   "body_too_large",
				"message": "request body exceeds relay limit",
			})
			return
		}
	}

	fwdHeaders := make(map[string]string, len(req.Header))
	for k, vals := range req.Header {
		if len(vals) == 0 || isHopByHop(k) {
			continue
		}
		fwdHeaders[k] = strings.Join(vals, ", ")
	}

	targetURL := strings.TrimRight(magpieURL, "/") + subpath
	if req.URL.RawQuery != "" {
		targetURL += "?" + req.URL.RawQuery
	}

	proxyResp, err := rt.ProxyHTTP(req.Context(), node.ProxyHTTPRequest{
		Method:  req.Method,
		URL:     targetURL,
		Headers: fwdHeaders,
		Body:    bodyBytes,
	})
	if err != nil {
		// Invalidate cache entry for this node so subsequent status probes re-check cleanly.
		r.invalidateNode(rt.Info().ID)
		writeDaemonOffline(w)
		return
	}

	for k, v := range proxyResp.Headers {
		if isHopByHop(k) {
			continue
		}
		w.Header().Set(k, v)
	}
	statusCode := proxyResp.StatusCode
	if statusCode <= 0 {
		statusCode = http.StatusOK
	}

	if proxyResp.Stream != nil {
		defer proxyResp.Stream.Close()
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(statusCode)
		flusher, canFlush := w.(http.Flusher)
		if canFlush {
			flusher.Flush()
		}
		buf := make([]byte, 4096)
		for {
			n, readErr := proxyResp.Stream.Read(buf)
			if n > 0 {
				if _, writeErr := w.Write(buf[:n]); writeErr != nil {
					return
				}
				if canFlush {
					flusher.Flush()
				}
			}
			if readErr != nil {
				return
			}
		}
	}

	w.WriteHeader(statusCode)
	if len(proxyResp.Body) > 0 {
		_, _ = w.Write(proxyResp.Body)
	}
}

func allowedGatewayRoute(subpath string) (string, bool) {
	switch subpath {
	case "/v1/models":
		return http.MethodGet, true
	case "/v1/messages", "/v1/messages/count_tokens", "/v1/chat/completions", "/v1/responses":
		return http.MethodPost, true
	default:
		return "", false
	}
}

func (r *Relay) nodeEligibleFor(info protocol.NodeInfo, workspaceID, userID string) bool {
	workspaceID = strings.TrimSpace(workspaceID)
	userID = strings.TrimSpace(userID)

	// Unscoped calls are only allowed in local mode (backward compat for Status(ctx) / local dev).
	if workspaceID == "" && userID == "" {
		return r.localMode
	}

	nodeWorkspaceID := strings.TrimSpace(info.WorkspaceID)
	nodeOwnerUserID := strings.TrimSpace(info.OwnerUserID)
	nodeEmbedded := info.Embedded
	if r.nodeOwners != nil {
		if owner, ok := r.nodeOwners(info.ID); ok {
			if ws := strings.TrimSpace(owner.WorkspaceID); ws != "" {
				nodeWorkspaceID = ws
			}
			nodeOwnerUserID = strings.TrimSpace(owner.OwnerUserID)
			if owner.Embedded {
				nodeEmbedded = true
			}
		}
	}

	// Rule 1: workspace must match when specified.
	if workspaceID != "" && nodeWorkspaceID != workspaceID {
		return false
	}

	// Rule 2: personal Magpie subscriptions belong strictly to their owner, never shared across users.
	// In local mode only, the embedded local node may serve the local owner.
	if userID != "" {
		if nodeOwnerUserID == userID {
			return true
		}
		return r.localMode && nodeEmbedded
	}

	// userID == "" (only workspaceID provided): in remote multi-tenant mode never relay through
	// any node without a verified user owner (and never through another user's personal node).
	if !r.localMode {
		return false
	}
	return nodeEmbedded || nodeOwnerUserID == ""
}

func (r *Relay) resolveNodeFor(ctx context.Context, workspaceID, userID string, forceProbe bool) (node.NodeRuntime, string, bool) {
	if r.nodeHub == nil {
		return nil, "", false
	}

	// Collect all currently online nodes. NodeHub immediately removes disconnected daemons,
	// so checking hub state guarantees instant daemon_offline detection on disconnect.
	infos := r.nodeHub.ListNodes()
	if len(infos) == 0 {
		return nil, "", false
	}

	var firstOnline node.NodeRuntime
	var firstURL string

	for _, info := range infos {
		if !r.nodeEligibleFor(info, workspaceID, userID) {
			continue
		}
		rt, ok := r.nodeHub.GetNode(info.ID)
		if !ok || rt == nil {
			continue
		}
		magpieURL, reachable := r.probeNodeMagpie(ctx, info.ID, rt, forceProbe)
		if firstOnline == nil {
			firstOnline = rt
			firstURL = magpieURL
		}
		if reachable {
			return rt, magpieURL, true
		}
	}
	return firstOnline, firstURL, false
}

// MagpieOnNode reports whether a Magpie gateway answers on one connected node (TON-196: the
// "Magpie found" fact after pairing and the Magpie guide's waiting → found state). It shares the
// relay's per-node probe cache and never relays a request. The caller checks that the person
// may see the node; offline or unknown nodes report false.
func (r *Relay) MagpieOnNode(ctx context.Context, nodeID string) bool {
	if r == nil || r.nodeHub == nil || strings.TrimSpace(nodeID) == "" {
		return false
	}
	rt, ok := r.nodeHub.GetNode(nodeID)
	if !ok || rt == nil {
		return false
	}
	_, reachable := r.probeNodeMagpie(ctx, nodeID, rt, false)
	return reachable
}

// MagpieFor tells a turn of userID on device nodeID how it reaches Magpie (turn.MagpieLocator,
// TON-378). The device and the Magpie must belong to the same person: on another member's device
// a turn gets neither that member's Magpie nor its own through the server.
func (r *Relay) MagpieFor(ctx context.Context, workspaceID, userID, nodeID string) (localURL string, viaServer bool) {
	if r == nil || r.nodeHub == nil {
		return "", false
	}
	if r.magpieURLOverride != "" {
		// TON618_MAGPIE_URL: the operator's address, the same for every computer.
		return r.magpieURLOverride, false
	}
	owns := r.ownsNode(workspaceID, userID, nodeID)
	if !owns && !r.localMode {
		return "", false
	}
	if rt, ok := r.nodeHub.GetNode(nodeID); ok && rt != nil {
		if magpieURL, reachable := r.probeNodeMagpie(ctx, nodeID, rt, false); reachable {
			return magpieURL, false
		}
	}
	return "", owns && r.StatusFor(ctx, workspaceID, userID).MagpieReachable
}

// magpieBase is a Magpie address without its trailing "/v1", like provider.MagpieSource: the
// relay adds the versioned path itself.
func magpieBase(addr string) string {
	return strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(addr), "/"), "/v1")
}

// ownsNode reports whether nodeID is registered to exactly this person in this workspace.
func (r *Relay) ownsNode(workspaceID, userID, nodeID string) bool {
	workspaceID, userID, nodeID = strings.TrimSpace(workspaceID), strings.TrimSpace(userID), strings.TrimSpace(nodeID)
	if workspaceID == "" || userID == "" || nodeID == "" || r.nodeOwners == nil {
		return false
	}
	owner, ok := r.nodeOwners(nodeID)
	return ok && strings.TrimSpace(owner.WorkspaceID) == workspaceID && strings.TrimSpace(owner.OwnerUserID) == userID
}

func (r *Relay) probeNodeMagpie(ctx context.Context, nodeID string, rt node.NodeRuntime, force bool) (string, bool) {
	if !force {
		r.mu.RLock()
		if entry, ok := r.cache[nodeID]; ok && entry.on == rt && time.Since(entry.checkedAt) < nodeProbeCacheTTL {
			r.mu.RUnlock()
			return entry.url, entry.reachable
		}
		r.mu.RUnlock()
	}

	probeCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	magpieURL := r.magpieURLOverride
	discoveredFromConfig := false
	if magpieURL == "" {
		if raw, err := rt.ReadFile(probeCtx, magpieGatewayConfigPath); err == nil && len(raw) > 0 {
			var gw struct {
				Addr string `json:"addr"`
			}
			if json.Unmarshal(raw, &gw) == nil && strings.TrimSpace(gw.Addr) != "" {
				addr := strings.TrimSpace(gw.Addr)
				if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
					addr = "http://" + addr
				}
				magpieURL = magpieBase(addr)
				discoveredFromConfig = true
			}
		}
	}

	candidateURL := magpieURL
	if candidateURL == "" {
		candidateURL = defaultMagpieFallbackURL
	}

	reachable := false
	if _, status, err := rt.HTTPGetLocal(probeCtx, candidateURL+"/v1/models"); err == nil && status >= 200 && status < 300 {
		reachable = true
		magpieURL = candidateURL
	} else if !discoveredFromConfig && r.magpieURLOverride == "" {
		// Do not report fallback URL if neither gateway.json nor default port responded.
		magpieURL = ""
	}

	r.mu.Lock()
	r.cache[nodeID] = cachedNodeMagpie{
		url:       magpieURL,
		reachable: reachable,
		checkedAt: time.Now(),
		on:        rt,
	}
	r.mu.Unlock()
	return magpieURL, reachable
}

func (r *Relay) invalidateNode(nodeID string) {
	r.mu.Lock()
	delete(r.cache, nodeID)
	r.mu.Unlock()
}

func writeDaemonOffline(w http.ResponseWriter) {
	writeRelayJSON(w, http.StatusServiceUnavailable, map[string]any{
		"error":   "daemon_offline",
		"message": "Your Desktop Magpie relay is offline",
	})
}

func writeRelayJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func isHopByHop(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailers", "transfer-encoding", "upgrade", "host", "content-length":
		return true
	default:
		return false
	}
}
