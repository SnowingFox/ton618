// Package e2btest is a fake E2B-compatible endpoint: the REST control plane ton618 uses plus
// envd's process.Process/Start (Connect-RPC, JSON codec). It backs the e2b provider's tests and
// the local smoke mode, and doubles as the contract suite for E2B-compatible services.
//
// The fake keeps sandboxes in memory, enforces the timeout (pause or kill on its own, like
// E2B's evictor), records every request (with X-Request-Id), and can be told to fail. With
// Exec=Spawn, envd Start runs the command for real in a per-sandbox temp dir.
package e2btest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
	Capabilities *TemplateCapabilities `json:"capabilities,omitempty"`
}

// Options configure a Server.
type Options struct {
	APIKey string
	Exec   ExecMode
	// FSOnly: pause and snapshots keep no memory (pauseMode "filesystem"), like a
	// container-backed endpoint.
	FSOnly bool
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
	ID          string
	TemplateID  string
	Hostname    string
	State       string // running | paused
	StartedAt   time.Time
	EndAt       time.Time
	CPU         int
	MemoryMB    int
	Metadata    map[string]string
	AutoPause   bool
	AutoMemory  bool
	Retention   time.Duration
	PausedAt           time.Time
	PauseMode          string
	AccessToken        string
	TrafficAccessToken string
	DesktopRunning     bool
	Dir                string
	Execs       [][]string
	procs       []*exec.Cmd
	nextPTY     uint32
	ptys        map[uint32]*fakePTY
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
		w.WriteHeader(http.StatusNoContent)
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
	case len(parts) == 3 && parts[0] == "templates" && parts[1] == "aliases" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"templateID": parts[2],
			"public":     false,
			"capabilities": map[string]any{
				"desktop":     s.opts.Desktop,
				"desktopPort": 6080,
			},
		})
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

type createReq struct {
	TemplateID             string            `json:"templateID"`
	Timeout                int               `json:"timeout"`
	CPUCount               int               `json:"cpuCount"`
	MemoryMB               int               `json:"memoryMB"`
	AutoPause              bool              `json:"autoPause"`
	AutoPauseMemory        *bool             `json:"autoPauseMemory"`
	PausedRetentionSeconds int64             `json:"pausedRetentionSeconds"`
	Metadata               map[string]string `json:"metadata"`
}

func (s *Server) detail(sb *Sandbox) map[string]any {
	out := map[string]any{
		"templateID": sb.TemplateID, "sandboxID": sb.ID, "clientID": "fake", "startedAt": sb.StartedAt.UTC().Format(time.RFC3339Nano),
		"endAt": sb.EndAt.UTC().Format(time.RFC3339Nano), "cpuCount": sb.CPU, "memoryMB": sb.MemoryMB, "diskSizeMB": 40960,
		"state": sb.State, "envdVersion": "0.5.0", "metadata": sb.Metadata, "envdAccessToken": sb.AccessToken,
		"trafficAccessToken": sb.TrafficAccessToken,
		"pausedRetentionSeconds": nil, "expiresAt": nil,
	}
	if sb.State == "paused" {
		out["pauseMode"] = sb.PauseMode
	}
	return out
}

