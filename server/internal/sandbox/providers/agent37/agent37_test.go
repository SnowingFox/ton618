package agent37

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/agent37/agent37test"
)

var (
	ctx   = context.Background()
	meta  = sandbox.CallMeta{RequestID: "req_test"}
	small = sandbox.Size{ID: "small", VCPU: 2, MemoryMB: 4096, DiskMB: 8192}
)

func newDriver(t *testing.T) (*Driver, *agent37test.Server, *strings.Builder) {
	t.Helper()
	s, logged := agent37test.New(t), &strings.Builder{}
	d, err := New(Config{APIKey: agent37test.Key, APIURL: s.URL, ExecURL: s.URL, RetryGap: time.Millisecond, Logf: func(f string, a ...any) { fmt.Fprintf(logged, f+"\n", a...) }})
	if err != nil {
		t.Fatal(err)
	}
	return d, s, logged
}

func create(t *testing.T, d *Driver, key string) sandbox.Conn {
	t.Helper()
	c, info, _, err := d.Create(ctx, meta, sandbox.CreateSpec{Key: key, Size: small, Metadata: map[string]string{"ton618.scope": "s1", "ton618.sandbox": key}})
	if err != nil || info.State != sandbox.ProviderRunning || info.DiskMB != 8192 {
		t.Fatalf("create: %v %+v", err, info)
	}
	return c
}

func permitOn(ref string) sandbox.EndPermit {
	p, err := sandbox.PermitOf(db.CloudSandboxRow{State: protocol.CloudSandboxKilling, ProviderRef: ref, EndPermit: db.CloudPermitUnused})
	if err != nil {
		panic(err)
	}
	return p
}

// Nothing inside may spend the balance, nothing deletes it by a timer, and a stray request can't wake it.
func TestCreateSettings(t *testing.T) {
	d, s, _ := newDriver(t)
	create(t, d, "sbx_1-1")
	b := s.Calls("POST", "/instances")[0].Body
	env, budget := b["env"].(map[string]any), b["budget"].(map[string]any)
	if env["PATH"] != systemPath {
		t.Errorf("PATH of a new sandbox: %v", env["PATH"])
	}
	if env["AGENT37_MANAGED_TOKEN"] != "off" || env["AGENT37_LLM_PROXY_URL"] != "http://127.0.0.1:9" || budget["monthly_cap_micros"] != 0.0 || budget["credit_micros"] != 0.0 {
		t.Errorf("it can spend: %v %v", env, budget)
	}
	if v, sent := b["auto_delete_seconds"]; !sent || v != nil || b["auto_wake"] != false || b["mount_path"] != "/workspace" || b["idle_timeout_seconds"] != 3600.0 {
		t.Errorf("settings: %v", b)
	}
	if b["auto_sleep"] != true || !d.Capabilities().OwnTimer { // the bill asks it before a wake or a deletion (TON-487)
		t.Errorf("it sleeps by its own timer (%v), and the driver says %v", b["auto_sleep"], d.Capabilities().OwnTimer)
	}
}

// The answer to a create gets lost: the repeat finds the same sandbox, and the list knows it by our names.
func TestLostCreateMakesOne(t *testing.T) {
	d, s, _ := newDriver(t)
	lost := false
	s.After = func(c agent37test.Call) (int, string) {
		if c.Method == "POST" && c.Path == "/instances" && !lost {
			lost = true
			return 502, "<html>bad gateway</html>"
		}
		return 0, ""
	}
	c := create(t, d, "sbx_1-1")
	list, err := d.List(ctx, meta, "s1")
	if err != nil || s.Len() != 1 || len(list) != 1 || list[0].Ref != c.Ref || list[0].Metadata["ton618.sandbox"] != "sbx_1-1" {
		t.Fatalf("%d sandboxes, list %+v, %v", s.Len(), list, err)
	}
	if other, err := d.List(ctx, meta, "s2"); err != nil || len(other) != 0 {
		t.Fatalf("another server's list: %+v %v", other, err)
	}
	if none, err := d.List(ctx, meta, ""); err != nil || len(none) != 0 {
		t.Fatalf("without a scope: %+v %v", none, err)
	}
}

