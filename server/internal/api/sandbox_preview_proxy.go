package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	previewProxyTimeout        = 60 * time.Second
	previewWSDialTimeout       = 15 * time.Second
	previewWSMaxMessageBytes   = 8 << 20
	previewWSWriteDeadline     = 15 * time.Second
	previewWSPingPeriod        = 30 * time.Second
	previewWSReadDeadline      = 90 * time.Second
	previewMaxUpstreamBodyRead = 64 << 20
)

// skipCORSForPreview wraps CORSHandler so /sandbox-preview/* is never stamped with
// Access-Control-Allow-Credentials: true or intercepted on OPTIONS preflight from Origin: null.
func skipCORSForPreview(corsMW func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		withCORS := corsMW(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSandboxPreviewPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			withCORS.ServeHTTP(w, r)
		})
	}
}

func isSandboxPreviewPath(p string) bool {
	return p == "/sandbox-preview" || strings.HasPrefix(p, "/sandbox-preview/")
}

// handleSandboxPreview serves `/sandbox-preview/{id}` and `/sandbox-preview/{id}/*`:
//   - Wrapped by previewSandboxHeadersMiddleware so EVERY non-101 response unconditionally
//     carries PreviewSandboxCSP (opaque null origin, NO allow-same-origin) and no-store (M-1).
//   - Static HTML snapshots (`kind == "html"`) from blobstore, even when the sandbox is asleep.
//   - Live Cloud sandbox HTTP & WebSocket services (`kind == "port"`), strictly pinned to the DB
//     row's `(sandbox_id, port)`, with safe response-header allowlisting (M-3), strict redirect
//     validation (M-2), and concurrent stream caps (M-6).
//   - Sleeping port previews: top-level HTML navigations redirect (302 with PreviewSandboxCSP) to
//     the authenticated app route `/previews/{id}` where ONLY the owner can wake the machine.
func (s *Server) handleSandboxPreview(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(chi.URLParam(r, "id"))
	if !ValidatePreviewToken(token) || s.db == nil {
		s.writePreviewNotFound(w, r)
		return
	}
	preview, err := s.db.GetSandboxPreview(r.Context(), token)
	if err != nil || preview.RevokedAt != nil {
		s.writePreviewNotFound(w, r)
		return
	}

	// Resolve caller principal gently: stale tokens/cookies must never break a link-shared preview.
	p, resolveErr := s.resolveOptionalPrincipal(r)
	if resolveErr != nil {
		p = auth.Principal{Kind: auth.PrincipalAnonymous}
	}

	if pass := previewPassIn(r.URL.Path, token); pass != "" {
		r = withPreviewPass(r, pass)
		if preview.Visibility != protocol.SandboxPreviewVisibilityLink {
			var ok bool
			if r, p, ok = s.openedWithPass(w, r, preview, p); !ok {
				return
			}
		}
	}

	// Visibility gate (runs BEFORE HTTP serving and BEFORE WebSocket upgrade — M-4).
	if preview.Visibility != protocol.SandboxPreviewVisibilityLink {
		if p.Kind == auth.PrincipalAnonymous {
			if requestAcceptsHTML(r) && !isWebSocketUpgrade(r) {
				// Back over the app's own page, which goes on to the preview: the sign-in page can't open this address itself.
				signInURL := "/signin?return=" + url.QueryEscape("/previews/"+token)
				writePreviewNoticePage(w, http.StatusUnauthorized, "Sign in to view this preview",
					"Only people who can open its thread can view this preview.", signInURL, "Sign in")
				return
			}
			enforcePreviewSecurityHeaders(w.Header(), false)
			writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required to view this preview")
			return
		}
		if !s.canViewRestrictedPreview(r.Context(), p, preview) {
			s.writePreviewNotFound(w, r)
			return
		}
	}

	if preview.Kind == protocol.SandboxPreviewKindHTML {
		s.serveStaticHTMLPreview(w, r, preview)
		return
	}
	s.servePortPreview(w, r, preview)
}

func (s *Server) writePreviewNotFound(w http.ResponseWriter, r *http.Request) {
	if requestAcceptsHTML(r) && !isWebSocketUpgrade(r) {
		writePreviewNoticePage(w, http.StatusNotFound, "Preview not found",
			"This preview link is invalid or has been revoked.", "", "")
		return
	}
	enforcePreviewSecurityHeaders(w.Header(), false)
	writeError(w, http.StatusNotFound, "not_found", "preview not found")
}