func (s *Server) create(w http.ResponseWriter, r *http.Request, body []byte) {
	var req createReq
	if err := json.Unmarshal(body, &req); err != nil || req.TemplateID == "" {
		apiErr(w, http.StatusBadRequest, "templateID is required")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if k := r.Header.Get("Idempotency-Key"); k != "" {
		if id, ok := s.idem[k]; ok {
			if sb, ok := s.sandboxes[id]; ok {
				writeJSON(w, http.StatusCreated, s.created(sb))
				return
			}
		}
	}
	if _, ok := s.snapshots[snapshotKey(req.TemplateID)]; ok {
		// Starting from a snapshot works like a template.
	} else if strings.HasPrefix(req.TemplateID, "snap-") || strings.Contains(req.TemplateID, "/") || strings.Contains(req.TemplateID, ":") {
		apiErr(w, http.StatusNotFound, "template '"+req.TemplateID+"' not found")
		return
	}
	s.seq++
	now := s.opts.Clock()
	id := fmt.Sprintf("fk%05d%s", s.seq, strconv.FormatInt(now.UnixNano()%1e6, 36))
	mem := true
	if req.AutoPauseMemory != nil {
		mem = *req.AutoPauseMemory
	}
	hostname := strings.ToLower(strings.TrimSpace(req.Metadata["ton618.hostname"]))
	if hostname == "" {
		hostname = "cloud"
	}
	sb := &Sandbox{ID: id, TemplateID: req.TemplateID, Hostname: hostname, State: "running", StartedAt: now,
		EndAt: now.Add(time.Duration(maxInt(req.Timeout, 1)) * time.Second), CPU: maxInt(req.CPUCount, 2), MemoryMB: maxInt(req.MemoryMB, 512),
		Metadata: req.Metadata, AutoPause: req.AutoPause, AutoMemory: mem, Retention: time.Duration(req.PausedRetentionSeconds) * time.Second,
		AccessToken: "envd-" + id, TrafficAccessToken: "traffic-" + id}
	if s.opts.Exec == ExecSpawn {
		sb.Dir = filepath.Join(s.opts.Root, id)
		_ = os.MkdirAll(filepath.Join(sb.Dir, "workspace"), 0o755)
		_ = os.MkdirAll(filepath.Join(sb.Dir, "home"), 0o755)
	}
	s.sandboxes[id] = sb
	if k := r.Header.Get("Idempotency-Key"); k != "" {
		s.idem[k] = id
	}
	writeJSON(w, http.StatusCreated, s.created(sb))
}

func (s *Server) created(sb *Sandbox) map[string]any {
	return map[string]any{"templateID": sb.TemplateID, "sandboxID": sb.ID, "clientID": "fake", "envdVersion": "0.5.0",
		"envdAccessToken": sb.AccessToken, "trafficAccessToken": sb.TrafficAccessToken, "cpuCount": sb.CPU, "memoryMB": sb.MemoryMB}
}

func (s *Server) proxyPort(w http.ResponseWriter, r *http.Request, portHdr string) {
	id := strings.TrimSpace(r.Header.Get("E2b-Sandbox-Id"))
	port, err := strconv.Atoi(portHdr)
	if id == "" || err != nil || port <= 0 || port > 65535 {
		apiErr(w, http.StatusBadRequest, "invalid sandbox id or port")
		return
	}
	s.mu.Lock()
	sb, ok := s.sandboxes[id]
	var cp Sandbox
	if ok {
		cp = *sb
		cp.procs = nil
	}
	down := s.down
	s.mu.Unlock()
	if down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !ok || cp.State != "running" {
		apiErr(w, http.StatusBadGateway, "sandbox not found or not running")
		return
	}
	if cp.TrafficAccessToken != "" && r.Header.Get("e2b-traffic-access-token") != cp.TrafficAccessToken {
		apiErr(w, http.StatusForbidden, "Missing or invalid traffic access token (header e2b-traffic-access-token)")
		return
	}
	if s.opts.PortHandler == nil {
		apiErr(w, http.StatusBadGateway, "port is not open")
		return
	}
	s.opts.PortHandler(w, r, &cp, port)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	filter := map[string]string{}
	if m := r.URL.Query().Get("metadata"); m != "" {
		for _, kv := range strings.Split(m, "&") {
			if k, v, ok := strings.Cut(kv, "="); ok {
				filter[k] = v
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []map[string]any{}
	ids := make([]string, 0, len(s.sandboxes))
	for id := range s.sandboxes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		sb := s.sandboxes[id]
		ok := true
		for k, v := range filter {
			if sb.Metadata[k] != v {
				ok = false
			}
		}
		if ok {
			out = append(out, s.detail(sb))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) get(w http.ResponseWriter, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		apiErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	writeJSON(w, http.StatusOK, s.detail(sb))
}

func (s *Server) kill(w http.ResponseWriter, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		apiErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	killProcs(sb)
	delete(s.sandboxes, id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) timeout(w http.ResponseWriter, id string, body []byte) {
	var req struct {
		Timeout int `json:"timeout"`
	}
	_ = json.Unmarshal(body, &req)
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		apiErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	if sb.State != "running" {
		apiErr(w, http.StatusConflict, "sandbox is "+sb.State)
		return
	}
	sb.EndAt = s.opts.Clock().Add(time.Duration(req.Timeout) * time.Second)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pause(w http.ResponseWriter, id string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		apiErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	if sb.State == "paused" {
		apiErr(w, http.StatusConflict, "already paused")
		return
	}
	var req struct {
		Memory *bool `json:"memory"`
	}
	_ = json.Unmarshal(body, &req)
	s.pauseLocked(sb, s.opts.Clock())
	if req.Memory != nil && !*req.Memory {
		sb.PauseMode = "filesystem"
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) connect(w http.ResponseWriter, id string, body []byte) {
	var req struct {
		Timeout int `json:"timeout"`
	}
	_ = json.Unmarshal(body, &req)
	if req.Timeout <= 0 {
		req.Timeout = 300
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		apiErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	now := s.opts.Clock()
	status := http.StatusOK
	if sb.State == "paused" {
		sb.State = "running"
		sb.StartedAt = now
		sb.PausedAt = time.Time{}
		sb.EndAt = now.Add(time.Duration(req.Timeout) * time.Second)
		status = http.StatusCreated
	} else if end := now.Add(time.Duration(req.Timeout) * time.Second); end.After(sb.EndAt) {
		sb.EndAt = end // connect only extends
	}
	writeJSON(w, status, s.created(sb))
}

// SnapshotNamespace is the team namespace named snapshots live in (E2B: the team slug).
const SnapshotNamespace = "sandbox"

// snapshotKey normalizes a snapshot ref ("[ns/]name[:tag]", tag default "default") to the id
// the fake stores: "ns/name:tag" for named snapshots, "<id>:default" for unnamed ones.
func snapshotKey(ref string) string {
	ident, tag, hasTag := strings.Cut(strings.ToLower(strings.TrimSpace(ref)), ":")
	if !hasTag || tag == "" {
		tag = "default"
	}
	if strings.HasPrefix(ident, "snap-") {
		return ident + ":" + tag
	}
	if !strings.Contains(ident, "/") {
		ident = SnapshotNamespace + "/" + ident
	}
	return ident + ":" + tag
}

// snapshot is POST /sandboxes/{id}/snapshots. Named snapshots follow E2B: the id is
// "<namespace>/<name>:<tag>", the same name and tag again replaces the build under the same id,
// and other tags of the name coexist.
func (s *Server) snapshot(w http.ResponseWriter, id string, body []byte) {
	var req struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(body, &req)
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		apiErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	s.seq++
	var snapID string
	var names []string
	if req.Name != "" {
		ident, tag, hasTag := strings.Cut(strings.ToLower(req.Name), ":")
		if !hasTag || tag == "" {
			tag = "default"
		}
		if i := strings.LastIndex(ident, "/"); i >= 0 {
			if ident[:i] != SnapshotNamespace {
				apiErr(w, http.StatusBadRequest, "Invalid name: namespace must be '"+SnapshotNamespace+"'")
				return
			}
			ident = ident[i+1:]
		}
		full := SnapshotNamespace + "/" + ident
		snapID, names = full+":"+tag, []string{full}
		s.builds[snapID]++
	} else {
		snapID = fmt.Sprintf("snap-%d", s.seq)
	}
	s.snapshots[snapshotKey(snapID)] = sb.TemplateID
	writeJSON(w, http.StatusCreated, map[string]any{"snapshotID": snapID, "names": names})
}

// SetTemplate updates or removes a template alias served by GET /templates/aliases/{alias} (tests).
func (s *Server) SetTemplate(alias string, meta *TemplateMeta) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(alias))
	if meta == nil {
		delete(s.opts.Templates, key)
		return
	}
	if s.opts.Templates == nil {
		s.opts.Templates = map[string]TemplateMeta{}
	}
	s.opts.Templates[key] = *meta
}

func (s *Server) templateAlias(w http.ResponseWriter, alias string) {
	key := strings.ToLower(strings.TrimSpace(alias))
	s.mu.Lock()
	meta, ok := s.opts.Templates[key]
	s.mu.Unlock()
	if ok {
		out := map[string]any{"templateID": key, "public": false}
		if meta.OS != "" {
			out["os"] = meta.OS
		}
		if meta.Capabilities != nil {
			out["capabilities"] = meta.Capabilities
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	apiErr(w, http.StatusNotFound, "template alias '"+alias+"' not found")
}

func (s *Server) listSnapshots(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := r.URL.Query().Get("name")
	out := []map[string]any{}
	for id := range s.snapshots {
		if name == "" || strings.Contains(id, name) {
			out = append(out, map[string]any{"snapshotID": id, "names": []string{id}})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// deleteSnapshot is DELETE /templates/{id}: the template with every tag of its name.
func (s *Server) deleteSnapshot(w http.ResponseWriter, ref string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := snapshotKey(ref)
	base, _, _ := strings.Cut(key, ":")
	found := false
	for id := range s.snapshots {
		if b, _, _ := strings.Cut(id, ":"); b == base {
			delete(s.snapshots, id)
			found = true
		}
	}
	if !found {
		apiErr(w, http.StatusNotFound, "template '"+ref+"' not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteTags is DELETE /templates/tags {name, tags}: only those tags of the name.
func (s *Server) deleteTags(w http.ResponseWriter, body []byte) {
	if s.opts.NoTagDelete {
		apiErr(w, http.StatusNotFound, "no route DELETE /templates/tags")
		return
	}
	var req struct {
		Name string   `json:"name"`
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Name == "" || len(req.Tags) == 0 {
		apiErr(w, http.StatusBadRequest, "name and tags are required")
		return
	}
	if strings.Contains(req.Name, ":") {
		apiErr(w, http.StatusBadRequest, "Template name should not contain a tag, use the 'tags' field instead")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found := false
	for _, t := range req.Tags {
		key := snapshotKey(req.Name + ":" + t)
		if _, ok := s.snapshots[key]; ok {
			delete(s.snapshots, key)
			found = true
		}
	}
	if !found {
		apiErr(w, http.StatusNotFound, "template '"+req.Name+"' not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) metrics(w http.ResponseWriter, id string) {
	s.mu.Lock()
	_, ok := s.sandboxes[id]
	s.mu.Unlock()
	if !ok {
		apiErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	now := s.opts.Clock().Unix()
	writeJSON(w, http.StatusOK, []map[string]any{{"timestampUnix": now, "cpuCount": 4, "cpuUsedPct": 12.5, "memUsed": 1 << 30,
		"memTotal": 8 << 30, "memCache": 0, "diskUsed": 2 << 30, "diskTotal": 40 << 30}})
}

// --- envd ---

type startReq struct {
	Process struct {
		Cmd  string            `json:"cmd"`
		Args []string          `json:"args"`
		Envs map[string]string `json:"envs"`
		Cwd  string            `json:"cwd"`
	} `json:"process"`
	PTY *struct {
		Size struct {
			Cols uint32 `json:"cols"`
			Rows uint32 `json:"rows"`
		} `json:"size"`
	} `json:"pty,omitempty"`
	Tag string `json:"tag,omitempty"`
}

type selectorWire struct {
	PID uint32 `json:"pid"`
	Tag string `json:"tag"`
}

type ptyChunk struct {
	data     []byte
	ended    bool
	exitCode int
	status   string
}

type fakePTY struct {
	pid        uint32
	tag        string
	cwd        string
	cols       uint32
	rows       uint32
	envs       map[string]string
	mu         sync.Mutex
	closed     bool
	exitCode   int
	exitStatus string
	lineBuf    string
	subs       map[chan ptyChunk]struct{}
	resizes    [][2]uint32
}

func newFakePTY(pid uint32, tag, cwd string, cols, rows uint32, envs map[string]string) *fakePTY {
	if cwd == "" {
		cwd = "/workspace"
	}
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	cp := map[string]string{}
	for k, v := range envs {
		cp[k] = v
	}
	return &fakePTY{pid: pid, tag: tag, cwd: cwd, cols: cols, rows: rows, envs: cp, subs: map[chan ptyChunk]struct{}{}}
}

func (p *fakePTY) prompt() string {
	return fmt.Sprintf("\x1b]0;user@cloud: %s\x07\x1b[32muser@cloud\x1b[0m:\x1b[34m%s\x1b[0m$ ", p.cwd, p.cwd)
}

func (p *fakePTY) subscribe() (chan ptyChunk, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, false
	}
	ch := make(chan ptyChunk, 64)
	p.subs[ch] = struct{}{}
	return ch, true
}

func (p *fakePTY) unsubscribe(ch chan ptyChunk) {
	p.mu.Lock()
	delete(p.subs, ch)
	p.mu.Unlock()
}

func (p *fakePTY) broadcastLocked(c ptyChunk) {
	for ch := range p.subs {
		select {
		case ch <- c:
		default:
		}
	}
}

func (p *fakePTY) resize(cols, rows uint32) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.cols, p.rows = cols, rows
	p.resizes = append(p.resizes, [2]uint32{cols, rows})
	return true
}

func (p *fakePTY) terminate(code int, status string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	p.exitCode = code
	p.exitStatus = status
	p.broadcastLocked(ptyChunk{ended: true, exitCode: code, status: status})
}

func (p *fakePTY) feed(input []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	var out bytes.Buffer
	for _, b := range input {
		switch b {
		case 0x03: // Ctrl+C
			p.lineBuf = ""
			out.WriteString("^C\r\n" + p.prompt())
		case 0x04: // Ctrl+D
			if p.lineBuf == "" {
				out.WriteString("exit\r\n")
				if out.Len() > 0 {
					p.broadcastLocked(ptyChunk{data: append([]byte(nil), out.Bytes()...)})
					out.Reset()
				}
				p.closed = true
				p.exitCode = 0
				p.exitStatus = "exit status 0"
				p.broadcastLocked(ptyChunk{ended: true, exitCode: 0, status: "exit status 0"})
				return true
			}
		case 0x7f, 0x08: // Backspace
			if len(p.lineBuf) > 0 {
				p.lineBuf = p.lineBuf[:len(p.lineBuf)-1]
				out.WriteString("\b \b")
			}
		case '\r', '\n':
			out.WriteString("\r\n")
			cmd := strings.TrimSpace(p.lineBuf)
			p.lineBuf = ""
			if cmd != "" {
				if exited, code := p.runBuiltinLocked(cmd, &out); exited {
					if out.Len() > 0 {
						p.broadcastLocked(ptyChunk{data: append([]byte(nil), out.Bytes()...)})
						out.Reset()
					}
					p.closed = true
					p.exitCode = code
					p.exitStatus = fmt.Sprintf("exit status %d", code)
					p.broadcastLocked(ptyChunk{ended: true, exitCode: code, status: p.exitStatus})
					return true
				}
			}
			out.WriteString(p.prompt())
		default:
			p.lineBuf += string(b)
			out.WriteByte(b)
		}
	}
	if out.Len() > 0 {
		p.broadcastLocked(ptyChunk{data: append([]byte(nil), out.Bytes()...)})
	}
	return true
}

func (p *fakePTY) runBuiltinLocked(cmd string, out *bytes.Buffer) (exited bool, code int) {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return false, 0
	}
	switch fields[0] {
	case "pwd":
		out.WriteString(p.cwd + "\r\n")
	case "cd":
		if len(fields) == 1 || fields[1] == "~" {
			p.cwd = "/home/user"
		} else if strings.HasPrefix(fields[1], "/") {
			p.cwd = filepath.Clean(fields[1])
		} else {
			p.cwd = filepath.Clean(filepath.Join(p.cwd, fields[1]))
		}
	case "echo":
		rest := strings.TrimSpace(strings.TrimPrefix(cmd, "echo"))
		if strings.HasPrefix(rest, "$") && len(fields) == 2 {
			out.WriteString(p.envs[strings.TrimPrefix(rest, "$")] + "\r\n")
		} else {
			out.WriteString(rest + "\r\n")
		}
	case "stty":
		if len(fields) > 1 && fields[1] == "size" {
			fmt.Fprintf(out, "%d %d\r\n", p.rows, p.cols)
		}
	case "ls", "ll":
		out.WriteString("README.md  package.json  src/\r\n")
	case "exit":
		c := 0
		if len(fields) > 1 {
			c, _ = strconv.Atoi(fields[1])
		}
		return true, c
	default:
		out.WriteString("ok: " + cmd + "\r\n")
	}
	return false, 0
}

// PTYResizes returns all (cols, rows) resizes recorded on a fake PTY (tests).
func (s *Server) PTYResizes(sandboxID string, pid uint32) [][2]uint32 {
	s.mu.Lock()
	sb := s.sandboxes[sandboxID]
	var p *fakePTY
	if sb != nil && sb.ptys != nil {
		p = sb.ptys[pid]
	}
	s.mu.Unlock()
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][2]uint32(nil), p.resizes...)
}

// PTYAlive reports whether a fake PTY process is still running (tests).
func (s *Server) PTYAlive(sandboxID string, pid uint32) bool {
	s.mu.Lock()
	sb := s.sandboxes[sandboxID]
	var p *fakePTY
	if sb != nil && sb.ptys != nil {
		p = sb.ptys[pid]
	}
	s.mu.Unlock()
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.closed
}

func (s *Server) findPTYLocked(sb *Sandbox, sel selectorWire) *fakePTY {
	if sb == nil || sb.ptys == nil {
		return nil
	}
	if sel.PID != 0 {
		return sb.ptys[sel.PID]
	}
	if sel.Tag != "" {
		for _, p := range sb.ptys {
			if p.tag == sel.Tag {
				return p
			}
		}
	}
	return nil
}

func frame(flags byte, v any) []byte {
	b, _ := json.Marshal(v)
	out := make([]byte, 5+len(b))
	out[0] = flags
	binary.BigEndian.PutUint32(out[1:5], uint32(len(b)))
	copy(out[5:], b)
	return out
}

func (s *Server) envd(w http.ResponseWriter, r *http.Request, body []byte) {
	id := r.Header.Get("E2b-Sandbox-Id")
	if id == "" {
		// host routing: 49983-<id>.<domain>
		host := r.Host
		if i := strings.Index(host, "-"); i > 0 {
			rest := host[i+1:]
			if j := strings.Index(rest, "."); j > 0 {
				id = rest[:j]
			}
		}
	}
	s.mu.Lock()
	sb, ok := s.sandboxes[id]
	var tok string
	if ok {
		tok = sb.AccessToken
	}
	s.mu.Unlock()
	if !ok {
		http.Error(w, "sandbox not found", http.StatusNotFound)
		return
	}
	if r.Header.Get("X-Access-Token") != tok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/process.Process/Start":
		s.envdStart(w, r, id, body)
	case "/process.Process/Connect":
		s.envdConnect(w, r, id, body)
	case "/process.Process/SendInput":
		s.envdSendInput(w, id, body)
	case "/process.Process/Update":
		s.envdUpdate(w, id, body)
	case "/process.Process/SendSignal":
		s.envdSendSignal(w, id, body)
	default:
		http.Error(w, "unimplemented", http.StatusNotImplemented)
	}
}

func (s *Server) envdStart(w http.ResponseWriter, r *http.Request, id string, body []byte) {
	if len(body) < 5 {
		http.Error(w, "bad envelope", http.StatusBadRequest)
		return
	}
	var req startReq
	if err := json.Unmarshal(body[5:], &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	argv := append([]string{req.Process.Cmd}, req.Process.Args...)
	s.mu.Lock()
	sb, ok := s.sandboxes[id]
	if ok {
		sb.Execs = append(sb.Execs, argv)
	}
	if ok && req.PTY != nil {
		if sb.ptys == nil {
			sb.ptys = map[uint32]*fakePTY{}
		}
		if sb.nextPTY == 0 {
			sb.nextPTY = 1000
		}
		sb.nextPTY++
		pid := sb.nextPTY
		p := newFakePTY(pid, req.Tag, req.Process.Cwd, req.PTY.Size.Cols, req.PTY.Size.Rows, req.Process.Envs)
		sb.ptys[pid] = p
		s.mu.Unlock()
		s.streamFakePTY(w, r, p, true)
		return
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/connect+json")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	write := func(b []byte) {
		_, _ = w.Write(b)
		if fl != nil {
			fl.Flush()
		}
	}
	if s.opts.Exec != ExecSpawn {
		write(frame(0, map[string]any{"event": map[string]any{"start": map[string]any{"pid": 4242}}}))
		if req.Process.Cmd == "/usr/local/bin/ton618-desktop" {
			sub := ""
			if len(req.Process.Args) > 0 {
				sub = req.Process.Args[0]
			}
			if !s.opts.Desktop {
				write(frame(0, map[string]any{"event": map[string]any{"data": map[string]any{"stderr": base64.StdEncoding.EncodeToString([]byte("/usr/local/bin/ton618-desktop: No such file or directory\n"))}}}))
				write(frame(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 127, "exited": true, "status": "exit status 127"}}}))
				write(frame(2, map[string]any{}))
				return
			}
			s.mu.Lock()
			running := false
			if sb, ok := s.sandboxes[id]; ok {
				if sub == "start" {
					sb.DesktopRunning = true
				} else if sub == "stop" {
					sb.DesktopRunning = false
				}
				running = sb.DesktopRunning
			}
			s.mu.Unlock()
			if sub == "status" && !running {
				write(frame(0, map[string]any{"event": map[string]any{"data": map[string]any{"stdout": base64.StdEncoding.EncodeToString([]byte(`{"running":false,"wsPort":6080,"wsPath":"/websockify"}` + "\n"))}}}))
				write(frame(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 1, "exited": true, "status": "exit status 1"}}}))
				write(frame(2, map[string]any{}))
				return
			}
			out := `{"running":true,"display":":1","vncPort":5900,"wsPort":6080,"wsPath":"/websockify","width":1440,"height":900}` + "\n"
			if sub == "resize" {
				if !running {
					write(frame(0, map[string]any{"event": map[string]any{"data": map[string]any{"stderr": base64.StdEncoding.EncodeToString([]byte("desktop is not running\n"))}}}))
					write(frame(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 1, "exited": true, "status": "exit status 1"}}}))
					write(frame(2, map[string]any{}))
					return
				}
				w, h := 1440, 900
				if len(req.Process.Args) >= 2 {
					if ws, hs, ok := strings.Cut(req.Process.Args[1], "x"); ok {
						if wi, err := strconv.Atoi(ws); err == nil && wi > 0 {
							w = wi
						}
						if hi, err := strconv.Atoi(hs); err == nil && hi > 0 {
							h = hi
						}
					}
				}
				out = fmt.Sprintf(`{"running":true,"display":":1","vncPort":5900,"wsPort":6080,"wsPath":"/websockify","width":%d,"height":%d}`, w, h) + "\n"
			}
			write(frame(0, map[string]any{"event": map[string]any{"data": map[string]any{"stdout": base64.StdEncoding.EncodeToString([]byte(out))}}}))
		}
		write(frame(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true, "status": "exit status 0"}}}))
		write(frame(2, map[string]any{}))
		return
	}
	s.spawn(r.Context(), id, req, write)
}

func (s *Server) envdConnect(w http.ResponseWriter, r *http.Request, id string, body []byte) {
	if len(body) < 5 {
		http.Error(w, "bad envelope", http.StatusBadRequest)
		return
	}
	var req struct {
		Process selectorWire `json:"process"`
	}
	if err := json.Unmarshal(body[5:], &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	p := s.findPTYLocked(s.sandboxes[id], req.Process)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/connect+json")
	w.WriteHeader(http.StatusOK)
	if p == nil {
		_, _ = w.Write(frame(2, map[string]any{"error": map[string]any{"code": "not_found", "message": "process not found"}}))
		return
	}
	s.streamFakePTY(w, r, p, false)
}

func (s *Server) streamFakePTY(w http.ResponseWriter, r *http.Request, p *fakePTY, sendPrompt bool) {
	ch, ok := p.subscribe()
	fl, _ := w.(http.Flusher)
	write := func(b []byte) {
		_, _ = w.Write(b)
		if fl != nil {
			fl.Flush()
		}
	}
	if sendPrompt {
		w.Header().Set("Content-Type", "application/connect+json")
		w.WriteHeader(http.StatusOK)
	}
	if !ok {
		write(frame(2, map[string]any{"error": map[string]any{"code": "not_found", "message": "process already exited"}}))
		return
	}
	defer p.unsubscribe(ch)
	write(frame(0, map[string]any{"event": map[string]any{"start": map[string]any{"pid": p.pid}}}))
	if sendPrompt {
		p.mu.Lock()
		pr := p.prompt()
		p.mu.Unlock()
		write(frame(0, map[string]any{"event": map[string]any{"data": map[string]any{"pty": base64.StdEncoding.EncodeToString([]byte(pr))}}}))
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case c := <-ch:
			if len(c.data) > 0 {
				write(frame(0, map[string]any{"event": map[string]any{"data": map[string]any{"pty": base64.StdEncoding.EncodeToString(c.data)}}}))
			}
			if c.ended {
				write(frame(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": c.exitCode, "exited": true, "status": c.status}}}))
				write(frame(2, map[string]any{}))
				return
			}
		}
	}
}

func (s *Server) envdSendInput(w http.ResponseWriter, id string, body []byte) {
	var req struct {
		Process selectorWire `json:"process"`
		Input   struct {
			PTY   string `json:"pty"`
			Stdin string `json:"stdin"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": err.Error()})
		return
	}
	s.mu.Lock()
	p := s.findPTYLocked(s.sandboxes[id], req.Process)
	s.mu.Unlock()
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "process not found"})
		return
	}
	rawStr := req.Input.PTY
	if rawStr == "" {
		rawStr = req.Input.Stdin
	}
	raw, err := base64.StdEncoding.DecodeString(rawStr)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "invalid base64"})
		return
	}
	if !p.feed(raw) {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "process already exited"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) envdUpdate(w http.ResponseWriter, id string, body []byte) {
	var req struct {
		Process selectorWire `json:"process"`
		PTY     *struct {
			Size struct {
				Cols uint32 `json:"cols"`
				Rows uint32 `json:"rows"`
			} `json:"size"`
		} `json:"pty"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": err.Error()})
		return
	}
	s.mu.Lock()
	p := s.findPTYLocked(s.sandboxes[id], req.Process)
	s.mu.Unlock()
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "process not found"})
		return
	}
	if req.PTY != nil {
		if !p.resize(req.PTY.Size.Cols, req.PTY.Size.Rows) {
			writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "process already exited"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) envdSendSignal(w http.ResponseWriter, id string, body []byte) {
	var req struct {
		Process selectorWire `json:"process"`
		Signal  any          `json:"signal"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": err.Error()})
		return
	}
	s.mu.Lock()
	p := s.findPTYLocked(s.sandboxes[id], req.Process)
	s.mu.Unlock()
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "process not found"})
		return
	}
	code, status := 143, "signal: terminated"
	if ssig, ok := req.Signal.(string); ok && strings.Contains(strings.ToUpper(ssig), "KILL") {
		code, status = 137, "signal: killed"
	}
	p.terminate(code, status)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) spawn(ctx context.Context, id string, req startReq, write func([]byte)) {
	s.mu.Lock()
	sb, ok := s.sandboxes[id]
	dir := ""
	if ok {
		dir = sb.Dir
	}
	s.mu.Unlock()
	mapPath := func(p string) string {
		if strings.HasPrefix(p, "/workspace") {
			return filepath.Join(dir, p)
		}
		if strings.HasPrefix(p, "/home/user") {
			return filepath.Join(dir, "home", strings.TrimPrefix(p, "/home/user"))
		}
		return p
	}
	args := make([]string, len(req.Process.Args))
	for i, a := range req.Process.Args {
		args[i] = strings.ReplaceAll(strings.ReplaceAll(a, "/workspace", filepath.Join(dir, "workspace")), "/tmp/ton618-bg.log", filepath.Join(dir, "bg.log"))
	}
	cmd := exec.Command(req.Process.Cmd, args...)
	cmd.Dir = filepath.Join(dir, "workspace")
	if req.Process.Cwd != "" {
		cmd.Dir = mapPath(req.Process.Cwd)
	}
	_ = os.MkdirAll(cmd.Dir, 0o755)
	cmd.Env = append(os.Environ(), "HOME="+filepath.Join(dir, "home"), "TON618_SANDBOX_ROOT="+dir)
	for k, v := range req.Process.Envs {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		write(frame(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": -1, "exited": false, "status": "failed", "error": err.Error()}}}))
		write(frame(2, map[string]any{}))
		return
	}
	s.mu.Lock()
	if sb, ok := s.sandboxes[id]; ok {
		sb.procs = append(sb.procs, cmd)
	}
	s.mu.Unlock()
	write(frame(0, map[string]any{"event": map[string]any{"start": map[string]any{"pid": cmd.Process.Pid}}}))
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return
	}
	if stdout.Len() > 0 {
		write(frame(0, map[string]any{"event": map[string]any{"data": map[string]any{"stdout": base64.StdEncoding.EncodeToString(stdout.Bytes())}}}))
	}
	if stderr.Len() > 0 {
		write(frame(0, map[string]any{"event": map[string]any{"data": map[string]any{"stderr": base64.StdEncoding.EncodeToString(stderr.Bytes())}}}))
	}
	code := 0
	if werr != nil {
		if ee, ok := werr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	write(frame(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": code, "exited": true, "status": fmt.Sprintf("exit status %d", code)}}}))
	write(frame(2, map[string]any{}))
}

// ReadFrames parses a Connect stream body (tests).
func ReadFrames(r io.Reader) ([][]byte, error) {
	br := bufio.NewReader(r)
	var out [][]byte
	for {
		var hdr [5]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			if err == io.EOF {
				return out, nil
			}
			return out, err
		}
		n := binary.BigEndian.Uint32(hdr[1:])
		b := make([]byte, n)
		if _, err := io.ReadFull(br, b); err != nil {
			return out, err
		}
		out = append(out, b)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
