package e2btest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
		"trafficAccessToken":     sb.TrafficAccessToken,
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
