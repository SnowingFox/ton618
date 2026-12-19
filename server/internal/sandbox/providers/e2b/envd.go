package e2b

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// envd speaks Connect-RPC. galaxia uses one call, process.Process/Start (server streaming), with
// the JSON codec: each message is enveloped as [flags:1][len:4 big-endian][json]. Flag 0x02 marks
// the end-of-stream message ({"error": {...}} on failure). Shapes follow
// spec/envd/process/process.proto (proto3 JSON: lowerCamelCase, bytes as base64).

const (
	connectContentType = "application/connect+json"
	envelopeEndStream  = 0x02
	maxEnvelope        = 8 << 20
	maxCapture         = 256 << 10
)

type processConfig struct {
	Cmd  string            `json:"cmd"`
	Args []string          `json:"args,omitempty"`
	Envs map[string]string `json:"envs,omitempty"`
	Cwd  string            `json:"cwd,omitempty"`
}

type startRequest struct {
	Process processConfig `json:"process"`
	Tag     string        `json:"tag,omitempty"`
}

type processEvent struct {
	Start *struct {
		PID uint32 `json:"pid"`
	} `json:"start,omitempty"`
	Data *struct {
		Stdout string `json:"stdout,omitempty"`
		Stderr string `json:"stderr,omitempty"`
		PTY    string `json:"pty,omitempty"`
	} `json:"data,omitempty"`
	End *struct {
		ExitCode int    `json:"exitCode"`
		Exited   bool   `json:"exited"`
		Status   string `json:"status"`
		Error    string `json:"error,omitempty"`
	} `json:"end,omitempty"`
	Keepalive *struct{} `json:"keepalive,omitempty"`
}

type startResponse struct {
	Event processEvent `json:"event"`
}

type endOfStream struct {
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// envdBase is where envd for conn is reached, and whether header routing is in use.
func (d *Driver) envdBase(c sandbox.Conn) string {
	if d.sandbox != "" {
		return d.sandbox
	}
	domain := c.Domain
	if domain == "" {
		domain = d.domain
	}
	return fmt.Sprintf("https://%d-%s.%s", EnvdPort, c.Ref, domain)
}

func (d *Driver) envdRequest(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, method, path string, body []byte, user string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, d.envdBase(c)+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// Routing headers on every call (the SDK sends them too); a subdomain-routed edge ignores
	// them, a single-endpoint (E2B_SANDBOX_URL) edge needs them.
	req.Header.Set("E2b-Sandbox-Id", c.Ref)
	req.Header.Set("E2b-Sandbox-Port", fmt.Sprint(EnvdPort))
	if c.AccessToken != "" {
		req.Header.Set("X-Access-Token", c.AccessToken)
	}
	if meta.RequestID != "" {
		req.Header.Set("X-Request-Id", meta.RequestID)
	}
	if user == "" {
		user = "user"
	}
	// envd picks the OS user from Basic auth with an empty password.
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":")))
	if d.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", d.cfg.UserAgent)
	}
	return req, nil
}

func envelope(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 5+len(b))
	binary.BigEndian.PutUint32(out[1:5], uint32(len(b)))
	copy(out[5:], b)
	return out, nil
}

func readEnvelope(r *bufio.Reader) (flags byte, payload []byte, err error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > maxEnvelope {
		return 0, nil, fmt.Errorf("envd message too large (%d bytes)", n)
	}
	payload = make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return hdr[0], payload, nil
}