func (s *Server) serveStaticHTMLPreview(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow) {
	allowCORS := preview.Visibility == protocol.SandboxPreviewVisibilityLink
	if r.Method == http.MethodOptions && allowCORS {
		writePreviewCORSPreflight(w)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		enforcePreviewSecurityHeaders(w.Header(), allowCORS)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	suffix, _, err := cleanPreviewUpstreamPath(r.URL.Path, preview.ID)
	if err != nil || suffix != "/" {
		s.writePreviewNotFound(w, r)
		return
	}
	if s.blobs == nil || preview.BlobKey == "" {
		s.writePreviewNotFound(w, r)
		return
	}
	// M-1: Enforce per-preview and per-workspace concurrent HTTP stream caps on static HTML reads
	// (OPTIONS and rejected requests remain outside the slot).
	release, ok := s.previewLimit().AcquireStream(preview.WorkspaceID, preview.ID, false)
	if !ok {
		enforcePreviewSecurityHeaders(w.Header(), allowCORS)
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, "preview_concurrency_limit", "too many concurrent connections to this preview")
		return
	}
	defer release()

	rc, err := s.blobs.Get(r.Context(), preview.BlobKey)
	if err != nil {
		s.writePreviewNotFound(w, r)
		return
	}
	defer rc.Close()

	enforcePreviewSecurityHeaders(w.Header(), allowCORS)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if preview.SizeBytes > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(preview.SizeBytes, 10))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, io.LimitReader(rc, PreviewMaxHTMLBytes+1))
}

func (s *Server) servePortPreview(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow) {
	allowCORS := previewAllowsCORS(r, preview)
	base := previewBase(r, preview.ID)
	if err := ValidatePreviewPort(preview.Port); err != nil {
		enforcePreviewSecurityHeaders(w.Header(), false)
		writeError(w, http.StatusForbidden, "forbidden_port", "preview port is not allowed")
		return
	}

	upstreamPath, hasTrailing, err := cleanPreviewUpstreamPath(r.URL.Path, base)
	if err != nil {
		s.writePreviewNotFound(w, r)
		return
	}

	row := s.resolvePreviewSandbox(r.Context(), preview)
	if row == nil || row.ShownState() != protocol.CloudSandboxRunning || !s.cloudEnabled() || !s.cloud.Allows(row.OwnerUserID) {
		s.serveAsleepPreview(w, r, preview, upstreamPath)
		return
	}
	if !s.seesPortPreview(w, r, *row) {
		return
	}

	if path := s.passedPreviewPath(r, preview, upstreamPath); path != "" {
		redirectPreview(w, r, path, false)
		return
	}

	// Ensure root port previews always have a trailing slash (`/sandbox-preview/<id>/`) so
	// relative assets (`./app.js`, `style.css`) resolve inside the preview prefix.
	if !hasTrailing && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isWebSocketUpgrade(r) {
		redirectPreview(w, r, "/sandbox-preview/"+base+"/", allowCORS)
		return
	}

	if r.Method == http.MethodOptions && allowCORS {
		writePreviewCORSPreflight(w)
		return
	}

	isWS := isWebSocketUpgrade(r)
	release, ok := s.previewLimit().AcquireStream(preview.WorkspaceID, preview.ID, isWS)
	if !ok {
		enforcePreviewSecurityHeaders(w.Header(), allowCORS)
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, "preview_concurrency_limit", "too many concurrent connections to this preview")
		return
	}
	defer release()
	if err := s.cloud.MayChange(r.Context(), *row); err != nil {
		enforcePreviewSecurityHeaders(w.Header(), allowCORS)
		writeError(w, http.StatusServiceUnavailable, "preview_unavailable", "the preview can't be opened now, try again")
		return
	}
	defer func() { _ = s.cloud.MayChange(context.WithoutCancel(r.Context()), *row) }() // it may have written until now
	defer s.cloud.Using(row.ID, previewOpenFor)()

	if isWS {
		s.proxySandboxPreviewWS(w, r, preview, *row, upstreamPath)
		return
	}
	s.proxySandboxPreviewHTTP(w, r, preview, *row, upstreamPath, allowCORS)
}

