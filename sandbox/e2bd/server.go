package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Server struct {
	cfg     *Config
	m       *Manager
	keysMu  sync.Mutex
	keys    [][32]byte
	keysMod time.Time
	sbxTr   *http.Transport
	passTr  *http.Transport
}

func NewServer(cfg *Config, m *Manager) *Server {
	dial := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return &Server{
		cfg: cfg, m: m,
		sbxTr: &http.Transport{
			DialContext:           dial.DialContext,
			MaxIdleConns:          2048,
			MaxIdleConnsPerHost:   64,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 0,
			DisableCompression:    true,
		},
		passTr: &http.Transport{
			DialContext:         dial.DialContext,
			MaxIdleConns:        256,
			MaxIdleConnsPerHost: 128,
			IdleConnTimeout:     90 * time.Second,
			DisableCompression:  true,
		},
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusWriter) WriteHeader(c int) {
	if w.status == 0 {
		w.status = c
	}
	w.ResponseWriter.WriteHeader(c)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

var reqIDRe = regexp.MustCompile(`^[A-Za-z0-9._:\-]{1,128}$`)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rid := r.Header.Get("X-Request-Id")
	if !reqIDRe.MatchString(rid) {
		rid = randHex(12)
		r.Header.Set("X-Request-Id", rid)
	}
	w.Header().Set("X-Request-Id", rid)
	sw := &statusWriter{ResponseWriter: w}
	kind, sbx := s.route(sw, r)
	// Path only: never log the query string (it can carry tokens or signatures).
	log.Printf("req rid=%s kind=%s host=%s method=%s path=%s status=%d bytes=%d dur=%s sandbox=%s ua=%q",
		rid, kind, hostOnly(r.Host), r.Method, r.URL.Path, sw.status, sw.bytes, time.Since(start).Round(time.Millisecond), sbx, trunc(r.UserAgent(), 60))
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return strings.ToLower(host)
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

var portHostRe = regexp.MustCompile(`^(\d{1,5})-([a-z0-9]+)\.(.+)$`)

func (s *Server) route(w http.ResponseWriter, r *http.Request) (string, string) {
	host := hostOnly(r.Host)
	if up, ok := s.cfg.Passthrough[host]; ok {
		s.passthrough(w, r, up)
		return "pass", ""
	}
	if id, p := r.Header.Get("E2b-Sandbox-Id"), r.Header.Get("E2b-Sandbox-Port"); id != "" || p != "" {
		if id == "" || p == "" {
			writeErr(w, &APIError{Code: 400, Message: "Missing header: E2b-Sandbox-Id or E2b-Sandbox-Port"})
			return "sandbox", id
		}
		port, err := strconv.ParseUint(p, 10, 16)
		if err != nil || port == 0 {
			writeErr(w, &APIError{Code: 400, Message: "invalid sandbox port " + p})
			return "sandbox", id
		}
		s.proxySandbox(w, r, id, int(port))
		return "sandbox", id
	}
	if mm := portHostRe.FindStringSubmatch(host); mm != nil {
		port, _ := strconv.Atoi(mm[1])
		if port > 0 && port < 65536 {
			s.proxySandbox(w, r, mm[2], port)
			return "sandbox", mm[2]
		}
	}
	return "api", s.api(w, r)
}

func (s *Server) passthrough(w http.ResponseWriter, r *http.Request, upstream string) {
	u, err := url.Parse(upstream)
	if err != nil {
		http.Error(w, "bad upstream", 502)
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u)
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
			if xf := pr.In.Header.Get("X-Forwarded-For"); xf != "" {
				pr.Out.Header.Set("X-Forwarded-For", xf+", "+clientIP(pr.In))
			}
			if p := pr.In.Header.Get("X-Forwarded-Proto"); p != "" {
				pr.Out.Header.Set("X-Forwarded-Proto", p)
			} else {
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			}
		},
		Transport:     s.passTr,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("passthrough rid=%s upstream error: %v", r.Header.Get("X-Request-Id"), err)
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		},
	}
	_ = http.NewResponseController(w).EnableFullDuplex()
	rp.ServeHTTP(w, r)
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (s *Server) loadKeys() [][32]byte {
	s.keysMu.Lock()
	defer s.keysMu.Unlock()
	st, err := os.Stat(s.cfg.KeysFile)
	if err != nil {
		return s.keys
	}
	if st.ModTime().Equal(s.keysMod) && s.keys != nil {
		return s.keys
	}
	b, err := os.ReadFile(s.cfg.KeysFile)
	if err != nil {
		return s.keys
	}
	var keys [][32]byte
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// "sha256:<hex>" or a raw key
		if h, ok := strings.CutPrefix(line, "sha256:"); ok {
			raw, err := hex.DecodeString(h)
			if err == nil && len(raw) == 32 {
				var k [32]byte
				copy(k[:], raw)
				keys = append(keys, k)
			}
			continue
		}
		keys = append(keys, sha256.Sum256([]byte(line)))
	}
	s.keys, s.keysMod = keys, st.ModTime()
	return keys
}

