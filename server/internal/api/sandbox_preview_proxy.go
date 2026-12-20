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
//   - Static HTML snapshots (`kind == "html"`) from blobstore, even when the sandbox is asleep.
//   - Live Cloud sandbox HTTP & WebSocket services (`kind == "port"`), strictly pinned to the DB
//     row's `(sandbox_id, port)`, with opaque-origin CSP sandbox isolation and zero header leakage.
//   - Clean "Preview is asleep" interstitial with owner-only Wake button when the sandbox sleeps.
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

	// Visibility gate (default "link" permits anyone with the 190-bit unguessable token to view
	// while awake; "workspace" and "private" require authenticated thread read access).
	if preview.Visibility != protocol.SandboxPreviewVisibilityLink {
		if p.Kind == auth.PrincipalAnonymous {
			if requestAcceptsHTML(r) {
				signInURL := "/signin?next=" + url.QueryEscape("/sandbox-preview/"+token)
				writePreviewNoticePage(w, http.StatusUnauthorized, "Sign in to view this preview",
					"This preview is restricted to workspace members.", signInURL, "Sign in")
				return
			}
			sanitizePreviewResponseHeaders(w.Header(), false)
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
	s.servePortPreview(w, r, preview, p)
}

func (s *Server) writePreviewNotFound(w http.ResponseWriter, r *http.Request) {
	if requestAcceptsHTML(r) {
		writePreviewNoticePage(w, http.StatusNotFound, "Preview not found",
			"This preview link is invalid or has been revoked.", "", "")
		return
	}
	sanitizePreviewResponseHeaders(w.Header(), false)
	writeError(w, http.StatusNotFound, "not_found", "preview not found")
}

func (s *Server) serveStaticHTMLPreview(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow) {
	allowCORS := preview.Visibility == protocol.SandboxPreviewVisibilityLink
	if r.Method == http.MethodOptions && allowCORS {
		writePreviewCORSPreflight(w)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		sanitizePreviewResponseHeaders(w.Header(), allowCORS)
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
	rc, err := s.blobs.Get(r.Context(), preview.BlobKey)
	if err != nil {
		s.writePreviewNotFound(w, r)
		return
	}
	defer rc.Close()

	sanitizePreviewResponseHeaders(w.Header(), allowCORS)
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

func (s *Server) servePortPreview(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow, p auth.Principal) {
	allowCORS := preview.Visibility == protocol.SandboxPreviewVisibilityLink
	if err := ValidatePreviewPort(preview.Port); err != nil {
		sanitizePreviewResponseHeaders(w.Header(), false)
		writeError(w, http.StatusForbidden, "forbidden_port", "preview port is not allowed")
		return
	}

	upstreamPath, hasTrailing, err := cleanPreviewUpstreamPath(r.URL.Path, preview.ID)
	if err != nil {
		s.writePreviewNotFound(w, r)
		return
	}

	row := s.resolvePreviewSandbox(r.Context(), preview)
	if row == nil || row.State != protocol.CloudSandboxRunning || !s.cloudEnabled() {
		s.serveAsleepPreview(w, r, preview, row, p, upstreamPath)
		return
	}

	// Ensure root port previews always have a trailing slash (`/sandbox-preview/<id>/`) so
	// relative assets (`./app.js`, `style.css`) resolve inside the preview prefix.
	if !hasTrailing && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isWebSocketUpgrade(r) {
		dest := "/sandbox-preview/" + preview.ID + "/"
		if r.URL.RawQuery != "" {
			dest += "?" + r.URL.RawQuery
		}
		sanitizePreviewResponseHeaders(w.Header(), allowCORS)
		w.Header().Set("Location", dest)
		w.WriteHeader(http.StatusTemporaryRedirect)
		return
	}

	if r.Method == http.MethodOptions && allowCORS {
		writePreviewCORSPreflight(w)
		return
	}

	if isWebSocketUpgrade(r) {
		s.proxySandboxPreviewWS(w, r, preview, *row, upstreamPath)
		return
	}
	s.proxySandboxPreviewHTTP(w, r, preview, *row, upstreamPath, allowCORS)
}

func (s *Server) serveAsleepPreview(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow, row *db.CloudSandboxRow, p auth.Principal, upstreamPath string) {
	if upstreamPath != "/" || !requestAcceptsHTML(r) || isWebSocketUpgrade(r) {
		sanitizePreviewResponseHeaders(w.Header(), preview.Visibility == protocol.SandboxPreviewVisibilityLink)
		writeError(w, http.StatusServiceUnavailable, "preview_asleep", "the machine behind this preview is asleep")
		return
	}
	isOwner := s.isPreviewOwner(r.Context(), p, preview)
	signedIn := p.Kind == auth.PrincipalLocalOwner || p.Kind == auth.PrincipalUser
	waking := row != nil && (row.State == protocol.CloudSandboxRequested || row.State == protocol.CloudSandboxCreating || row.State == protocol.CloudSandboxResuming)
	csrfToken := ""
	if isOwner && p.SessionSID != "" && s.authSvc != nil {
		csrfToken = s.authSvc.CSRFTokenForSession(p.SessionSID)
	}
	writePreviewAsleepPage(w, previewAsleepPageData{
		Token:     preview.ID,
		Title:     preview.Title,
		Port:      preview.Port,
		PathLabel: "/sandbox-preview/" + preview.ID,
		IsOwner:   isOwner,
		SignedIn:  signedIn,
		Waking:    waking,
		CSRFToken: csrfToken,
		SignInURL: "/signin?next=" + url.QueryEscape("/sandbox-preview/"+preview.ID),
	})
}

func writePreviewCORSPreflight(w http.ResponseWriter) {
	h := w.Header()
	h.Del("Access-Control-Allow-Credentials")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "*")
	h.Set("Access-Control-Max-Age", "300")
	h.Set("Content-Security-Policy", PreviewSandboxCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "private, no-store")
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
		// Cancel after response body finishes copying; caller closes resp.Body.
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
		// Refresh cached E2B TrafficAccessToken once on 401/403 (matches desktop proxy behavior).
		_ = resp.Body.Close()
		s.cloud.InvalidateConn(row.ID)
		resp, upstreamHost, err = doAttempt()
	}
	if err != nil {
		if errors.Is(err, db.ErrConflict) {
			s.serveAsleepPreview(w, r, preview, &row, auth.Principal{Kind: auth.PrincipalAnonymous}, upstreamPath)
			return
		}
		s.writePreviewUpstreamError(w, r, preview.Port, allowCORS)
		return
	}
	defer resp.Body.Close()

	// Copy safe upstream headers, rewrite redirects, and stamp mandatory sandbox CSP isolation.
	dst := w.Header()
	stripHopByHopHeaders(resp.Header)
	for k, vals := range resp.Header {
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
	if loc := dst.Get("Location"); loc != "" {
		dst.Set("Location", rewritePreviewRedirect(loc, preview.ID, upstreamHost, preview.Port))
	}
	sanitizePreviewResponseHeaders(dst, allowCORS)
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
	sanitizePreviewResponseHeaders(w.Header(), allowCORS)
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

func (s *Server) proxySandboxPreviewWS(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow, row db.CloudSandboxRow, upstreamPath string) {
	// For restricted (non-link) previews, enforce strict app Origin checks on WebSocket upgrades.
	// For link previews, sandboxed documents have opaque Origin: null so we permit null/app origins
	// while stripping every credential header before dialing the sandbox.
	allowNull := preview.Visibility == protocol.SandboxPreviewVisibilityLink
	checkOrigin := func(req *http.Request) bool {
		origin := strings.TrimSpace(req.Header.Get("Origin"))
		if origin == "" {
			return true
		}
		if allowNull && origin == "null" {
			return true
		}
		return config.AllowedAppOrigin(origin, s.cfg.PublicURL, s.cfg.AllowedOrigins)
	}
	if !checkOrigin(r) {
		sanitizePreviewResponseHeaders(w.Header(), false)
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
		sanitizePreviewResponseHeaders(w.Header(), allowNull)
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
	clientConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer clientConn.Close()
	clientConn.SetReadLimit(previewWSMaxMessageBytes)
	_ = clientConn.SetReadDeadline(time.Now().Add(previewWSReadDeadline))
	clientConn.SetPongHandler(func(string) error {
		_ = clientConn.SetReadDeadline(time.Now().Add(previewWSReadDeadline))
		return nil
	})

	done := make(chan struct{})
	var closeOnce sync.Once
	stop := func() {
		closeOnce.Do(func() {
			close(done)
			_ = clientConn.Close()
			_ = upConn.Close()
		})
	}
	defer stop()

	go func() {
		ticker := time.NewTicker(previewWSPingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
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
