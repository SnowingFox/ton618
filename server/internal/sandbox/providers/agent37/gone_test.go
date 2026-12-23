package agent37

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/agent37/agent37test"
)

// When an inventory read omits the instance, the instance endpoint still
// has to give an explicit not_found. A malformed list is no confirmation.
func TestAmbiguousAnswersAreNotGone(t *testing.T) {
	for name, tc := range map[string]struct{ missing, list string }{
		"proxy 404 and empty list":               {"<html>Not Found</html>", `{"data":[]}`},
		"not_found and unreadable list element":  {agent37test.Refusal("not_found"), `{"data":[null]}`},
		"not_found and the first page of a list": {agent37test.Refusal("not_found"), `{"data":[],"has_more":true}`},
		"not_found and a list with a next page":  {agent37test.Refusal("not_found"), `{"data":[],"next":"x"}`},
		"not_found and a list with a cursor":     {agent37test.Refusal("not_found"), `{"data":[],"next_cursor":"x"}`},
	} {
		t.Run(name, func(t *testing.T) {
			d, s, _ := newDriver(t)
			c := create(t, d, "sbx_1-1")
			s.Fail = func(call agent37test.Call) (int, string) {
				if call.Path == "/instances" {
					return 200, tc.list
				}
				return 404, tc.missing
			}
			if info, err := d.Info(ctx, meta, c.Ref); err == nil || info.State == sandbox.ProviderGone || errors.Is(err, sandbox.ErrNotFound) {
				t.Errorf("Info: state=%q err=%v", info.State, err)
			}
			if _, _, _, err := d.Connect(ctx, meta, c.Ref, time.Second); err == nil || errors.Is(err, sandbox.ErrNotFound) {
				t.Errorf("Connect: %v", err)
			}
			if _, err := d.Kill(ctx, meta, permitOn(c.Ref)); err == nil {
				t.Errorf("Kill: reported success with %d instance still present", s.Len())
			}
		})
	}
}

// The local stand-in includes the instance ID in a successful deletion.
func TestDeleteConfirmsTheSameSandbox(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	s.Fail = func(call agent37test.Call) (int, string) {
		if call.Method == "DELETE" {
			return 200, `{"id":"different-instance","deleted":true}`
		}
		return 0, ""
	}
	if _, err := d.Kill(ctx, meta, permitOn(c.Ref)); err == nil {
		t.Errorf("Kill: accepted a confirmation about another instance, %d still present", s.Len())
	}
}

// A key of another Agent37 workspace finds none of our sandboxes. That is no proof that they are gone.
func TestAnotherKeyProvesNothing(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	other, err := New(Config{APIKey: agent37test.Key, APIURL: s.URL, ExecURL: s.URL, RetryGap: time.Millisecond, Scope: "s1", KeyChanged: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Fail = func(call agent37test.Call) (int, string) { // the other workspace is empty
		if call.Path == "/instances" && call.Method == "GET" {
			return 200, `{"data":[]}`
		}
		if strings.Contains(call.Path, c.Ref) {
			return 404, agent37test.Refusal("not_found")
		}
		return 0, ""
	}
	if info, err := other.Info(ctx, meta, c.Ref); err == nil || info.State == sandbox.ProviderGone {
		t.Errorf("it counts as gone: %+v", info)
	}
	if _, err := other.Kill(ctx, meta, permitOn(c.Ref)); err == nil {
		t.Error("its deletion counts as confirmed")
	}
	if _, _, _, err := other.Create(ctx, meta, sandbox.CreateSpec{Key: "sbx_2-1", Size: small}); !errors.Is(err, sandbox.ErrAuth) || len(s.Calls("POST", "/instances")) != 1 {
		t.Errorf("a new one starts there: %v", err)
	}
	if res := other.Check(ctx, meta); res.OK || !strings.Contains(res.Error, "another Agent37 workspace") {
		t.Errorf("check: %+v", res)
	}
	s.Fail = nil // a new key of the same workspace
	if res := other.Check(ctx, meta); !res.OK {
		t.Errorf("check: %+v", res)
	}
	s.Remove(c.Ref)
	if info, err := other.Info(ctx, meta, c.Ref); err != nil || info.State != sandbox.ProviderGone {
		t.Errorf("really gone: %+v %v", info, err)
	}
}

func TestBalance(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	for range 3 {
		if b, err := d.Balance(ctx, meta); err != nil || b.USD != 5 || b.PastDue {
			t.Fatalf("%+v %v", b, err)
		}
	}
	if n := len(s.Calls("GET", "/billing")); n != 1 {
		t.Errorf("asked %d times in a minute", n)
	}
	answer := ""
	s.Fail = func(call agent37test.Call) (int, string) {
		if call.Path == "/billing" {
			return 200, answer
		}
		return 0, ""
	}
	for _, answer = range []string{`{}`, `<html>`, `{"balance_usd":null}`} {
		d.balance = sandbox.Balance{}
		if b, err := d.Balance(ctx, meta); err == nil {
			t.Errorf("%s: %+v", answer, b)
		}
	}
	answer, d.balance = `{"balance_usd":-0.2,"past_due":true}`, sandbox.Balance{}
	if res := d.Check(ctx, meta); res.OK || !strings.Contains(res.Error, "balance is empty") {
		t.Errorf("below zero: %+v", res)
	}
	// It slept for 40 days before the balance ran out: the date is not in the past.
	s.Set(c.Ref, "status", "sleeping")
	s.Set(c.Ref, "slept_at", time.Now().Add(-40*24*time.Hour).Unix())
	s.Set(c.Ref, "past_due", true)
	d.woken[c.Ref] = time.Time{}
	if info, err := d.Info(ctx, meta, c.Ref); err != nil || info.DeletesAt.Before(time.Now()) {
		t.Errorf("deleted at %v, %v", info.DeletesAt, err)
	}
}

// Agent37 brings a sandbox back from cold storage and needs longer than we wait: that is no fault of the service.
func TestSlowWakeStaysOpen(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	s.After = func(call agent37test.Call) (int, string) {
		if strings.HasSuffix(call.Path, "/start") {
			s.Set(c.Ref, "status", "waking")
		}
		return 0, ""
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	_, _, _, err := d.Connect(short, meta, c.Ref, time.Minute)
	var pe *sandbox.ProviderError
	if !errors.As(err, &pe) || pe.Status < 500 || errors.Is(err, sandbox.ErrRetryable) || errors.Is(err, sandbox.ErrNotFound) {
		t.Errorf("%v", err)
	}
}