func (s *Server) authed(r *http.Request) bool {
	k := r.Header.Get("X-API-Key")
	if k == "" {
		if b, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			k = strings.TrimSpace(b)
		}
	}
	if k == "" {
		return false
	}
	h := sha256.Sum256([]byte(k))
	ok := 0
	for _, kk := range s.loadKeys() {
		ok |= subtle.ConstantTimeCompare(h[:], kk[:])
	}
	return ok == 1
}

func (s *Server) authedQuiet(r *http.Request) bool {
	return r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != ""
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, e *APIError) {
	body := map[string]any{"code": e.Code, "message": e.Message}
	if e.ErrorCode != "" {
		body["error_code"] = e.ErrorCode
	}
	writeJSON(w, e.Code, body)
}

func readJSON(r *http.Request, v any) ([]byte, *APIError) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, apiErr(400, "cannot read body")
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return b, nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return nil, apiErr(400, "invalid JSON body: %v", err)
	}
	return b, nil
}

func (s *Server) sandboxJSON(sb *Sandbox) map[string]any {
	out := map[string]any{
		"templateID":      sb.TemplateID,
		"sandboxID":       sb.ID,
		"clientID":        clientID,
		"envdVersion":     envdVersion,
		"envdAccessToken": sb.EnvdToken,
		"domain":          s.cfg.Domain,
		"cpuCount":        sb.CPU,
		"memoryMB":        sb.MemMB,
	}
	if sb.Alias != "" {
		out["alias"] = sb.Alias
	}
	if sb.TrafficTok != "" {
		out["trafficAccessToken"] = sb.TrafficTok
	}
	return out
}

func (s *Server) retentionOf(sb *Sandbox) time.Duration {
	if sb.Retention > 0 {
		d := time.Duration(sb.Retention) * time.Second
		if s.cfg.MaxPausedRetention > 0 && d > s.cfg.MaxPausedRetention {
			d = s.cfg.MaxPausedRetention
		}
		return d
	}
	return s.cfg.DefaultPausedRetention
}

func (s *Server) listedJSON(sb *Sandbox, detail bool) map[string]any {
	md := sb.Metadata
	if md == nil {
		md = map[string]string{}
	}
	out := map[string]any{
		"templateID":  sb.TemplateID,
		"sandboxID":   sb.ID,
		"clientID":    clientID,
		"startedAt":   sb.StartedAt.Format(time.RFC3339Nano),
		"endAt":       sb.EndAt.Format(time.RFC3339Nano),
		"cpuCount":    sb.CPU,
		"memoryMB":    sb.MemMB,
		"diskSizeMB":  sb.DiskMB,
		"metadata":    md,
		"state":       sb.State,
		"envdVersion": envdVersion,
	}
	if sb.Alias != "" {
		out["alias"] = sb.Alias
	}
	ret := s.retentionOf(sb)
	if ret > 0 {
		out["pausedRetentionSeconds"] = int64(ret / time.Second)
	} else {
		out["pausedRetentionSeconds"] = nil
	}
	if sb.State == "paused" && ret > 0 {
		out["expiresAt"] = sb.PausedAt.Add(ret).Format(time.RFC3339Nano)
	} else {
		out["expiresAt"] = nil
	}
	if detail {
		out["envdAccessToken"] = sb.EnvdToken
		if sb.TrafficTok != "" {
			out["trafficAccessToken"] = sb.TrafficTok
		}
		out["domain"] = s.cfg.Domain
		out["allowInternetAccess"] = sb.Internet
		onTimeout := "kill"
		if sb.AutoPause {
			onTimeout = "pause"
		}
		out["lifecycle"] = map[string]any{"autoResume": sb.AutoResume, "onTimeout": onTimeout}
		if sb.State == "paused" {
			out["pauseMode"] = "filesystem"
		}
		pub := sb.TrafficTok == ""
		out["network"] = map[string]any{"allowPublicTraffic": pub}
	}
	return out
}
