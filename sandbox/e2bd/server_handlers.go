package main

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reSandbox     = regexp.MustCompile(`^/sandboxes/([a-z0-9]+)$`)
	reSandboxVerb = regexp.MustCompile(`^/sandboxes/([a-z0-9]+)/(timeout|pause|resume|connect|refreshes|metrics|snapshots|logs)$`)
	reV2Connect   = regexp.MustCompile(`^/v2/sandboxes/([a-z0-9]+)/(connect|logs)$`)
	reTemplate    = regexp.MustCompile(`^/templates/(.+)$`)
	reAlias       = regexp.MustCompile(`^/templates/aliases/([^/]+)$`)
)

func (s *Server) api(w http.ResponseWriter, r *http.Request) string {
	p := r.URL.Path
	if p == "/health" {
		c := s.m.Capacity()
		code := 200
		status := "ok"
		if c.Full {
			code, status = 503, "full"
		}
		writeJSON(w, code, map[string]any{"status": status, "capacity": c})
		return ""
	}
	if p == "/healthz" || p == "/" && r.Method == http.MethodGet && !s.authedQuiet(r) {
		writeJSON(w, 200, map[string]any{"status": "ok"})
		return ""
	}
	if !s.authed(r) {
		writeErr(w, &APIError{Code: 401, Message: "Invalid API key, it must start with 'e2b_' prefix and be a valid key"})
		return ""
	}
	ctx := r.Context()
	switch {
	case (p == "/v2/sandboxes" || p == "/sandboxes") && r.Method == http.MethodPost:
		return s.handleCreateSandbox(w, r)

	case (p == "/v2/sandboxes" || p == "/sandboxes") && r.Method == http.MethodGet:
		return s.handleListSandboxes(w, r, p)

	case p == "/sandboxes/metrics" && r.Method == http.MethodGet:
		return s.handleBulkMetrics(w, r)

	case p == "/snapshots" && r.Method == http.MethodGet:
		q := r.URL.Query()
		list := s.m.ListSnapshots(q.Get("sandboxID"), q.Get("name"))
		out := make([]map[string]any, 0, len(list))
		for _, sn := range list {
			out = append(out, sn.Info())
		}
		writeJSON(w, 200, out)
		return ""

	case p == "/templates/tags" && r.Method == http.MethodDelete:
		var req struct {
			Name string   `json:"name"`
			Tags []string `json:"tags"`
		}
		if _, aerr := readJSON(r, &req); aerr != nil {
			writeErr(w, aerr)
			return ""
		}
		found, aerr := s.m.DeleteTags(ctx, req.Name, req.Tags)
		if aerr != nil {
			writeErr(w, aerr)
			return ""
		}
		if !found {
			writeErr(w, apiErr(404, "template '%s' not found", req.Name))
			return ""
		}
		w.WriteHeader(204)
		return ""
	}

	if mm := reAlias.FindStringSubmatch(p); mm != nil && r.Method == http.MethodGet {
		s.handleTemplateAlias(w, strings.ToLower(mm[1]))
		return ""
	}
	if mm := reTemplate.FindStringSubmatch(p); mm != nil && mm[1] != "tags" && !strings.HasPrefix(mm[1], "aliases/") && strings.Count(mm[1], "/") <= 1 {
		if s.handleTemplate(w, r, mm[1]) {
			return ""
		}
	}

	if mm := reV2Connect.FindStringSubmatch(p); mm != nil {
		if mm[2] == "logs" && r.Method == http.MethodGet {
			s.logs(w, r, mm[1], true)
			return mm[1]
		}
		if r.Method == http.MethodPost {
			s.connect(w, r, mm[1])
			return mm[1]
		}
	}
	if mm := reSandbox.FindStringSubmatch(p); mm != nil {
		id := mm[1]
		switch r.Method {
		case http.MethodGet:
			sb, ok := s.m.Get(id)
			if !ok {
				writeErr(w, apiErr(404, "sandbox \"%s\" doesn't exist or you don't have access to it", id))
				return id
			}
			writeJSON(w, 200, s.listedJSON(sb, true))
			return id
		case http.MethodDelete:
			if aerr := s.m.Kill(ctx, id, "request"); aerr != nil {
				writeErr(w, aerr)
				return id
			}
			w.WriteHeader(204)
			return id
		}
	}
	if mm := reSandboxVerb.FindStringSubmatch(p); mm != nil {
		if s.handleSandboxVerb(w, r, mm[1], mm[2]) {
			return mm[1]
		}
	}
	writeErr(w, apiErr(404, "not found: %s %s", r.Method, p))
	return ""
}

