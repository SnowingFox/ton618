// Package agent37test is a local stand-in for the Agent37 API, as far as the driver uses it.
package agent37test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// Key is the only key it takes.
const Key = "sk_live_stand_in"

// Call is one request it got.
type Call struct {
	Method, Path string
	Body         map[string]any
}

// Server is the stand-in. Fail answers instead of it (status 0 = it answers itself); After runs once it has done the work and
// can still spoil the answer.
type Server struct {
	*httptest.Server
	Fail, After func(c Call) (status int, body string)

	mu        sync.Mutex
	instances map[string]map[string]any
	keys      map[string]string
	templates map[string]map[string]any
	calls     []Call
}

// New starts one for the time of the test.
func New(t testing.TB) *Server {
	s := &Server{instances: map[string]map[string]any{}, keys: map[string]string{}, templates: map[string]map[string]any{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Set changes a field of a sandbox.
func (s *Server) Set(id, field string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.instances[id][field] = value
}

// Remove makes a sandbox disappear, as if Agent37 had deleted it.
func (s *Server) Remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.instances, id)
}

// Len is how many sandboxes there are.
func (s *Server) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.instances)
}

// Calls returns the requests with this method whose path ends so.
func (s *Server) Calls(method, suffix string) (out []Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.calls {
		if c.Method == method && strings.HasSuffix(c.Path, suffix) {
			out = append(out, c)
		}
	}
	return out
}

// Refusal is an error in the shape of the API.
func Refusal(code string) string {
	return fmt.Sprintf(`{"error":{"code":%q,"message":"Not enough balance: this instance needs at least $0.1552 in the wallet."}}`, code)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	c := Call{Method: r.Method, Path: r.URL.Path}
	_ = json.Unmarshal(raw, &c.Body)
	s.mu.Lock()
	s.calls = append(s.calls, c)
	s.mu.Unlock()
	isExec := strings.HasSuffix(c.Path, "/exec")
	if (isExec && r.Header.Get("X-Agent37-Key") != Key) || (!isExec && r.Header.Get("Authorization") != "Bearer "+Key) {
		write(w, http.StatusUnauthorized, Refusal("invalid_api_key"))
		return
	}
	if s.Fail != nil {
		if status, body := s.Fail(c); status != 0 {
			write(w, status, body)
			return
		}
	}
	status, body := s.answer(r, c)
	if s.After != nil {
		if st, b := s.After(c); st != 0 {
			status, body = st, b
		}
	}
	write(w, status, body)
}

func write(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func (s *Server) answer(r *http.Request, c Call) (int, string) {
	path := strings.Split(strings.Trim(c.Path, "/"), "/")
	if path[0] == "billing" {
		return 200, `{"balance_usd":5,"tier":0,"memory_limit_gb":32,"instance_limit":8,"auto_top_up":null,"past_due":false}`
	}
	if path[0] == "templates" {
		return s.template(c, path[1])
	}
	s.mu.Lock()
	if len(path) == 1 {
		defer s.mu.Unlock()
		if c.Method == http.MethodGet {
			all := []map[string]any{}
			for _, i := range s.instances {
				all = append(all, i)
			}
			return 200, js(map[string]any{"data": all})
		}
		key := r.Header.Get("Idempotency-Key")
		if i, ok := s.instances[s.keys[key]]; ok {
			return 200, js(i)
		}
		if name, _ := c.Body["template"].(string); strings.HasPrefix(name, "ton618-") {
			disk, _ := c.Body["resources"].(map[string]any)["disk"].(float64)
			if t := s.templates[name]; t == nil || disk < t["disk"].(float64) { // one answer for both, as there
				return 400, Refusal("invalid_request")
			}
		}
		id := fmt.Sprintf("in%08d", len(s.keys)+1)
		i := map[string]any{"id": id, "status": "running", "status_reason": nil, "auto_delete_seconds": nil, "past_due": false, "created": time.Now().Unix()}
		for _, k := range []string{"template", "resources", "metadata", "name", "auto_sleep", "auto_wake", "idle_timeout_seconds"} {
			i[k] = c.Body[k]
		}
		s.instances[id], s.keys[key] = i, id
		return 201, js(i)
	}
	i, ok := s.instances[path[1]]
	if !ok {
		s.mu.Unlock()
		return 404, Refusal("not_found")
	}
	if len(path) == 3 && path[2] == "exec" {
		i["status"] = "running" // a command wakes it
		s.mu.Unlock()
		return 200, run(c)
	}
	defer s.mu.Unlock()
	switch {
	case c.Method == http.MethodDelete:
		delete(s.instances, path[1])
		return 200, js(map[string]any{"id": path[1], "deleted": true})
	case len(path) == 2:
		return 200, js(i)
	case path[2] == "snapshot":
		return s.snapshot(c, i)
	case path[2] == "metrics":
		if i["metrics"] == nil {
			return 503, Refusal("try_again")
		}
		return 200, i["metrics"].(string)
	case path[2] == "sleep" && i["status"] != "running" && i["status"] != "sleeping":
		return 400, Refusal("invalid_request")
	case path[2] == "sleep":
		i["status"], i["slept_at"] = "sleeping", time.Now().Unix()
	case path[2] == "start", path[2] == "restart": // a restart also restarts a running one
		i["status"], i["slept_at"] = "running", nil
	}
	return 200, js(map[string]any{"id": path[1], "status": i["status"]})
}

// run really runs the command, with the shell of this computer.
func run(c Call) string {
	command, _ := c.Body["command"].(string)
	cmd := exec.Command("sh", "-c", command)
	if len(command) > 100<<10 { // more than some systems take as one argument
		cmd = exec.Command("sh")
		cmd.Stdin = strings.NewReader(command)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if c.Body["background"] == true {
		if cmd.Start() != nil {
			return `{"pid":0}`
		}
		go func() { _ = cmd.Wait() }()
		return js(map[string]any{"pid": cmd.Process.Pid})
	}
	_ = cmd.Run()
	return js(map[string]any{"exit_code": cmd.ProcessState.ExitCode(), "stdout": stdout.String(), "stderr": stderr.String(), "truncated": false})
}
