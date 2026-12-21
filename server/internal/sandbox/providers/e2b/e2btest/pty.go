package e2btest

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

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
