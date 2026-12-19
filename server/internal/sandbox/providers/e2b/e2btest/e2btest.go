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
	sb := &Sandbox{ID: id, TemplateID: req.TemplateID, State: "running", StartedAt: now,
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
	if r.URL.Path != "/process.Process/Start" {
		http.Error(w, "unimplemented", http.StatusNotImplemented)
		return
	}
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
	if sb, ok := s.sandboxes[id]; ok {
		sb.Execs = append(sb.Execs, argv)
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
