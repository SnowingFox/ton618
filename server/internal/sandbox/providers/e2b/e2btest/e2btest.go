// Package e2btest is a fake E2B-compatible endpoint: the REST control plane ton618 uses plus
// envd's process.Process/Start (Connect-RPC, JSON codec). It backs the e2b provider's tests and
// the local smoke mode, and doubles as the contract suite for E2B-compatible services.
//
// The fake keeps sandboxes in memory, enforces the timeout (pause or kill on its own, like
// E2B's evictor), records every request (with X-Request-Id), and can be told to fail. With
// Exec=Spawn, envd Start runs the command for real in a per-sandbox temp dir.
package e2btest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ExecMode decides what envd Start does.
type ExecMode int

const (
	// ExecRecord records the command and reports exit 0 with no output.
	ExecRecord ExecMode = iota
	// ExecSpawn runs the command as a child process (cwd /workspace mapped to a temp dir).
	ExecSpawn
)

// TemplateCapabilities mirrors e2bd's optional template alias capability payload.
type TemplateCapabilities struct {
	PTY         bool `json:"pty"`
	Desktop     bool `json:"desktop"`
	Ports       bool `json:"ports"`
	DesktopPort int  `json:"desktopPort,omitempty"`
}

// TemplateMeta configures one template alias served by GET /templates/aliases/{alias}.
type TemplateMeta struct {
	OS           string                `json:"os,omitempty"`
	DiskSizeMB   int                   `json:"diskSizeMB,omitempty"`
	Capabilities *TemplateCapabilities `json:"capabilities,omitempty"`
}

// Options configure a Server.
type Options struct {
	APIKey string
	Exec   ExecMode
	// FSOnly: pause and snapshots keep no memory (pauseMode "filesystem"), like a
	// container-backed endpoint.
	FSOnly bool
	// DeletesPaused: /health does not confirm that paused sandboxes are kept.
	DeletesPaused bool
	// NoPause / NoSnapshots: answer 404 on those routes (a partial implementation).
	NoPause     bool
	NoSnapshots bool
	// NoTagDelete: no DELETE /templates/tags route (only whole-template deletes).
	NoTagDelete bool
	// Templates maps alias name -> optional OS and capability metadata (GET /templates/aliases/{alias}).
	Templates map[string]TemplateMeta
	// TickEvery is how often the fake enforces timeouts and retention (default 50ms).
	TickEvery time.Duration
	// Root is where ExecSpawn sandboxes live (default a temp dir).
	Root string
	// Clock overrides time.Now (tests).
	Clock func() time.Time
	// Desktop reports capabilities.desktop on template alias lookups and mocks ton618-desktop in ExecRecord.
	Desktop bool
	// PortHandler handles traffic routed to non-envd ports (E2b-Sandbox-Port != 49983) after
	// verifying e2b-traffic-access-token.
	PortHandler func(w http.ResponseWriter, r *http.Request, sb *Sandbox, port int)
}

// Request is one recorded call.
type Request struct {
	Method         string
	Path           string
	RequestID      string
	IdempotencyKey string
	SandboxHeader  string // E2b-Sandbox-Id (envd calls)
	Body           string
}

// Sandbox is the fake's view of one sandbox.
type Sandbox struct {
	ID                 string
	TemplateID         string
	Hostname           string
	State              string // running | paused
	StartedAt          time.Time
	EndAt              time.Time
	CPU                int
	MemoryMB           int
	Metadata           map[string]string
	AutoPause          bool
	AutoMemory         bool
	Retention          time.Duration
	PausedAt           time.Time
	PauseMode          string
	AccessToken        string
	TrafficAccessToken string
	DesktopRunning     bool
	Dir                string
	Execs              [][]string
	procs              []*exec.Cmd
	nextPTY            uint32
	ptys               map[uint32]*fakePTY
}

// Server is a running fake endpoint.
type Server struct {
	*httptest.Server
	opts Options

	mu        sync.Mutex
	seq       int
	sandboxes map[string]*Sandbox
	idem      map[string]string // idempotency key → sandbox id
	snapshots map[string]string // snapshot key (snapshotKey) → template it came from
	builds    map[string]int    // named snapshot id → builds taken (a rebuild replaces in place)
	requests  []Request
	failNext  map[string][]int // route key → statuses to return next
	down      bool
	stop      chan struct{}
}