// serveAsleepPreview handles requests while the backing Cloud sandbox is asleep:
//   - Top-level browser document navigation redirects (302 with PreviewSandboxCSP) to the
//     authenticated app route `/previews/{id}` where owner-only Wake lives with full CSRF (M-1).
//   - Embedded iframe, subresource, API, and WebSocket requests receive a sandboxed 503 response.
func (s *Server) serveAsleepPreview(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow, upstreamPath string) {
	isIframe := strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")), "iframe")
	if upstreamPath == "/" && requestAcceptsHTML(r) && !isWebSocketUpgrade(r) && !isIframe {
		enforcePreviewSecurityHeaders(w.Header(), false)
		w.Header().Set("Location", "/previews/"+preview.ID)
		w.WriteHeader(http.StatusFound)
		return
	}
	if requestAcceptsHTML(r) && !isWebSocketUpgrade(r) {
		writePreviewNoticePage(w, http.StatusServiceUnavailable, "Preview is asleep",
			"The machine behind this preview is asleep. Only the owner can wake it.", "", "")
		return
	}
	enforcePreviewSecurityHeaders(w.Header(), previewAllowsCORS(r, preview))
	writeError(w, http.StatusServiceUnavailable, "preview_asleep", "the machine behind this preview is asleep")
}

// previewOpenFor is how long after its last request a preview counts as open: then its sandbox makes no room for others.
const previewOpenFor = 2 * time.Minute

func writePreviewCORSPreflight(w http.ResponseWriter) {
	enforcePreviewSecurityHeaders(w.Header(), true)
	h := w.Header()
	h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "*")
	h.Set("Access-Control-Max-Age", "300")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) proxySandboxPreviewHTTP(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow, row db.CloudSandboxRow, upstreamPath string, allowCORS bool) {
	doAttempt := func() (*http.Response, string, error) {
		target, err := s.cloud.PortTarget(r.Context(), row.ID, preview.Port, upstreamPath, false)
		if err != nil {
			return nil, "", err
		}
		targetURL, err := url.Parse(target.URL)
		if err != nil {
			return nil, "", err
		}
		targetURL.RawQuery = r.URL.RawQuery

		var body io.Reader
		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			body = io.LimitReader(r.Body, previewMaxUpstreamBodyRead)
		}
		ctx, cancel := context.WithTimeout(r.Context(), previewProxyTimeout)
		upReq, err := http.NewRequestWithContext(ctx, r.Method, targetURL.String(), body)
		if err != nil {
			cancel()
			return nil, "", err
		}
		for k, vals := range r.Header {
			for _, v := range vals {
				upReq.Header.Add(k, v)
			}
		}
		stripHopByHopHeaders(upReq.Header)
		stripPreviewRequestHeaders(upReq.Header)
		// Attach server-side E2B routing headers strictly AFTER stripping inbound headers.
		for k, vals := range target.Headers {
			upReq.Header.Del(k)
			for _, v := range vals {
				upReq.Header.Add(k, v)
			}
		}
		if r.ContentLength > 0 && r.ContentLength <= previewMaxUpstreamBodyRead {
			upReq.ContentLength = r.ContentLength
		}

		tr := http.DefaultTransport.(*http.Transport).Clone()
		if target.TLSConfig != nil {
			tr.TLSClientConfig = target.TLSConfig
		}
		client := &http.Client{
			Transport: tr,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		resp, err := client.Do(upReq)
		if err != nil {
			cancel()
			tr.CloseIdleConnections()
			return nil, targetURL.Host, err
		}
		resp.Body = &cancelOnCloseReadCloser{ReadCloser: resp.Body, onClose: func() {
			cancel()
			tr.CloseIdleConnections()
		}}
		return resp, targetURL.Host, nil
	}

	resp, upstreamHost, err := doAttempt()
	if err == nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) {
		_ = resp.Body.Close()
		s.cloud.InvalidateConn(row.ID)
		resp, upstreamHost, err = doAttempt()
	}
	if err != nil {
		if errors.Is(err, db.ErrConflict) {
			s.serveAsleepPreview(w, r, preview, upstreamPath)
			return
		}
		s.writePreviewUpstreamError(w, r, preview.Port, allowCORS)
		return
	}
	defer resp.Body.Close()

	// Validate upstream Location BEFORE writing headers: block open redirects & non-HTTP schemes (M-2).
	var rewrittenLoc string
	if rawLoc := resp.Header.Get("Location"); rawLoc != "" {
		safeLoc, ok := validateAndRewritePreviewRedirect(rawLoc, previewBase(r, preview.ID), upstreamHost, preview.Port)
		if !ok {
			if requestAcceptsHTML(r) {
				writePreviewNoticePage(w, http.StatusBadGateway, "Redirect blocked",
					"The preview service attempted to redirect outside its sandbox boundary.", "", "")
				return
			}
			enforcePreviewSecurityHeaders(w.Header(), allowCORS)
			writeError(w, http.StatusBadGateway, "preview_redirect_blocked", "preview service redirect target is not allowed")
			return
		}
		rewrittenLoc = safeLoc
	}

	// Copy ONLY allowlisted safe headers (M-3), then enforce mandatory sandbox CSP last.
	dst := w.Header()
	copySafePreviewResponseHeaders(dst, resp.Header)
	if rewrittenLoc != "" {
		dst.Set("Location", rewrittenLoc)
	}
	enforcePreviewSecurityHeaders(dst, allowCORS)
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	copyStreaming(w, resp.Body)
}