// Gone needs a clear "not found" that the list confirms. Every other answer keeps the row.
func TestGoneNeedsProof(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	for name, a := range map[string]struct {
		status int
		body   string
	}{
		"not found, but listed": {404, agent37test.Refusal("not_found")}, "a proxy's 404": {404, "<html>"}, "key refused": {401, agent37test.Refusal("invalid_api_key")},
		"no balance": {402, agent37test.Refusal("insufficient_balance")}, "suspended": {402, `{"error":"instance_suspended"}`}, "writes its memory": {409, agent37test.Refusal("try_again")},
		"error": {500, ""}, "away": {503, "{}"}, "unreadable": {200, "<html>"}, "empty": {200, "{}"},
	} {
		s.Fail = func(call agent37test.Call) (int, string) {
			if strings.HasSuffix(call.Path, c.Ref) {
				return a.status, a.body
			}
			return 0, ""
		}
		if info, err := d.Info(ctx, meta, c.Ref); err == nil || errors.Is(err, sandbox.ErrNotFound) || info.State == sandbox.ProviderGone {
			t.Errorf("%s: %+v, %v", name, info, err)
		}
		if _, err := d.Kill(ctx, meta, permitOn(c.Ref)); err == nil {
			t.Errorf("%s: the deletion counts as confirmed", name)
		}
	}
	s.Fail = nil
	for _, status := range []string{"sleeping", "stopped", "failed", "deleting", "something new"} {
		s.Set(c.Ref, "status", status)
		if info, _ := d.Info(ctx, meta, c.Ref); info.State == sandbox.ProviderGone {
			t.Errorf("%s counts as gone", status)
		}
		if list, err := d.List(ctx, meta, "s1"); err != nil || len(list) != 1 {
			t.Errorf("%s is not in the list: %v", status, err)
		}
	}
	s.Remove(c.Ref)
	s.Fail = func(call agent37test.Call) (int, string) {
		if call.Path == "/instances" {
			return 500, ""
		}
		return 0, ""
	}
	if info, err := d.Info(ctx, meta, c.Ref); err == nil {
		t.Errorf("without the list: %+v", info)
	}
	s.Fail = nil
	if info, err := d.Info(ctx, meta, c.Ref); err != nil || info.State != sandbox.ProviderGone {
		t.Errorf("really gone: %+v %v", info, err)
	}
	if _, _, _, err := d.Connect(ctx, meta, c.Ref, time.Minute); !errors.Is(err, sandbox.ErrNotFound) {
		t.Errorf("wake a gone one: %v", err)
	}
	if _, err := d.Kill(ctx, meta, permitOn(c.Ref)); err != nil {
		t.Errorf("delete a gone one: %v", err)
	}
}

// A command wakes a sleeping sandbox, and nobody would pause it again. So none goes there.
func TestNothingWakesAPausedOne(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	pr, _, err := d.Pause(ctx, meta, c.Ref)
	if err != nil || pr.Mode != "full" {
		t.Fatalf("pause: %+v %v", pr, err)
	}
	later, _ := New(Config{APIKey: agent37test.Key, APIURL: s.URL, ExecURL: s.URL, RetryGap: time.Millisecond}) // after a restart
	for _, d := range []*Driver{d, later} {
		if _, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"true"}}); !errors.Is(err, sandbox.ErrConflict) {
			t.Errorf("exec: %v", err)
		}
		if _, err := d.SetTimeout(ctx, meta, c.Ref, time.Minute); !errors.Is(err, sandbox.ErrConflict) {
			t.Errorf("set timeout: %v", err)
		}
		if info, err := d.Info(ctx, meta, c.Ref); err != nil || info.State != sandbox.ProviderPaused || !info.DeletesAt.IsZero() {
			t.Errorf("info: %+v %v", info, err)
		}
	}
	if n := len(s.Calls("POST", "/exec")); n != 0 {
		t.Fatalf("%d commands reached a paused sandbox", n)
	}
	if info, _ := later.Info(ctx, meta, c.Ref); info.PausedAt.IsZero() {
		t.Error("it doesn't say since when it sleeps")
	}
	// "try_again" is normal while it writes its memory.
	busy := 3
	s.Fail = func(call agent37test.Call) (int, string) {
		if strings.HasSuffix(call.Path, "/start") && busy > 0 {
			busy--
			return 409, agent37test.Refusal("try_again")
		}
		return 0, ""
	}
	if _, info, _, err := d.Connect(ctx, meta, c.Ref, time.Minute); err != nil || info.State != sandbox.ProviderRunning {
		t.Fatalf("wake: %+v %v", info, err)
	}
	if r, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"echo", "back"}}); err != nil || r.Stdout != "back\n" {
		t.Fatalf("exec after the wake: %+v %v", r, err)
	}
}