func (s *Server) handleCreateSandbox(w http.ResponseWriter, r *http.Request) string {
	var req NewSandboxReq
	body, aerr := readJSON(r, &req)
	if aerr != nil {
		writeErr(w, aerr)
		return ""
	}
	idem := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	sb, replay, aerr := s.m.Create(r.Context(), &req, idem, hashBody(body))
	if aerr != nil {
		writeErr(w, aerr)
		return ""
	}
	if replay {
		w.Header().Set("Idempotent-Replayed", "true")
	}
	writeJSON(w, 201, s.sandboxJSON(sb))
	return sb.ID
}

func (s *Server) handleListSandboxes(w http.ResponseWriter, r *http.Request, path string) string {
	q := r.URL.Query()
	states := map[string]bool{}
	if path == "/sandboxes" {
		states["running"] = true
	}
	for _, v := range q["state"] {
		for _, st := range strings.Split(v, ",") {
			if st = strings.TrimSpace(st); st != "" {
				states[st] = true
			}
		}
	}
	meta := map[string]string{}
	if mq := q.Get("metadata"); mq != "" {
		vals, err := url.ParseQuery(mq)
		if err != nil {
			writeErr(w, apiErr(400, "invalid metadata query"))
			return ""
		}
		for k, v := range vals {
			if len(v) > 0 {
				meta[k] = v[0]
			}
		}
	}
	list := s.m.List(states, meta)
	if q.Get("order") == "asc" {
		for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
			list[i], list[j] = list[j], list[i]
		}
	}
	out := make([]map[string]any, 0, len(list))
	for _, sb := range list {
		out = append(out, s.listedJSON(sb, false))
	}
	writeJSON(w, 200, out)
	return ""
}

