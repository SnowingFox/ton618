package agent37

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/agent37/agent37test"
)

var _ sandbox.FreshStarter = (*Driver)(nil)

// asleep is a driver with one sandbox that sleeps with its memory.
func asleep(t *testing.T) (*Driver, *agent37test.Server, string) {
	t.Helper()
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	if pr, _, err := d.Pause(ctx, meta, c.Ref); err != nil || pr.Mode != "full" {
		t.Fatalf("pause: %+v %v", pr, err)
	}
	return d, s, c.Ref
}

// A normal wake lets the old programs go on, so a fresh start never uses it (TON-362).
func TestStartFresh(t *testing.T) {
	d, s, ref := asleep(t)
	c, info, _, err := d.StartFresh(ctx, meta, ref, 0)
	if err != nil || c.Ref != ref || info.State != sandbox.ProviderRunning {
		t.Fatalf("%+v %+v %v", c, info, err)
	}
	if r, w := len(s.Calls("POST", "/restart")), len(s.Calls("POST", "/start")); r != 1 || w != 0 {
		t.Errorf("%d restarts and %d wakes, want 1 and 0", r, w)
	}
	if _, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"true"}}); err != nil {
		t.Errorf("a command right after it: %v", err)
	}
	// A restart of a running sandbox would end what runs there now.
	if _, _, _, err := d.StartFresh(ctx, meta, ref, 0); !errors.Is(err, sandbox.ErrConflict) || len(s.Calls("POST", "/restart")) != 1 {
		t.Errorf("on a running one: %v, %d restarts", err, len(s.Calls("POST", "/restart")))
	}
}

func TestStartFreshAnswers(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		body     string
		times    int  // how often the restart gets this answer
		done     bool // it did restart, only the answer is bad
		kind     error
		restarts int
	}{
		"it still writes its memory":    {409, agent37test.Refusal("try_again"), 2, false, nil, 3},
		"busy, and nothing was done":    {503, agent37test.Refusal("try_again"), 1, false, nil, 2},
		"busy, and it was done":         {503, agent37test.Refusal("try_again"), 1, true, sandbox.ErrRetryable, 1},
		"no answer, and nothing was":    {504, `<html>`, 1, false, sandbox.ErrRetryable, 1},
		"no answer, and it was done":    {504, `<html>`, 1, true, sandbox.ErrRetryable, 1},
		"no place":                      {409, agent37test.Refusal("capacity_unavailable"), 99, false, sandbox.ErrNoRoom, 1},
		"the balance is below zero":     {402, agent37test.Refusal("insufficient_balance"), 99, false, sandbox.ErrNoRoom, 1},
		"another key":                   {403, agent37test.Refusal("forbidden"), 99, false, sandbox.ErrAuth, 1},
		"a word that nobody knows here": {400, agent37test.Refusal("something_new"), 99, false, errAny, 1},
	} {
		t.Run(name, func(t *testing.T) {
			d, s, ref := asleep(t)
			n := 0
			bad := func(c agent37test.Call) (int, string) {
				if !strings.HasSuffix(c.Path, "/restart") || n == tc.times {
					return 0, ""
				}
				n++
				return tc.status, tc.body
			}
			if tc.done {
				s.After = bad
			} else {
				s.Fail = bad
			}
			c, _, _, err := d.StartFresh(ctx, meta, ref, 0)
			switch {
			case tc.kind == nil && (err != nil || c.Ref != ref):
				t.Errorf("%+v %v", c, err)
			case tc.kind == errAny && err == nil, tc.kind != nil && tc.kind != errAny && !errors.Is(err, tc.kind):
				t.Errorf("err = %v, want %v", err, tc.kind)
			}
			if got := len(s.Calls("POST", "/restart")); got != tc.restarts {
				t.Errorf("%d restarts, want %d", got, tc.restarts)
			}
			if w := len(s.Calls("POST", "/start")); w != 0 {
				t.Errorf("%d normal wakes", w)
			}
		})
	}
}

var errAny = errors.New("any error")

func TestStartFreshOfOneThatIsGone(t *testing.T) {
	d, s, ref := asleep(t)
	s.Remove(ref)
	if _, _, _, err := d.StartFresh(ctx, meta, ref, 0); !errors.Is(err, sandbox.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

// The caller stops waiting while Agent37 still writes the memory: no endless loop, and no proof.
func TestStartFreshEndsWithItsCaller(t *testing.T) {
	d, s, ref := asleep(t)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.Fail = func(c agent37test.Call) (int, string) {
		if strings.HasSuffix(c.Path, "/restart") {
			cancel()
			return 409, agent37test.Refusal("try_again")
		}
		return 0, ""
	}
	if _, _, _, err := d.StartFresh(cctx, meta, ref, 0); err == nil {
		t.Error("no error")
	}
}
