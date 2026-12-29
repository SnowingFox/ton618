package agent37test

import (
	"net/http"
	"regexp"
	"slices"
)

var templateName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}$`)

// Templates are the names of the stored snapshots.
func (s *Server) Templates() (names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for n := range s.templates {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// SetTemplate changes a field of a stored snapshot.
func (s *Server) SetTemplate(name, field string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.templates[name][field] = value
}

// snapshot makes one with the lock held. It is "saving" until it is asked for twice. The same name again is a new revision.
func (s *Server) snapshot(c Call, i map[string]any) (int, string) {
	name, _ := c.Body["name"].(string)
	if !templateName.MatchString(name) {
		return 400, Refusal("invalid_request")
	}
	revisions := []any{}
	if t := s.templates[name]; t != nil {
		revisions = t["revisions"].([]any)
	}
	revisions = append(revisions, map[string]any{"revision": len(revisions) + 1, "size_bytes": 1000})
	t := map[string]any{"name": name, "status": "saving", "mode": c.Body["mode"], "description": c.Body["description"], "revision": len(revisions), "revisions": revisions,
		"disk": i["resources"].(map[string]any)["disk"], "asked": 0}
	s.templates[name] = t
	return 201, js(t)
}

func (s *Server) template(c Call, name string) (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.templates[name]
	if t == nil {
		return 404, Refusal("not_found")
	}
	if c.Method == http.MethodDelete {
		delete(s.templates, name)
		return 200, js(map[string]any{"name": name, "deleted": true})
	}
	if asked := t["asked"].(int); asked > 0 && t["status"] == "saving" {
		t["status"] = "ready"
	}
	t["asked"] = t["asked"].(int) + 1
	return 200, js(t)
}