func (s *Server) writePreviewUpstreamError(w http.ResponseWriter, r *http.Request, port int, allowCORS bool) {
	if requestAcceptsHTML(r) {
		writePreviewNoticePage(w, http.StatusBadGateway,
			"Service not reachable on port "+strconv.Itoa(port),
			"The machine is awake, but nothing responded on port "+strconv.Itoa(port)+". Start the server inside the sandbox and reload.",
			"", "")
		return
	}
	enforcePreviewSecurityHeaders(w.Header(), allowCORS)
	writeError(w, http.StatusBadGateway, "preview_upstream_unavailable", "couldn't reach the preview service")
}

func copyStreaming(w http.ResponseWriter, src io.Reader) {
	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

type cancelOnCloseReadCloser struct {
	io.ReadCloser
	once    sync.Once
	onClose func()
}

func (c *cancelOnCloseReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.once.Do(func() {
		if c.onClose != nil {
			c.onClose()
		}
	})
	return err
}

func isWebSocketUpgrade(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	conn := strings.ToLower(r.Header.Get("Connection"))
	upg := strings.ToLower(strings.TrimSpace(r.Header.Get("Upgrade")))
	return upg == "websocket" && strings.Contains(conn, "upgrade")
}

// proxySandboxPreviewWS proxies WebSocket connections AFTER handleSandboxPreview has already
// enforced preview visibility & authorization (M-4):
//   - Permits opaque `Origin: null` (emitted by our sandboxed iframe lacking `allow-same-origin`)
//     and app origins, while still rejecting foreign web origins (e.g. `https://evil.example`).
//   - Never forwards browser credentials (`Cookie`, `Authorization`, CSRF, API keys) upstream.
func (s *Server) proxySandboxPreviewWS(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow, row db.CloudSandboxRow, upstreamPath string) {
	allowCORS := previewAllowsCORS(r, preview)
	checkOrigin := func(req *http.Request) bool {
		origin := strings.TrimSpace(req.Header.Get("Origin"))
		if origin == "" || origin == "null" {
			return true
		}
		return config.AllowedAppOrigin(origin, s.cfg.PublicURL, s.cfg.AllowedOrigins)
	}
	if !checkOrigin(r) {
		enforcePreviewSecurityHeaders(w.Header(), false)
		writeError(w, http.StatusForbidden, "origin_rejected", "origin is not allowed")
		return
	}

	dialUpstream := func() (*websocket.Conn, *http.Response, error) {
		target, err := s.cloud.PortTarget(r.Context(), row.ID, preview.Port, upstreamPath, true)
		if err != nil {
			return nil, nil, err
		}
		targetURL, err := url.Parse(target.URL)
		if err != nil {
			return nil, nil, err
		}
		targetURL.RawQuery = r.URL.RawQuery
		hdr := http.Header{}
		for k, vals := range target.Headers {
			for _, v := range vals {
				hdr.Add(k, v)
			}
		}
		dialer := websocket.Dialer{
			Proxy:            http.ProxyFromEnvironment,
			HandshakeTimeout: previewWSDialTimeout,
			Subprotocols:     websocket.Subprotocols(r),
			TLSClientConfig:  target.TLSConfig,
		}
		ctx, cancel := context.WithTimeout(r.Context(), previewWSDialTimeout)
		defer cancel()
		return dialer.DialContext(ctx, targetURL.String(), hdr)
	}

	upConn, upResp, err := dialUpstream()
	if upResp != nil && upResp.Body != nil {
		_ = upResp.Body.Close()
	}
	if err != nil && upResp != nil && (upResp.StatusCode == http.StatusUnauthorized || upResp.StatusCode == http.StatusForbidden) {
		s.cloud.InvalidateConn(row.ID)
		upConn, upResp, err = dialUpstream()
		if upResp != nil && upResp.Body != nil {
			_ = upResp.Body.Close()
		}
	}
	if err != nil {
		enforcePreviewSecurityHeaders(w.Header(), allowCORS)
		writeError(w, http.StatusBadGateway, "preview_ws_unavailable", "couldn't connect to preview websocket")
		return
	}
	defer upConn.Close()
	upConn.SetReadLimit(previewWSMaxMessageBytes)

	upgrader := websocket.Upgrader{
		HandshakeTimeout: previewWSDialTimeout,
		CheckOrigin:      checkOrigin,
	}
	if sp := upConn.Subprotocol(); sp != "" {
		upgrader.Subprotocols = []string{sp}
	}
	// M-4: Stamp mandatory PreviewSandboxCSP + no-store onto the 101 Switching Protocols response.
	clientConn, err := upgrader.Upgrade(w, r, previewUpgradeResponseHeaders())
	if err != nil {
		return
	}
	defer clientConn.Close()
	clientConn.SetReadLimit(previewWSMaxMessageBytes)
	_ = clientConn.SetReadDeadline(time.Now().Add(previewWSReadDeadline))
	clientConn.SetPongHandler(func(string) error {
		// Transport liveness only — NEVER refreshes the application-data idle timer (M-5).
		_ = clientConn.SetReadDeadline(time.Now().Add(previewWSReadDeadline))
		return nil
	})

	quotas := s.previewLimit().quotas
	pingPeriod := quotas.WSPingPeriod
	if pingPeriod <= 0 {
		pingPeriod = previewWSPingPeriod
	}
	idleTimeout := quotas.WSIdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = 10 * time.Minute
	}
	maxLifetime := quotas.WSMaxLifetime
	if maxLifetime <= 0 {
		maxLifetime = 2 * time.Hour
	}

	done := make(chan struct{})
	activityCh := make(chan struct{}, 1)
	var closeOnce sync.Once
	stop := func() {
		closeOnce.Do(func() {
			close(done)
			_ = clientConn.Close()
			_ = upConn.Close()
		})
	}
	defer stop()

	// M-5: Enforce keepalive Ping, real application-data idle timeout (not reset by Pongs), and
	// hard maximum connection lifetime across both bridge goroutines.
	go func() {
		pingTicker := time.NewTicker(pingPeriod)
		defer pingTicker.Stop()
		idleTimer := time.NewTimer(idleTimeout)
		defer idleTimer.Stop()
		maxLifeTimer := time.NewTimer(maxLifetime)
		defer maxLifeTimer.Stop()
		for {
			select {
			case <-done:
				return
			case <-activityCh:
				if !idleTimer.Stop() {
					select {
					case <-idleTimer.C:
					default:
					}
				}
				idleTimer.Reset(idleTimeout)
			case <-idleTimer.C:
				_ = clientConn.WriteControl(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseGoingAway, "idle timeout"),
					time.Now().Add(2*time.Second))
				stop()
				return
			case <-maxLifeTimer.C:
				_ = clientConn.WriteControl(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseGoingAway, "max connection lifetime reached"),
					time.Now().Add(2*time.Second))
				stop()
				return
			case <-pingTicker.C:
				if !s.previewStaysOpen(r, preview.ID) {
					stop()
					return
				}
				if err := clientConn.WriteControl(websocket.PingMessage, nil, time.Now().Add(previewWSWriteDeadline)); err != nil {
					stop()
					return
				}
			}
		}
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	bridge := func(dst, src *websocket.Conn) {
		defer wg.Done()
		defer stop()
		for {
			mt, data, rerr := src.ReadMessage()
			if rerr != nil {
				return
			}
			// Reset app-data idle timeout strictly on real bridged application frames.
			select {
			case activityCh <- struct{}{}:
			default:
			}
			_ = dst.SetWriteDeadline(time.Now().Add(previewWSWriteDeadline))
			if werr := dst.WriteMessage(mt, data); werr != nil {
				return
			}
		}
	}
	go bridge(upConn, clientConn)
	go bridge(clientConn, upConn)
	wg.Wait()
}
