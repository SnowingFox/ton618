package agent37

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

var (
	// ErrUnauthorized means agent37 rejected TON618_AGENT37_API_KEY.
	ErrUnauthorized = errors.New("agent37 rejected the API key (check TON618_AGENT37_API_KEY)")
	// ErrNotFound means agent37 has no instance or template by that id or name (deleted, or
	// another workspace's).
	ErrNotFound = errors.New("agent37 resource not found")
	// ErrUnsupportedSize means the size has no agent37 default-type shape (max 4 vCPU / 32 GB).
	ErrUnsupportedSize = fmt.Errorf("%w: size not offered on agent37", machines.ErrCapacity)
)

// APIError is a non-2xx answer from the agent37 Sandbox API. The body is
// `{"error":{"code","message","detail"}}`, or a flat `{"error":"<code>"}` from the routing layer
// in front of instance hosts (logs). It matches ErrUnauthorized, ErrNotFound and
// machines.ErrCapacity through errors.Is.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
	Code       string // e.g. "not_found", "try_again", "instance_limit_reached"
	Message    string
	Detail     string        // console tail on provisioning_failed
	RetryAfter time.Duration // parsed Retry-After, 0 when absent
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.StatusCode)
	}
	out := fmt.Sprintf("agent37 %s %s: %d", e.Method, e.Path, e.StatusCode)
	if e.Code != "" {
		out += " " + e.Code
	}
	out += ": " + msg
	if d := strings.TrimSpace(e.Detail); d != "" {
		out += " (" + truncate(lastLine(d), 200) + ")"
	}
	return out
}

// Is maps agent37 error codes onto sentinel errors.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrUnauthorized:
		return e.StatusCode == http.StatusUnauthorized
	case ErrNotFound:
		return e.StatusCode == http.StatusNotFound
	case machines.ErrCapacity:
		switch e.Code {
		case "no_capacity", "capacity_unavailable", "instance_limit_reached", "insufficient_balance":
			return true
		}
	}
	return false
}

// transient reports a definite "nothing happened, try again": rate limits and try_again (a
// lifecycle action raced a sleep checkpoint or another wake, or a backing service blinked).
// Safe to repeat for any request.
func (e *APIError) transient() bool {
	return e.StatusCode == http.StatusTooManyRequests || e.Code == "try_again"
}

// retryClass says which failures a request may be repeated after.
type retryClass int

const (
	// retryIdempotent: transport errors, 429, try_again and every 5xx. For reads, deletes
	// (a repeat 404 counts as done), PATCH, and lifecycle actions agent37 acks idempotently
	// (start/stop/sleep of an instance already in that state returns the same ack).
	retryIdempotent retryClass = iota
	// retryCreate: like retryIdempotent, but not after provisioning_failed (a definite
	// failure, usually the image; repeating it costs a full provisioning). Create carries an
	// Idempotency-Key, so a lost answer never creates twice.
	retryCreate
	// retrySafe: only 429 and try_again, where agent37 did nothing. For calls whose repeat
	// would act twice (snapshot publishes a template revision) and best-effort reads.
	retrySafe
)

// RetryPolicy bounds the client's retries.
type RetryPolicy struct {
	MaxAttempts   int           // total attempts including the first (default 4)
	BaseDelay     time.Duration // first backoff, doubled per attempt, jittered (default 500ms)
	MaxDelay      time.Duration // backoff cap (default 8s)
	MaxRetryAfter time.Duration // cap on a server-sent Retry-After (default 30s)
}

// DefaultRetryPolicy is used when Options.Retry is zero.
var DefaultRetryPolicy = RetryPolicy{MaxAttempts: 4, BaseDelay: 500 * time.Millisecond, MaxDelay: 8 * time.Second, MaxRetryAfter: 30 * time.Second}

const (
	maxErrorBody    = 64 << 10
	maxResponseBody = 16 << 20
)

// client talks to the agent37 Sandbox API (`https://api.agent37.com/v1`). The API key travels
// only in the Authorization header; it is never part of an error, a path or a log line.
type client struct {
	baseURL string
	key     string
	http    *http.Client // no global timeout: every call sets its own
	retry   RetryPolicy
	sleep   func(ctx context.Context, d time.Duration) error
	jitter  func(d time.Duration) time.Duration
}

// request is one API call.
type request struct {
	method  string
	path    string // relative to the base URL, e.g. "/instances/ab12cd34ef/start"
	timeout time.Duration
	body    any
	out     any
	idemKey string // Idempotency-Key (create)
	retry   retryClass
}