// New starts a fake endpoint. Close it with Close().
func New(opts Options) *Server {
	if opts.TickEvery <= 0 {
		opts.TickEvery = 50 * time.Millisecond
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.Exec == ExecSpawn && opts.Root == "" {
		opts.Root, _ = os.MkdirTemp("", "e2btest-")
	}
	tmpls := map[string]TemplateMeta{}
	for k, v := range opts.Templates {
		tmpls[strings.ToLower(strings.TrimSpace(k))] = v
	}
	opts.Templates = tmpls
	s := &Server{opts: opts, sandboxes: map[string]*Sandbox{}, idem: map[string]string{}, snapshots: map[string]string{},
		builds: map[string]int{}, failNext: map[string][]int{}, stop: make(chan struct{})}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	go s.loop()
	return s
}

// Close stops the server and every spawned process.
func (s *Server) Close() {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	s.mu.Lock()
	for _, sb := range s.sandboxes {
		killProcs(sb)
	}
	s.mu.Unlock()
	s.Server.Close()
	if s.opts.Exec == ExecSpawn && strings.Contains(s.opts.Root, "e2btest-") {
		_ = os.RemoveAll(s.opts.Root)
	}
}

// SetDown makes every call fail with a connection-level error (503 with no body), simulating an
// unreachable service.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	s.down = down
	s.mu.Unlock()
}

// FailNext makes the next calls to route ("POST /v2/sandboxes", "POST /sandboxes/*/pause", ...)
// answer the given statuses, in order.
func (s *Server) FailNext(route string, statuses ...int) {
	s.mu.Lock()
	s.failNext[route] = append(s.failNext[route], statuses...)
	s.mu.Unlock()
}

// Requests returns every recorded request.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// Sandbox returns a copy of one sandbox (nil when unknown/killed).
func (s *Server) Sandbox(id string) *Sandbox {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		return nil
	}
	cp := *sb
	cp.procs = nil
	return &cp
}

// Sandboxes returns ids of live sandboxes.
func (s *Server) Sandboxes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id := range s.sandboxes {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Snapshots returns the stored snapshots as normalized ids ("ns/name:tag", "snap-N:default").
func (s *Server) Snapshots() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id := range s.snapshots {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Inject adds a sandbox the caller did not create (orphan tests).
func (s *Server) Inject(id string, metadata map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Clock()
	s.sandboxes[id] = &Sandbox{ID: id, TemplateID: "base", State: "running", StartedAt: now, EndAt: now.Add(time.Hour), Metadata: metadata, AccessToken: "tok-" + id}
}

// Expire sets a sandbox's end time to now (the timeout fires on the next tick).
func (s *Server) Expire(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sb, ok := s.sandboxes[id]; ok {
		sb.EndAt = s.opts.Clock().Add(-time.Millisecond)
	}
}

// Forget drops a sandbox without a trace (the provider lost it).
func (s *Server) Forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sb, ok := s.sandboxes[id]; ok {
		killProcs(sb)
		delete(s.sandboxes, id)
	}
}

func (s *Server) loop() {
	t := time.NewTicker(s.opts.TickEvery)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.tick()
		}
	}
}

func (s *Server) tick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Clock()
	for id, sb := range s.sandboxes {
		switch sb.State {
		case "running":
			if !sb.EndAt.IsZero() && now.After(sb.EndAt) {
				if sb.AutoPause && !s.opts.NoPause {
					s.pauseLocked(sb, now)
				} else {
					killProcs(sb)
					delete(s.sandboxes, id)
				}
			}
		case "paused":
			if sb.Retention > 0 && now.Sub(sb.PausedAt) > sb.Retention {
				delete(s.sandboxes, id)
			}
		}
	}
}

func (s *Server) pauseLocked(sb *Sandbox, now time.Time) {
	sb.State = "paused"
	sb.PausedAt = now
	sb.PauseMode = "full"
	if s.opts.FSOnly || !sb.AutoMemory {
		sb.PauseMode = "filesystem"
	}
	killProcs(sb)
}

func killProcs(sb *Sandbox) {
	for _, c := range sb.procs {
		if c.Process != nil {
			_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		}
	}
	sb.procs = nil
	for _, p := range sb.ptys {
		p.terminate(137, "signal: killed")
	}
	sb.ptys = nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Request-Id", "fake-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func apiErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"code": status, "message": msg})
}