func TestPauseAnswers(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	for name, a := range map[string]struct {
		status int
		body   string
		mode   string
		kind   error
	}{
		"memory not saved": {502, agent37test.Refusal("memory_not_saved"), "filesystem", nil}, "busy": {409, agent37test.Refusal("try_again"), "", sandbox.ErrConflict},
		"not running": {400, agent37test.Refusal("invalid_request"), "", sandbox.ErrConflict}, "not found": {404, agent37test.Refusal("not_found"), "", sandbox.ErrConflict},
		"failed": {502, agent37test.Refusal("provisioning_failed"), "", sandbox.ErrRetryable},
	} {
		s.Fail = func(call agent37test.Call) (int, string) {
			if strings.HasSuffix(call.Path, "/sleep") {
				return a.status, a.body
			}
			return 0, ""
		}
		if pr, _, err := d.Pause(ctx, meta, c.Ref); pr.Mode != a.mode || !errors.Is(err, a.kind) {
			t.Errorf("%s: %+v %v", name, pr, err)
		}
	}
	// The balance is below zero: Agent37 deletes it 30 days later. That is a date, not an end.
	s.Fail = nil
	s.Set(c.Ref, "status", "sleeping")
	s.Set(c.Ref, "slept_at", time.Now().Unix()+1)
	s.Set(c.Ref, "past_due", true)
	if info, err := d.Info(ctx, meta, c.Ref); err != nil || info.State != sandbox.ProviderPaused || info.DeletesAt.Sub(time.Now()) < 29*24*time.Hour {
		t.Errorf("past due: %+v %v", info, err)
	}
}

// Their own timer sees only what comes in. A held sandbox gets a sign of life, but not every minute.
func TestSignOfLife(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	for range 3 {
		if _, err := d.SetTimeout(ctx, meta, c.Ref, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(s.Calls("POST", "/exec")); n != 0 {
		t.Fatalf("%d signs right after the start", n)
	}
	d.lastUsed[c.Ref] = time.Now().Add(-activityEvery)
	for range 3 {
		if _, err := d.SetTimeout(ctx, meta, c.Ref, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(s.Calls("POST", "/exec")); n != 1 {
		t.Fatalf("%d signs, want 1", n)
	}
}

func TestExec(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	tricky := "it's \"$HOME\" `x`\nline two"
	r, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"sh", "-c", `printf '%s|%s|' "$A" "$1"; pwd; echo bad >&2; exit 7`, "sh", tricky}, Env: map[string]string{"A": tricky}, Cwd: "/"})
	if err != nil || r.ExitCode != 7 || r.Stdout != tricky+"|"+tricky+"|/\n" || r.Stderr != "bad\n" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"sleep", "9"}, Background: true}); err != nil || r.PID == 0 || r.ExitCode != 0 {
		t.Fatalf("background: %+v %v", r, err)
	}
	if _, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"true"}, User: "root"}); err != nil {
		t.Fatal(err)
	}
	calls := s.Calls("POST", "/exec")
	last := calls[len(calls)-1].Body
	if last["user"] != "root" || !strings.Contains(last["command"].(string), "NPM_CONFIG_PREFIX=/usr/local") || calls[0].Body["user"] != nil {
		t.Fatalf("root: %v", last)
	}
	if !strings.Contains(last["command"].(string), "PATH=/usr/local/sbin:") || strings.Contains(last["command"].(string), "/home/") {
		t.Errorf("root has no PATH of its own: %v", last["command"])
	}
	// A program of root that becomes the sandbox user: their environment, and a log of root's own.
	if _, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"/bin/sleep", "9"}, User: "root", UserEnv: true, Background: true}); err == nil {
		calls = s.Calls("POST", "/exec")
		if cmd := calls[len(calls)-1].Body["command"].(string); strings.Contains(cmd, "HOME=") || strings.Contains(cmd, "/tmp/") || !strings.Contains(cmd, "/var/log/") {
			t.Errorf("a background program of root: %s", cmd)
		}
	} else if !strings.Contains(err.Error(), "/var/log") {
		t.Fatal(err)
	}
}