// do runs r, retrying what r.retry allows.
func (c *client) do(ctx context.Context, r request) error {
	var body []byte
	if r.body != nil {
		b, err := json.Marshal(r.body)
		if err != nil {
			return fmt.Errorf("agent37 %s %s: encode request: %w", r.method, r.path, err)
		}
		body = b
	}
	attempts := c.retry.MaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	for attempt := 1; ; attempt++ {
		err := c.once(ctx, r, body)
		if err == nil {
			return nil
		}
		if attempt >= attempts || ctx.Err() != nil {
			return err
		}
		delay, again := c.backoff(err, attempt, r.retry)
		if !again {
			return err
		}
		if serr := c.sleep(ctx, delay); serr != nil {
			return err
		}
	}
}

// backoff decides whether err is worth another attempt under class and how long to wait:
// exponential from BaseDelay, capped at MaxDelay, with jitter; a Retry-After wins.
func (c *client) backoff(err error, attempt int, class retryClass) (time.Duration, bool) {
	delay := c.retry.BaseDelay << (attempt - 1)
	if c.retry.MaxDelay > 0 && (delay > c.retry.MaxDelay || delay <= 0) {
		delay = c.retry.MaxDelay
	}
	if c.jitter != nil {
		delay = c.jitter(delay)
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		again := apiErr.transient()
		if !again && class != retrySafe && apiErr.StatusCode >= 500 {
			again = !(class == retryCreate && apiErr.Code == "provisioning_failed") && apiErr.Code != "memory_not_saved"
		}
		if !again {
			return 0, false
		}
		if apiErr.RetryAfter > 0 {
			delay = apiErr.RetryAfter
			if c.retry.MaxRetryAfter > 0 && delay > c.retry.MaxRetryAfter {
				delay = c.retry.MaxRetryAfter
			}
		}
		return delay, true
	}
	var tErr *transportError
	if errors.As(err, &tErr) {
		return delay, class != retrySafe
	}
	return 0, false
}

// halfJitter waits between half and all of d, so clients that failed together spread out.
func halfJitter(d time.Duration) time.Duration {
	if d <= 1 {
		return d
	}
	half := d / 2
	return half + time.Duration(rand.Int64N(int64(d-half)+1))
}

// transportError is a failure to get any HTTP answer (refused, reset, per-attempt timeout).
type transportError struct {
	method, path string
	err          error
}

func (e *transportError) Error() string {
	return fmt.Sprintf("agent37 %s %s: %v", e.method, e.path, e.err)
}
func (e *transportError) Unwrap() error { return e.err }

func (c *client) once(ctx context.Context, r request, body []byte) error {
	timeout := r.timeout
	if timeout <= 0 {
		timeout = requestTimeout
	}
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(actx, r.method, c.baseURL+r.path, reader)
	if err != nil {
		return fmt.Errorf("agent37 %s %s: %w", r.method, r.path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ton618-server")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.idemKey != "" {
		req.Header.Set("Idempotency-Key", r.idemKey)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("agent37 %s %s: %w", r.method, r.path, ctx.Err())
		}
		return &transportError{method: r.method, path: r.path, err: err}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody))
		return parseAPIError(r.method, r.path, res.StatusCode, res.Header.Get("Retry-After"), raw)
	}
	if r.out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxResponseBody))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponseBody)).Decode(r.out); err != nil {
		return fmt.Errorf("agent37 %s %s: decode response: %w", r.method, r.path, err)
	}
	return nil
}

// parseAPIError reads both error shapes: the Sandbox API envelope
// `{"error":{"code","message","detail"}}` and the routing layer's flat `{"error":"<code>"}`.
func parseAPIError(method, path string, status int, retryAfter string, raw []byte) *APIError {
	e := &APIError{Method: method, Path: path, StatusCode: status, RetryAfter: parseRetryAfter(retryAfter, time.Now())}
	var env struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(raw, &env) == nil && len(env.Error) > 0 {
		var obj struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		}
		var flat string
		switch {
		case json.Unmarshal(env.Error, &obj) == nil:
			e.Code, e.Message, e.Detail = obj.Code, obj.Message, obj.Detail
		case json.Unmarshal(env.Error, &flat) == nil:
			e.Code = flat
		}
		if e.Message == "" {
			e.Message = env.Message
		}
	}
	if e.Message == "" && e.Code == "" {
		e.Message = truncate(strings.TrimSpace(string(raw)), 300)
	}
	return e
}

// parseRetryAfter reads delta-seconds or an HTTP date. Unparseable or past values give 0.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// isCode reports whether err is an APIError with code.
func isCode(err error, code string) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}
