package e2btest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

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
		if meta.DiskSizeMB > 0 {
			out["diskSizeMB"] = meta.DiskSizeMB
		}
		if meta.Capabilities != nil {
			out["capabilities"] = meta.Capabilities
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	if s.opts.Desktop {
		writeJSON(w, http.StatusOK, map[string]any{
			"templateID": key,
			"public":     false,
			"capabilities": map[string]any{
				"pty":         true,
				"desktop":     true,
				"ports":       true,
				"desktopPort": 6080,
			},
		})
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