func TestWriteFile(t *testing.T) {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("no sha256sum here")
	}
	d, s, _ := newDriver(t)
	c, dir := create(t, d, "sbx_1-1"), t.TempDir()
	data := make([]byte, 3*filePart/2) // random, so it packs into two parts
	_, _ = rand.Read(data)
	path := filepath.Join(dir, "a new folder", "it's.bin")
	if err := d.WriteFile(ctx, meta, c, path, data, "root"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
	// A part is lost on the way: the old file stays, and nothing is left beside it.
	calls := 0
	s.Fail = func(call agent37test.Call) (int, string) {
		if strings.HasSuffix(call.Path, "/exec") {
			if calls++; calls == 3 {
				return 200, `{"exit_code":0}`
			}
		}
		return 0, ""
	}
	if err := d.WriteFile(ctx, meta, c, path, append(data, 1), "root"); err == nil {
		t.Error("a broken file counts as written")
	}
	left, _ := os.ReadDir(filepath.Dir(path))
	if got, _ := os.ReadFile(path); !bytes.Equal(got, data) || len(left) != 1 {
		t.Errorf("%d bytes, %d files", len(got), len(left))
	}
	// Every step of both, and the removal of what was left, ran with root's own settings.
	steps := s.Calls("POST", "/exec")
	for i, call := range steps {
		if cmd, _ := call.Body["command"].(string); call.Body["user"] != "root" || !strings.HasPrefix(cmd, rootEnv) {
			t.Errorf("step %d of %d: user %v, %.80q", i+1, len(steps), call.Body["user"], cmd)
		}
	}
	if last, _ := steps[len(steps)-1].Body["command"].(string); !strings.Contains(last, "rm -f ") {
		t.Errorf("the last step doesn't clean up: %.80q", last)
	}
	s.Fail = nil
	if err := d.WriteFile(ctx, meta, c, path, data, "user"); err != nil {
		t.Fatal(err)
	}
	for _, call := range s.Calls("POST", "/exec")[len(steps):] {
		if cmd, _ := call.Body["command"].(string); call.Body["user"] != nil || strings.Contains(cmd, "HOME=/root") {
			t.Errorf("a file of the sandbox user: user %v, %.80q", call.Body["user"], cmd)
		}
	}
}

// No room and no balance look the same to a person. The log gets Agent37's word for it, and nothing holds the key.
func TestRefusals(t *testing.T) {
	d, s, logged := newDriver(t)
	c := create(t, d, "sbx_1-1")
	for code, status := range map[string]int{"insufficient_balance": 402, "instance_limit_reached": 409, "no_capacity": 503, "capacity_unavailable": 409} {
		s.Fail = func(agent37test.Call) (int, string) { return status, agent37test.Refusal(code) }
		_, _, _, cerr := d.Create(ctx, meta, sandbox.CreateSpec{Key: "sbx_2-1", Size: small})
		_, _, _, werr := d.Connect(ctx, meta, c.Ref, time.Minute)
		for _, err := range []error{cerr, werr} {
			if !errors.Is(err, sandbox.ErrNoRoom) || strings.Contains(strings.ToLower(err.Error()), "balance") || strings.Contains(err.Error(), agent37test.Key) {
				t.Errorf("%s: %v", code, err)
			}
		}
		if !strings.Contains(logged.String(), code) {
			t.Errorf("%s is not in the log", code)
		}
	}
	s.Fail = nil
	bad, _ := New(Config{APIKey: "wrong", APIURL: s.URL, ExecURL: s.URL, RetryGap: time.Millisecond})
	if res := bad.Check(ctx, meta); res.OK {
		t.Error("a wrong key passes the check")
	}
	if res := d.Check(ctx, meta); !res.OK || !res.Caps.KeepsPaused || res.Caps.PTY || res.Caps.Ports || res.Caps.Desktop || !res.Caps.Snapshots {
		t.Errorf("check: %+v", res)
	}
	if n := len(s.Calls("DELETE", "")); n != 0 || s.Len() != 1 {
		t.Errorf("%d deletions without a permit, %d sandboxes", n, s.Len())
	}
	if _, err := d.Kill(ctx, meta, permitOn(c.Ref)); err != nil || s.Len() != 0 {
		t.Errorf("with a permit: %v", err)
	}
}
