package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

var (
	// ErrUnauthorized means the worker rejected GALAXIA_CF_TOKEN.
	ErrUnauthorized = errors.New("cloudflare machines worker rejected the token (check GALAXIA_CF_TOKEN)")
	// ErrNotFound means the worker has no record of the machine.
	ErrNotFound = errors.New("machine is unknown to the cloudflare machines worker")
	// ErrNotRunning means the machine's container is not running (keepalive, snapshot).
	ErrNotRunning = errors.New("cloudflare machine is not running")
	// ErrSnapshotDeletionUnavailable means the worker has no CF_API_TOKEN/CF_ACCOUNT_ID, so it
	// cannot delete snapshots; they expire 30 days after their last restore instead.
	ErrSnapshotDeletionUnavailable = errors.New("cloudflare snapshot deletion is not configured on the machines worker")
	// ErrInvalidRequest means the worker refused the request as malformed (a galaxia bug or a
	// value outside Cloudflare's limits); retrying will not help.
	ErrInvalidRequest = errors.New("cloudflare machines worker rejected the request")
	// ErrUnsupportedSize means the size does not fit a Cloudflare container (max 4 vCPU, 12 GiB).
	ErrUnsupportedSize = fmt.Errorf("%w: size not offered on cloudflare", machines.ErrCapacity)
)

// APIError is a non-2xx answer from the worker. It matches the package's sentinel errors and
// machines.ErrStaleGeneration / machines.ErrCapacity through errors.Is.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
	Code       string // worker error code, e.g. "stale_generation"
	Message    string
	RetryAfter time.Duration // parsed Retry-After, 0 when absent
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.StatusCode)
	}
	if e.Code != "" {
		return fmt.Sprintf("cloudflare %s %s: %d %s: %s", e.Method, e.Path, e.StatusCode, e.Code, msg)
	}
	return fmt.Sprintf("cloudflare %s %s: %d: %s", e.Method, e.Path, e.StatusCode, msg)
}

// Is maps worker error codes onto sentinel errors.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrUnauthorized:
		return e.StatusCode == http.StatusUnauthorized
	case ErrNotFound:
		return e.StatusCode == http.StatusNotFound && e.Code == "not_found"
	case ErrNotRunning:
		return e.Code == "not_running"
	case ErrSnapshotDeletionUnavailable:
		return e.StatusCode == http.StatusNotImplemented
	case ErrInvalidRequest:
		return e.StatusCode == http.StatusBadRequest
	case machines.ErrStaleGeneration:
		return e.Code == "stale_generation"
	case machines.ErrCapacity:
		// Cloudflare could not place or boot the container.
		return e.Code == "start_failed"
	}
	return false
}

// Retryable reports whether the request may succeed if repeated: rate limits and server
// errors other than 501 (a definite "not configured").
func (e *APIError) Retryable() bool {
	return e.StatusCode == http.StatusTooManyRequests ||
		(e.StatusCode >= 500 && e.StatusCode != http.StatusNotImplemented)
}

// RetryPolicy bounds the client's retries of 429, 5xx and transport errors.
type RetryPolicy struct {
	MaxAttempts   int           // total attempts including the first (default 4)
	BaseDelay     time.Duration // first backoff, doubled per attempt (default 500ms)
	MaxDelay      time.Duration // backoff cap (default 8s)
	MaxRetryAfter time.Duration // cap on a server-sent Retry-After (default 30s)
}

// DefaultRetryPolicy is used when Options.Retry is zero.
var DefaultRetryPolicy = RetryPolicy{MaxAttempts: 4, BaseDelay: 500 * time.Millisecond, MaxDelay: 8 * time.Second, MaxRetryAfter: 30 * time.Second}

const (
	// requestTimeout bounds one attempt of a quick call (inspect, keepalive, start).
	requestTimeout = 30 * time.Second
	// longRequestTimeout bounds calls that take a snapshot (snapshot, stop): Cloudflare copies
	// up to 20 GB of root filesystem.
	longRequestTimeout = 10 * time.Minute
	maxErrorBody       = 64 << 10
	maxResponseBody    = 16 << 20
)

// client talks to the machines worker's /v1 API. All calls it makes are idempotent per
// (machine, generation), so every request is retried on 429/5xx/transport errors.
type client struct {
	baseURL string
	token   string
	http    *http.Client
	retry   RetryPolicy
	sleep   func(ctx context.Context, d time.Duration) error
}

func (c *client) do(ctx context.Context, method, path string, timeout time.Duration, in, out any) error {
	var body []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("cloudflare %s %s: encode request: %w", method, path, err)
		}
		body = b
	}
	attempts := c.retry.MaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 1; ; attempt++ {
		err := c.once(ctx, method, path, timeout, body, out)
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt >= attempts || ctx.Err() != nil {
			break
		}
		delay, retry := c.backoff(err, attempt)
		if !retry {
			break
		}
		if serr := c.sleep(ctx, delay); serr != nil {
			break
		}
	}
	return lastErr
}

// backoff decides whether err is worth another attempt and how long to wait first.
func (c *client) backoff(err error, attempt int) (time.Duration, bool) {
	delay := c.retry.BaseDelay << (attempt - 1)
	if c.retry.MaxDelay > 0 && (delay > c.retry.MaxDelay || delay <= 0) {
		delay = c.retry.MaxDelay
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if !apiErr.Retryable() {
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
		return delay, true
	}
	return 0, false
}

// transportError is a failure to get any HTTP answer (refused, reset, per-attempt timeout).
type transportError struct {
	method, path string
	err          error
}

func (e *transportError) Error() string {
	return fmt.Sprintf("cloudflare %s %s: %v", e.method, e.path, e.err)
}
func (e *transportError) Unwrap() error { return e.err }

func (c *client) once(ctx context.Context, method, path string, timeout time.Duration, body []byte, out any) error {
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(actx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("cloudflare %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("cloudflare %s %s: %w", method, path, ctx.Err())
		}
		return &transportError{method: method, path: path, err: err}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody))
		apiErr := &APIError{Method: method, Path: path, StatusCode: res.StatusCode, RetryAfter: parseRetryAfter(res.Header.Get("Retry-After"), time.Now())}
		var env struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if json.Unmarshal(raw, &env) == nil {
			apiErr.Code = env.Code
			apiErr.Message = firstNonEmpty(env.Message, env.Error)
		}
		if apiErr.Message == "" {
			apiErr.Message = strings.TrimSpace(string(raw))
		}
		return apiErr
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxResponseBody))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponseBody)).Decode(out); err != nil {
		return fmt.Errorf("cloudflare %s %s: decode response: %w", method, path, err)
	}
	return nil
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

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