func (s *Server) handleBulkMetrics(w http.ResponseWriter, r *http.Request) string {
	res := map[string]any{}
	nowUnix := time.Now().Unix()
	for _, idv := range r.URL.Query()["sandbox_ids"] {
		for _, id := range strings.Split(idv, ",") {
			if sb, ok := s.m.Get(strings.TrimSpace(id)); ok && sb.State == "running" {
				if mt, ok := s.m.metrics.Latest(sb.ID); ok && nowUnix-mt.TimestampUnix <= 10 {
					res[sb.ID] = mt
					continue
				}
				if mt, err := s.metric(r.Context(), sb); err == nil {
					s.m.recordMetric(sb, mt)
					res[sb.ID] = mt
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{"sandboxes": res})
	return ""
}

func (s *Server) handleTemplateAlias(w http.ResponseWriter, alias string) {
	tmpls, _ := s.cfg.Templates()
	if t, ok := tmpls[alias]; ok {
		out := map[string]any{
			"templateID":   alias,
			"public":       false,
			"capabilities": t.EffectiveCapabilities(),
		}
		if t.OS != "" {
			out["os"] = t.OS
		}
		if t.CPU > 0 {
			out["cpuCount"] = t.CPU
		}
		if t.MemMB > 0 {
			out["memoryMB"] = t.MemMB
		}
		if t.DiskMB > 0 {
			out["diskSizeMB"] = t.DiskMB
		}
		writeJSON(w, 200, out)
		return
	}
	for _, sn := range s.m.ListSnapshots("", alias) {
		writeJSON(w, 200, map[string]any{"templateID": sn.TemplateID, "public": false})
		return
	}
	writeErr(w, apiErr(404, "template alias '%s' not found", alias))
}

func (s *Server) handleTemplate(w http.ResponseWriter, r *http.Request, ref string) bool {
	// Named snapshot ids contain a "/" (namespace/name:tag), which SDKs send as %2F.
	switch r.Method {
	case http.MethodDelete:
		found, aerr := s.m.DeleteTemplate(r.Context(), ref)
		if aerr != nil {
			writeErr(w, aerr)
			return true
		}
		if !found {
			writeErr(w, apiErr(404, "template '%s' not found", ref))
			return true
		}
		w.WriteHeader(204)
		return true
	case http.MethodGet:
		list := s.m.ListSnapshots("", ref)
		if len(list) == 0 {
			writeErr(w, apiErr(404, "template '%s' not found", ref))
			return true
		}
		builds := []map[string]any{}
		for _, sn := range list {
			builds = append(builds, map[string]any{
				"buildID": sn.BuildID, "status": "ready", "createdAt": sn.CreatedAt, "updatedAt": sn.CreatedAt,
				"cpuCount": sn.CPU, "memoryMB": sn.MemMB, "diskSizeMB": sn.DiskMB, "envdVersion": envdVersion,
			})
		}
		sn := list[0]
		aliases := []string{}
		if sn.Name != "" {
			aliases = append(aliases, sn.Name)
		}
		writeJSON(w, 200, map[string]any{
			"templateID": sn.TemplateID, "public": false, "aliases": aliases, "names": sn.Info()["names"],
			"createdAt": sn.CreatedAt, "updatedAt": sn.CreatedAt, "lastSpawnedAt": sn.LastUsedAt,
			"spawnCount": 0, "builds": builds,
		})
		return true
	}
	return false
}

func (s *Server) handleSandboxVerb(w http.ResponseWriter, r *http.Request, id, verb string) bool {
	ctx := r.Context()
	switch {
	case verb == "timeout" && r.Method == http.MethodPost:
		var req struct {
			Timeout *int `json:"timeout"`
		}
		if _, aerr := readJSON(r, &req); aerr != nil {
			writeErr(w, aerr)
			return true
		}
		if req.Timeout == nil || *req.Timeout < 0 {
			writeErr(w, apiErr(400, "timeout is required"))
			return true
		}
		if aerr := s.m.SetTimeout(id, *req.Timeout, true); aerr != nil {
			writeErr(w, aerr)
			return true
		}
		w.WriteHeader(204)
		return true

	case verb == "refreshes" && r.Method == http.MethodPost:
		var req struct {
			Duration *int `json:"duration"`
		}
		if _, aerr := readJSON(r, &req); aerr != nil {
			writeErr(w, aerr)
			return true
		}
		d := 60
		if req.Duration != nil {
			d = *req.Duration
		}
		if aerr := s.m.SetTimeout(id, d, false); aerr != nil {
			writeErr(w, aerr)
			return true
		}
		w.WriteHeader(204)
		return true

	case verb == "pause" && r.Method == http.MethodPost:
		if aerr := s.m.Pause(ctx, id); aerr != nil {
			writeErr(w, aerr)
			return true
		}
		w.WriteHeader(204)
		return true

	case verb == "resume" && r.Method == http.MethodPost:
		var req struct {
			Timeout *int `json:"timeout"`
		}
		if _, aerr := readJSON(r, &req); aerr != nil {
			writeErr(w, aerr)
			return true
		}
		t := 15
		if req.Timeout != nil {
			t = *req.Timeout
		}
		sb, _, aerr := s.m.Resume(ctx, id, t, true)
		if aerr != nil {
			writeErr(w, aerr)
			return true
		}
		writeJSON(w, 201, s.sandboxJSON(sb))
		return true

	case verb == "connect" && r.Method == http.MethodPost:
		s.connect(w, r, id)
		return true

	case verb == "metrics" && r.Method == http.MethodGet:
		s.metrics(w, r, id)
		return true

	case verb == "snapshots" && r.Method == http.MethodPost:
		var req struct {
			Name   *string `json:"name"`
			Memory *bool   `json:"memory"`
		}
		if _, aerr := readJSON(r, &req); aerr != nil {
			writeErr(w, aerr)
			return true
		}
		name := ""
		if req.Name != nil {
			name = *req.Name
		}
		sn, aerr := s.m.Snapshot(ctx, id, name)
		if aerr != nil {
			writeErr(w, aerr)
			return true
		}
		writeJSON(w, 201, sn.Info())
		return true

	case verb == "logs" && r.Method == http.MethodGet:
		s.logs(w, r, id, false)
		return true
	}
	return false
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request, id string) {
	var req struct {
		Timeout *int `json:"timeout"`
	}
	if _, aerr := readJSON(r, &req); aerr != nil {
		writeErr(w, aerr)
		return
	}
	t := 300
	if req.Timeout != nil {
		t = *req.Timeout
	}
	sb, resumed, aerr := s.m.Resume(r.Context(), id, t, false)
	if aerr != nil {
		writeErr(w, aerr)
		return
	}
	code := 200
	if resumed {
		code = 201
	}
	writeJSON(w, code, s.sandboxJSON(sb))
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request, id string) {
	sb, ok := s.m.Get(id)
	if !ok {
		writeErr(w, apiErr(404, "sandbox \"%s\" doesn't exist or you don't have access to it", id))
		return
	}
	q := r.URL.Query()
	start, hasStart, err := parseUnixParam(q.Get("start"))
	if err != nil {
		writeErr(w, apiErr(400, "invalid start query: %v", err))
		return
	}
	end, hasEnd, err := parseUnixParam(q.Get("end"))
	if err != nil {
		writeErr(w, apiErr(400, "invalid end query: %v", err))
		return
	}
	if sb.State != "running" {
		writeJSON(w, 200, []MetricSample{})
		return
	}
	reqNow := time.Now().Unix()
	out, latest, hasAny := s.m.metrics.Query(id, start, end, hasStart, hasEnd)
	if (!hasAny || reqNow-latest > 10) && !(hasStart && hasEnd && start > end) {
		if mt, err := s.metric(r.Context(), sb); err == nil {
			s.m.recordMetric(sb, mt)
			effEnd := end
			if hasEnd && end >= reqNow-2 && mt.TimestampUnix > effEnd {
				effEnd = mt.TimestampUnix
			}
			out, _, _ = s.m.metrics.Query(id, start, effEnd, hasStart, hasEnd)
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) metric(ctx context.Context, sb *Sandbox) (MetricSample, error) {
	return s.m.SampleMetric(ctx, sb)
}

func (s *Server) logs(w http.ResponseWriter, r *http.Request, id string, v2 bool) {
	sb, ok := s.m.Get(id)
	if !ok {
		writeErr(w, apiErr(404, "sandbox \"%s\" doesn't exist or you don't have access to it", id))
		return
	}
	limit := 1000
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 && l < limit {
		limit = l
	}
	lines, _ := s.m.docker.Logs(r.Context(), sb.ContainerID, limit)
	entries := []map[string]any{}
	for _, l := range lines {
		ts, msg, _ := strings.Cut(l, " ")
		entries = append(entries, map[string]any{"timestamp": ts, "level": "info", "message": msg, "fields": map[string]string{}})
	}
	if v2 {
		writeJSON(w, 200, map[string]any{"logs": entries})
		return
	}
	writeJSON(w, 200, map[string]any{"logs": []any{}, "logEntries": entries})
}
