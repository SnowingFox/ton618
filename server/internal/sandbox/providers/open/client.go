package open

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

const (
	maxAnswer  = 16 << 20
	pollFirst  = 250 * time.Millisecond
	pollLonger = 3 * time.Second

	// A provider that takes a request and never answers must not hold up whoever asks, also when they set no time of their own.
	readTime = 30 * time.Second
	workTime = 16 * time.Minute
)

// call is one request. The key travels only in a header: never in a URL, an error or a log line.
type call struct {
	op, method, path string
	query            url.Values
	body, out        any
	raw              []byte // the body as it is, instead of body
	idem             string
}

type wireError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
	} `json:"error"`
}

// do makes one request. When the provider answers 202 with an operation, it waits until that is over.
func (d *Driver) do(ctx context.Context, meta sandbox.CallMeta, c call) (sandbox.CallResult, error) {
	ctx, cancel := d.limited(ctx)
	defer cancel()
	res, status, raw, err := d.once(ctx, meta, c)
	if err != nil {
		return res, err
	}
	if status == http.StatusAccepted {
		if raw, err = d.finish(ctx, meta, c.op, raw); err != nil {
			return res, err
		}
	}
	if c.out == nil {
		return res, nil
	}
	if json.Unmarshal(raw, c.out) != nil {
		// It may have worked, so the answer is not clear.
		return res, &sandbox.ProviderError{Op: c.op, Message: "unreadable response", ProviderRequestID: res.ProviderRequestID, Kind: sandbox.ErrRetryable}
	}
	return res, nil
}

// limited gives work an end when whoever asks has set none. A command may run longer than workTime when it was given the time.
func (d *Driver) limited(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, set := ctx.Deadline(); set {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d.workTime)
}

func (d *Driver) once(ctx context.Context, meta sandbox.CallMeta, c call) (sandbox.CallResult, int, []byte, error) {
	u := d.base + c.path
	if len(c.query) > 0 {
		u += "?" + c.query.Encode()
	}
	var rd io.Reader
	if c.body != nil {
		b, err := json.Marshal(c.body)
		if err != nil {
			return sandbox.CallResult{}, 0, nil, err
		}
		rd = bytes.NewReader(b)
	} else if c.raw != nil {
		rd = bytes.NewReader(c.raw)
	}
	if c.method == http.MethodGet {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.readTime)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, c.method, u, rd)
	if err != nil {
		return sandbox.CallResult{}, 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+d.cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	if c.body != nil {
		req.Header.Set("Content-Type", "application/json")
	} else if c.raw != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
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
		return sandbox.CallResult{}, 0, nil, &sandbox.ProviderError{Op: c.op, Message: transportMessage(err), Kind: sandbox.ErrRetryable}
	}
	defer resp.Body.Close()
	res := sandbox.CallResult{}
	if id := strings.TrimSpace(resp.Header.Get("X-Provider-Request-Id")); id != meta.RequestID {
		res.ProviderRequestID = textcut.Start(id, 200)
	}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	switch {
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return res, resp.StatusCode, nil, refusal(c.op, resp.StatusCode, raw, res.ProviderRequestID)
	case rerr != nil || len(raw) > maxAnswer:
		return res, resp.StatusCode, nil, &sandbox.ProviderError{Op: c.op, Message: "unreadable response", ProviderRequestID: res.ProviderRequestID, Kind: sandbox.ErrRetryable}
	}
	return res, resp.StatusCode, raw, nil
}

// refusal says what an error means for the service. "Not found" counts only with the protocol's own code: a 404 of a proxy or
// a wrong path proves nothing about a disk.
func refusal(op string, status int, raw []byte, reqID string) error {
	var w wireError
	_ = json.Unmarshal(raw, &w)
	return refused(op, status, w.Error.Code, w.Error.Message, w.Error.Reason, reqID)
}

func refused(op string, status int, code, message, reason, reqID string) error {
	pe := &sandbox.ProviderError{Op: op, Status: status, Message: textcut.Start(strings.TrimSpace(message), 300), ProviderRequestID: reqID}
	if pe.Message == "" {
		pe.Message = textcut.Start(code, 80)
	}
	switch {
	case code == "not_found":
		pe.Kind = sandbox.ErrNotFound
	case code == "no_room":
		pe.Kind, pe.Reason = sandbox.ErrNoRoom, reason
	case code == "image":
		pe.Kind = sandbox.ErrImage
	case code == "conflict" || status == http.StatusConflict:
		pe.Kind = sandbox.ErrConflict
	case code == "unsupported" || status == http.StatusNotImplemented || status == http.StatusMethodNotAllowed:
		pe.Kind = sandbox.ErrUnsupported
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		pe.Kind = sandbox.ErrAuth
	case code == "retry" || status == http.StatusNotFound || status == http.StatusTooManyRequests || status >= 500:
		pe.Kind = sandbox.ErrRetryable
	}
	return pe
}

type operation struct {
	ID     string          `json:"id"`
	Status string          `json:"status"` // pending | succeeded | failed
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
	} `json:"error"`
}

// finish waits for an operation until ctx ends. A question that gets no answer is asked again: the work goes on without it.
func (d *Driver) finish(ctx context.Context, meta sandbox.CallMeta, op string, raw []byte) ([]byte, error) {
	var first struct {
		Operation operation `json:"operation"`
	}
	if json.Unmarshal(raw, &first) != nil || first.Operation.ID == "" {
		return nil, &sandbox.ProviderError{Op: op, Message: "202 without an operation", Kind: sandbox.ErrRetryable}
	}
	cur := first.Operation
	for wait := d.poll; ; wait = min(2*wait, pollLonger) {
		switch cur.Status {
		case "succeeded":
			return cur.Result, nil
		case "failed":
			if cur.Error == nil {
				return nil, &sandbox.ProviderError{Op: op, Message: "the operation failed", Kind: sandbox.ErrRetryable}
			}
			return nil, refused(op, 0, cur.Error.Code, cur.Error.Message, cur.Error.Reason, "")
		}
		select {
		case <-ctx.Done():
			return nil, &sandbox.ProviderError{Op: op, Message: "timed out", Kind: sandbox.ErrRetryable}
		case <-time.After(wait):
		}
		_, _, body, err := d.once(ctx, meta, call{op: op, method: http.MethodGet, path: "/v1/operations/" + url.PathEscape(first.Operation.ID)})
		if err != nil {
			if errors.Is(err, sandbox.ErrRetryable) && ctx.Err() == nil {
				continue
			}
			return nil, &sandbox.ProviderError{Op: op, Message: "nobody knows how the operation ended", Kind: sandbox.ErrRetryable}
		}
		var next struct {
			Operation operation `json:"operation"`
		}
		if json.Unmarshal(body, &next) == nil && next.Operation.ID == first.Operation.ID {
			cur = next.Operation
		}
	}
}

func transportMessage(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timed out"
	}
	return "connection failed"
}
