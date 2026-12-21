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
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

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
