package agent37

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// call is one request to Agent37. The key travels only in a header: never in a URL, an error or a log line.
type call struct {
	op, method, url string
	body            any
	idem            string // Idempotency-Key of a create
	out             any
	onInstance      bool // the exec host takes the key in another header
}

// apiError is a refusal. code is Agent37's own word for it, safe to log.
type apiError struct {
	status int
	code   string
}

func (e *apiError) Error() string { return fmt.Sprintf("agent37: HTTP %d %s", e.status, e.code) }

// once makes one request.
func (d *Driver) once(ctx context.Context, meta sandbox.CallMeta, c call) (sandbox.CallResult, int, error) {
	if _, ok := ctx.Deadline(); !ok { // their limit for a command is 15 minutes
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 16*time.Minute)
		defer cancel()
	}
	var rd io.Reader
	if c.body != nil {
		b, err := json.Marshal(c.body)
		if err != nil {
			return sandbox.CallResult{}, 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, c.method, c.url, rd)
	if err != nil {
		return sandbox.CallResult{}, 0, err
	}
	if c.onInstance {
		req.Header.Set("X-Agent37-Key", d.cfg.APIKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+d.cfg.APIKey)
	}
	req.Header.Set("Accept", "application/json")
	if c.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.idem != "" {
		req.Header.Set("Idempotency-Key", c.idem)
	}
	if meta.RequestID != "" {
		req.Header.Set("X-Request-Id", meta.RequestID)
	}
	if d.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", d.cfg.UserAgent)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return sandbox.CallResult{}, 0, &sandbox.ProviderError{Op: c.op, Message: "timed out", Kind: sandbox.ErrRetryable}
		}
		return sandbox.CallResult{}, 0, &sandbox.ProviderError{Op: c.op, Message: transportMessage(err), Kind: sandbox.ErrRetryable}
	}
	defer resp.Body.Close()
	res := sandbox.CallResult{ProviderRequestID: strings.TrimSpace(resp.Header.Get("Cf-Ray"))}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return res, resp.StatusCode, parseError(resp.StatusCode, raw)
	}
	if rerr != nil || (c.out != nil && json.Unmarshal(raw, c.out) != nil) {
		// It may have worked, so the answer is not clear.
		return res, resp.StatusCode, &sandbox.ProviderError{Op: c.op, Message: "unreadable response", ProviderRequestID: res.ProviderRequestID, Kind: sandbox.ErrRetryable}
	}
	return res, resp.StatusCode, nil
}

// parseError reads both shapes: {"error":{"code","message"}} and, from the hosts, {"error":"<code>"}.
func parseError(status int, raw []byte) *apiError {
	e := &apiError{status: status}
	var env struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return e
	}
	var obj struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(env.Error, &e.code) != nil && json.Unmarshal(env.Error, &obj) == nil {
		e.code = obj.Code
	}
	return e
}

func is(err error, code string) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.code == code
}

// passing reports whether the same request may be sent again: Agent37 did nothing, or the request is safe to repeat.
func passing(err error) bool {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.status == http.StatusTooManyRequests || ae.code == "try_again" || ae.code == "wake_timeout" || ae.code == "wake_failed" ||
			ae.status == http.StatusBadGateway && ae.code != "provisioning_failed" && ae.code != "memory_not_saved" ||
			ae.status == http.StatusServiceUnavailable && ae.code != "no_capacity"
	}
	return errors.Is(err, sandbox.ErrRetryable)
}

// send makes a request that is safe to repeat, and repeats it for up to patience while that can help. "try_again" is
// normal: Agent37 answers it for as long as it writes the memory of a sandbox that goes to sleep.
func (d *Driver) send(ctx context.Context, meta sandbox.CallMeta, c call, patience time.Duration) (sandbox.CallResult, int, error) {
	until := time.Now().Add(patience)
	for wait := d.retryGap; ; wait = min(2*wait, 8*time.Second) {
		res, status, err := d.once(ctx, meta, c)
		if err == nil || !passing(err) || ctx.Err() != nil || time.Now().Add(wait).After(until) {
			return res, status, d.explain(c.op, res, err)
		}
		select {
		case <-ctx.Done():
			return res, status, d.explain(c.op, res, err)
		case <-time.After(wait):
		}
	}
}

// explain says what a refusal means for the service. What a person may read holds no word about our balance: that goes to
// the log as a code.
func (d *Driver) explain(op string, res sandbox.CallResult, err error) error {
	var ae *apiError
	if !errors.As(err, &ae) {
		return err
	}
	pe := &sandbox.ProviderError{Op: op, Status: ae.status, Message: ae.code, ProviderRequestID: res.ProviderRequestID}
	switch reason := noRoom[ae.code]; {
	case reason != "":
		d.logf("agent37: %s refused: %s", op, ae.code)
		return &sandbox.ProviderError{Op: op, Message: "no room at the provider right now", ProviderRequestID: res.ProviderRequestID, Kind: sandbox.ErrNoRoom, Reason: reason}
	case ae.status == http.StatusUnauthorized || ae.status == http.StatusForbidden:
		pe.Kind = sandbox.ErrAuth
	case ae.status == http.StatusConflict || ae.code == "try_again" && ae.status < 500:
		pe.Kind = sandbox.ErrConflict
	case ae.status == http.StatusTooManyRequests || ae.status >= 500:
		pe.Kind = sandbox.ErrRetryable
	}
	return pe // a 404 has no kind here: only gone() decides that a sandbox is gone
}

// noRoom: the service works and has no place for this sandbox now.
var noRoom = map[string]string{
	"insufficient_balance": "balance", "instance_suspended": "balance", "instance_limit_reached": "memory", "no_capacity": "count", "capacity_unavailable": "count",
}

func transportMessage(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timed out"
	}
	return "connection failed"
}