// Exec implements sandbox.Driver.
//   - Background: the command is detached inside the sandbox (nohup … &) so it survives the
//     RPC ending on any envd version; Exec returns once envd reports the wrapper started.
//   - Foreground: stdout/stderr are captured (tail-capped) until the process ends or ctx/the
//     spec timeout ends.
func (d *Driver) Exec(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if len(spec.Cmd) == 0 {
		return sandbox.ExecResult{}, errors.New("exec: empty command")
	}
	cfg := processConfig{Cmd: spec.Cmd[0], Args: spec.Cmd[1:], Envs: spec.Env, Cwd: spec.Cwd}
	if spec.Background {
		cfg = processConfig{
			Cmd:  "/bin/bash",
			Args: []string{"-c", "nohup " + shellJoin(spec.Cmd) + " >/tmp/galaxia-bg.log 2>&1 < /dev/null &"},
			Envs: spec.Env,
			Cwd:  spec.Cwd,
		}
	}
	body, err := envelope(startRequest{Process: cfg})
	if err != nil {
		return sandbox.ExecResult{}, err
	}
	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}
	req, err := d.envdRequest(ctx, meta, c, http.MethodPost, "/process.Process/Start", body, spec.User)
	if err != nil {
		return sandbox.ExecResult{}, err
	}
	req.Header.Set("Content-Type", connectContentType)
	req.Header.Set("Connect-Protocol-Version", "1")
	resp, err := d.client.Do(req)
	if err != nil {
		return sandbox.ExecResult{}, &sandbox.ProviderError{Op: "exec", Message: transportMessage(err), Kind: sandbox.ErrRetryable}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return sandbox.ExecResult{}, &sandbox.ProviderError{Op: "exec", Status: resp.StatusCode, Message: strings.TrimSpace(string(raw)),
			ProviderRequestID: providerRequestID(resp.Header, meta.RequestID), Kind: kindFor(resp.StatusCode)}
	}
	br := bufio.NewReader(resp.Body)
	var res sandbox.ExecResult
	var stdout, stderr capBuffer
	for {
		flags, payload, err := readEnvelope(br)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				if ctx.Err() != nil {
					return res, fmt.Errorf("exec: %w", ctx.Err())
				}
				return res, errors.New("exec: envd closed the stream before the process ended")
			}
			if ctx.Err() != nil {
				return res, fmt.Errorf("exec: %w", ctx.Err())
			}
			return res, fmt.Errorf("exec: read stream: %w", err)
		}
		if flags&envelopeEndStream != 0 {
			var eos endOfStream
			_ = json.Unmarshal(payload, &eos)
			if eos.Error != nil {
				return res, &sandbox.ProviderError{Op: "exec", Message: eos.Error.Code + ": " + eos.Error.Message}
			}
			res.Stdout, res.Stderr = stdout.String(), stderr.String()
			return res, nil
		}
		var msg startResponse
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		ev := msg.Event
		switch {
		case ev.Start != nil:
			res.PID = int(ev.Start.PID)
			if spec.Background {
				// The wrapper shell started and backgrounds the command; read to its end so its
				// exit code (0 = nohup accepted) is known, but never wait for the command.
				continue
			}
		case ev.Data != nil:
			if ev.Data.Stdout != "" {
				b, _ := base64.StdEncoding.DecodeString(ev.Data.Stdout)
				stdout.Write(b)
			}
			if ev.Data.Stderr != "" {
				b, _ := base64.StdEncoding.DecodeString(ev.Data.Stderr)
				stderr.Write(b)
			}
		case ev.End != nil:
			res.ExitCode = ev.End.ExitCode
			res.Stdout, res.Stderr = stdout.String(), stderr.String()
			if ev.End.Error != "" && res.ExitCode == 0 {
				res.ExitCode = -1
				res.Stderr += ev.End.Error
			}
			return res, nil
		}
	}
}

// capBuffer keeps the last maxCapture bytes.
type capBuffer struct{ b []byte }

func (c *capBuffer) Write(p []byte) {
	c.b = append(c.b, p...)
	if len(c.b) > maxCapture {
		c.b = c.b[len(c.b)-maxCapture:]
	}
}
func (c *capBuffer) String() string { return string(c.b) }

// shellJoin quotes args for /bin/bash -c.
func shellJoin(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r == '-' || r == '_' || r == '.' || r == '/' || r == ':' || r == '=' || r == ',' || r == '@' ||
				(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
		}) < 0 {
			q[i] = a
			continue
		}
		q[i] = "'" + strings.ReplaceAll(a, "'", `'"'"'`) + "'"
	}
	return strings.Join(q, " ")
}

// pollAfter is how long Exec callers wait between envd readiness probes (create → envd up).
const pollAfter = 500 * time.Millisecond

// WriteFile implements sandbox.FileWriter: envd POST /files?path=&username= with the raw body
// (parent directories are created; an existing file is replaced).
func (d *Driver) WriteFile(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, path string, data []byte, user string) error {
	if user == "" {
		user = "user"
	}
	q := url.Values{"path": {path}, "username": {user}}
	req, err := d.envdRequest(ctx, meta, c, http.MethodPost, "/files?"+q.Encode(), data, user)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := d.client.Do(req)
	if err != nil {
		return &sandbox.ProviderError{Op: "write file", Message: transportMessage(err), Kind: sandbox.ErrRetryable}
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &sandbox.ProviderError{Op: "write file", Status: resp.StatusCode, Message: strings.TrimSpace(string(raw)),
			ProviderRequestID: providerRequestID(resp.Header, meta.RequestID), Kind: kindFor(resp.StatusCode)}
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}