func routeKey(method, path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if i > 0 && (parts[i-1] == "sandboxes" || parts[i-1] == "templates") && p != "" {
			parts[i] = "*"
		}
	}
	return method + " /" + strings.Join(parts, "/")
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	// Non-envd sandbox port routing (e.g. port 6080 VNC websocket): enforce e2b-traffic-access-token
	// before upgrading/forwarding, matching e2bd's proxySandbox behavior.
	if portHdr := strings.TrimSpace(r.Header.Get("E2b-Sandbox-Port")); portHdr != "" && portHdr != "49983" {
		s.proxyPort(w, r, portHdr)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.Path, RequestID: r.Header.Get("X-Request-Id"),
		IdempotencyKey: r.Header.Get("Idempotency-Key"), SandboxHeader: r.Header.Get("E2b-Sandbox-Id"), Body: string(body)})
	down := s.down
	key := routeKey(r.Method, r.URL.Path)
	var forced int
	if q := s.failNext[key]; len(q) > 0 {
		forced, s.failNext[key] = q[0], q[1:]
	}
	s.mu.Unlock()
	if down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if forced != 0 {
		apiErr(w, forced, "forced failure")
		return
	}
	// envd (header-routed through the same server).
	if strings.HasPrefix(r.URL.Path, "/process.Process/") {
		s.envd(w, r, body)
		return
	}
	if r.URL.Path == "/health" {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "keepsPaused": !s.opts.DeletesPaused})
		return
	}
	if s.opts.APIKey != "" && r.Header.Get("X-API-KEY") != s.opts.APIKey {
		apiErr(w, http.StatusUnauthorized, "invalid API key")
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v2/sandboxes":
		s.create(w, r, body)
	case r.Method == http.MethodGet && r.URL.Path == "/v2/sandboxes":
		s.list(w, r)
	case len(parts) == 2 && parts[0] == "sandboxes" && r.Method == http.MethodGet:
		s.get(w, parts[1])
	case len(parts) == 2 && parts[0] == "sandboxes" && r.Method == http.MethodDelete:
		s.kill(w, parts[1])
	case len(parts) == 3 && parts[0] == "sandboxes" && parts[2] == "timeout" && r.Method == http.MethodPost:
		s.timeout(w, parts[1], body)
	case len(parts) == 3 && parts[0] == "sandboxes" && parts[2] == "pause" && r.Method == http.MethodPost:
		if s.opts.NoPause {
			apiErr(w, http.StatusNotFound, "not found")
			return
		}
		s.pause(w, parts[1], body)
	case len(parts) == 4 && parts[0] == "v2" && parts[1] == "sandboxes" && parts[3] == "connect" && r.Method == http.MethodPost:
		s.connect(w, parts[2], body)
	case len(parts) == 3 && parts[0] == "sandboxes" && parts[2] == "snapshots" && r.Method == http.MethodPost:
		if s.opts.NoSnapshots {
			apiErr(w, http.StatusNotFound, "not found")
			return
		}
		s.snapshot(w, parts[1], body)
	case r.Method == http.MethodGet && r.URL.Path == "/snapshots":
		s.listSnapshots(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/templates/aliases/") && len(r.URL.Path) > len("/templates/aliases/"):
		s.templateAlias(w, strings.TrimPrefix(r.URL.Path, "/templates/aliases/"))
	case r.Method == http.MethodDelete && r.URL.Path == "/templates/tags":
		s.deleteTags(w, body)
	case len(parts) >= 2 && len(parts) <= 3 && parts[0] == "templates" && r.Method == http.MethodDelete:
		s.deleteSnapshot(w, strings.TrimPrefix(r.URL.Path, "/templates/"))
	case len(parts) == 3 && parts[0] == "sandboxes" && parts[2] == "metrics" && r.Method == http.MethodGet:
		s.metrics(w, parts[1])
	case len(parts) == 4 && parts[0] == "v2" && parts[1] == "sandboxes" && parts[3] == "logs":
		writeJSON(w, http.StatusOK, map[string]any{"logs": []any{}})
	default:
		apiErr(w, http.StatusNotFound, "no route "+r.Method+" "+r.URL.Path)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
