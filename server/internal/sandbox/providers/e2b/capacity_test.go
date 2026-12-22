package e2b_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
)

// answers is a service that gives every call the same answer.
type answers struct {
	status int
	body   string
	header http.Header
}

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	h := a.header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: a.status, Body: io.NopCloser(strings.NewReader(a.body)), Header: h, Request: r}, nil
}

func driverAnswering(t *testing.T, a answers) *e2b.Driver {
	t.Helper()
	d, err := e2b.New(e2b.Config{APIURL: "https://service.invalid", APIKey: "k", Template: "base", HTTPClient: &http.Client{Transport: a}})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Our own service says when it has no room. That is another answer than an outage, whatever the status and the call.
func TestNoRoomIsReadFromTheAnswer(t *testing.T) {
	ctx, meta := context.Background(), sandbox.CallMeta{RequestID: "req_room"}
	const full = `{"code":503,"error_code":"sandbox_capacity_unavailable","message":"no room","reason":"%"}`
	calls := map[string]func(d *e2b.Driver) error{
		"create": func(d *e2b.Driver) error {
			_, _, _, err := d.Create(ctx, meta, sandbox.CreateSpec{Template: "base", Timeout: time.Minute})
			return err
		},
		"wake": func(d *e2b.Driver) error {
			_, _, _, err := d.Connect(ctx, meta, "i1", time.Minute)
			return err
		},
		"pause": func(d *e2b.Driver) error {
			_, _, err := d.Pause(ctx, meta, "i1")
			return err
		},
	}
	for name, call := range calls {
		for reason, status := range map[string]int{"disk": 503, "memory": 503, "cpu": 503, "count": 429} {
			err := call(driverAnswering(t, answers{status: status, body: strings.Replace(full, "%", reason, 1), header: http.Header{"Should-Retry": {"true"}}}))
			var pe *sandbox.ProviderError
			if !errors.Is(err, sandbox.ErrNoRoom) || errors.Is(err, sandbox.ErrRetryable) || !errors.As(err, &pe) || pe.Reason != reason {
				t.Errorf("%s refused with %d %s = %v", name, status, reason, err)
			}
		}
		for _, status := range []int{429, 500, 503} {
			if err := call(driverAnswering(t, answers{status: status, body: `{"code":503,"message":"try later"}`})); errors.Is(err, sandbox.ErrNoRoom) || !errors.Is(err, sandbox.ErrRetryable) {
				t.Errorf("%s: a plain %d = %v, want a failure of the service", name, status, err)
			}
		}
	}
}

// Work goes only to a service that says that it keeps paused sandboxes. Silence, also after it said so before, is a no.
func TestHealthSaysWhatTheServiceKeeps(t *testing.T) {
	for body, want := range map[string]struct {
		keeps bool
		free  float64 // -1 = not said
	}{
		`{"status":"ok","keepsPaused":true,"capacity":{"diskFreePct":41.5}}`: {true, 41.5},
		`{"status":"full","keepsPaused":true,"capacity":{"diskFreePct":0}}`:  {true, 0},
		`{"status":"ok","keepsPaused":false}`:                                {false, -1},
		`{"status":"ok"}`:                                                    {false, -1},
	} {
		d := driverAnswering(t, answers{status: 200, body: body})
		res := d.Check(context.Background(), sandbox.CallMeta{})
		free := -1.0
		if res.DiskFree != nil {
			free = *res.DiskFree
		}
		if d.Capabilities().KeepsPaused != want.keeps || free != want.free {
			t.Errorf("%s: keeps %v, free %v", body, d.Capabilities().KeepsPaused, free)
		}
	}
}

// A paused sandbox without an end has none, and one with an end of the service's own says when.
func TestPausedAnswerCarriesItsDates(t *testing.T) {
	const at, end = "2026-12-22T10:00:00Z", "2026-12-29T10:00:00Z"
	for body, wantEnd := range map[string]string{
		`{"sandboxID":"i1","state":"paused","pausedAt":"` + at + `","expiresAt":null,"pausedRetentionSeconds":null}`: "",
		`{"sandboxID":"i1","state":"paused","pausedAt":"` + at + `","expiresAt":"` + end + `"}`:                      end,
	} {
		info, err := driverAnswering(t, answers{status: 200, body: body}).Info(context.Background(), sandbox.CallMeta{}, "i1")
		got := ""
		if !info.DeletesAt.IsZero() {
			got = info.DeletesAt.UTC().Format(time.RFC3339)
		}
		if err != nil || info.State != sandbox.ProviderPaused || info.PausedAt.UTC().Format(time.RFC3339) != at || got != wantEnd {
			t.Errorf("%s = %+v, %v", body, info, err)
		}
	}
}
