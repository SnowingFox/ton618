package agent37

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// TestLiveAgent37 runs against the real API, for about a minute and less than a cent. It needs TON618_AGENT37_LIVE=1 and the
// key in TON618_AGENT37_API_KEY, deletes what it makes, and prints no key:
//
//	TON618_AGENT37_LIVE=1 go test ./internal/sandbox/providers/agent37/ -run Live -v -count=1
func TestLiveAgent37(t *testing.T) {
	key := os.Getenv("TON618_AGENT37_API_KEY")
	if os.Getenv("TON618_AGENT37_LIVE") != "1" || key == "" {
		t.Skip("set TON618_AGENT37_LIVE=1 and TON618_AGENT37_API_KEY")
	}
	d, err := New(Config{APIKey: key, NamePrefix: "ton618-test-", UserAgent: "ton618-live-test", Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if res := d.Check(ctx, meta); !res.OK {
		t.Fatalf("check: %s", res.Error)
	}
	scope, t0 := "ton618-test-"+sandbox.NewRequestID()[4:12], time.Now()
	step := func(name string) { t.Logf("%-28s %5.1f s", name, time.Since(t0).Seconds()); t0 = time.Now() }
	c, info, _, err := d.Create(ctx, meta, sandbox.CreateSpec{Key: sandbox.NewSandboxID() + "-1", Size: small, Metadata: map[string]string{"ton618.scope": scope, "ton618.thread": ""}})
	if c.Ref != "" {
		t.Cleanup(func() {
			if _, err := d.Kill(ctx, meta, permitOn(c.Ref)); err != nil {
				t.Errorf("NOT DELETED %s: %v", c.Ref, err)
			}
			if info, err := d.Info(ctx, meta, c.Ref); err != nil || info.State != sandbox.ProviderGone {
				t.Errorf("after the deletion: %+v %v", info, err)
			}
			if list, err := d.List(ctx, meta, scope); err != nil || len(list) != 0 { // the one from the snapshot is deleted before
				t.Errorf("left over: %+v %v", list, err)
			}
			step("delete, gone, not listed")
		})
	}
	if err != nil || info.State != sandbox.ProviderRunning || info.VCPU != 2 || info.DiskMB != 8192 {
		t.Fatalf("create: %+v %v", info, err)
	}
	step("create " + c.Ref)
	sh := func(user, script string) string {
		t.Helper()
		r, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"/bin/bash", "-c", script}, User: user, Cwd: "/workspace", Timeout: 50 * time.Second})
		if err != nil || r.ExitCode != 0 {
			t.Fatalf("%s: %+v %v", script, r, err)
		}
		return r.Stdout
	}
	sh("", "echo kept > f.txt; echo home > ~/h.txt")
	if got := sh("root", `echo "$(id -u) $HOME $(npm prefix -g)"`); got != "0 /root /usr/local\n" {
		t.Errorf("root: %q", got)
	}
	// The agent starts like this. Its token must not stay in the list of processes.
	if _, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"sleep", "600"}, Env: map[string]string{"TON618_NODE_TOKEN": "tok-in-env"}, Background: true, Cwd: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	if got := sh("root", `sleep 1; pgrep -x sleep | wc -l; ps axww -o args | grep -c '[t]ok-in-env' || true`); strings.TrimSpace(got) != "1\n0" {
		t.Errorf("the token in the list of processes: %q", got)
	}
	if got := sh("", `env | grep -c -E '^AGENT37_(MANAGED|STARTER)_TOKEN=off$'; for p in llm/v1/chat/completions search/brave mcp/composio mcp/perflo; do curl -s -m 10 -o /dev/null -w '%{http_code} ' -X POST -H "Authorization: Bearer $AGENT37_MANAGED_TOKEN" -H 'Content-Type: application/json' -d '{}' https://api.agent37.com/$p; done`); got != "2\n401 401 401 401 " {
		t.Errorf("paid services from inside: %q", got)
	}
	step("commands, nothing to spend")
	if pr, _, err := d.Pause(ctx, meta, c.Ref); err != nil || pr.Mode != "full" {
		t.Fatalf("pause: %+v %v", pr, err)
	}
	step("pause")
	if _, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"true"}}); !errors.Is(err, sandbox.ErrConflict) {
		t.Errorf("a command to a paused one: %v", err)
	}
	if info, err := d.Info(ctx, meta, c.Ref); err != nil || info.State != sandbox.ProviderPaused || !info.DeletesAt.IsZero() {
		t.Errorf("paused: %+v %v", info, err)
	}
	if _, _, err := d.Pause(ctx, meta, c.Ref); err != nil {
		t.Errorf("pause again: %v", err)
	}
	if _, _, _, err := d.Connect(ctx, meta, c.Ref, time.Minute); err != nil {
		t.Fatalf("wake: %v", err)
	}
	step("wake")
	if got := sh("", "cat f.txt ~/h.txt; pgrep -x sleep | wc -l"); strings.Join(strings.Fields(got), " ") != "kept home 1" {
		t.Errorf("after the wake: %q", got)
	}
	step("files and program are there")
	sh("", "mkdir -p web && head -c 20000000 /dev/urandom > web/big")
	name := d.SnapshotRefFor("ton618-test-" + scope[len(scope)-8:] + ":main")
	t.Cleanup(func() {
		if err := d.DeleteSnapshot(ctx, meta, name); err != nil {
			t.Errorf("NOT DELETED %s: %v", name, err)
		}
		if _, err := d.template(ctx, meta, "check", name); !errors.Is(err, sandbox.ErrNotFound) {
			t.Errorf("after the deletion: %v", err)
		}
	})
	snap, _, err := d.CreateSnapshot(ctx, meta, c, sandbox.SnapshotSpec{Name: name, Description: "ton618 live test"})
	if err != nil || snap.Ref != name || snap.SizeBytes < 20000000 {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	step(fmt.Sprintf("snapshot, %d MB", snap.SizeBytes>>20))
	start := func(size sandbox.Size, ref string) (sandbox.Conn, error) {
		n, _, _, err := d.Create(ctx, meta, sandbox.CreateSpec{Key: sandbox.NewSandboxID() + "-1", Size: size, FromSnapshot: ref, Metadata: map[string]string{"ton618.scope": scope, "ton618.thread": ""}})
		if n.Ref != "" {
			t.Cleanup(func() {
				if _, err := d.Kill(ctx, meta, permitOn(n.Ref)); err != nil {
					t.Errorf("NOT DELETED %s: %v", n.Ref, err)
				}
			})
		}
		return n, err
	}
	less := small
	less.DiskMB = 6144
	if _, err := start(less, name); !errors.Is(err, sandbox.ErrSnapshot) {
		t.Errorf("a smaller disk: %v", err)
	}
	if _, err := start(small, name+"-none"); !errors.Is(err, sandbox.ErrNotFound) {
		t.Errorf("a snapshot that isn't there: %v", err)
	}
	first := c
	defer func() { c = first }() // for the cleanup above
	if c, err = start(small, name); err != nil {
		t.Fatalf("from the snapshot: %v", err)
	}
	if got := sh("", `cat f.txt ~/h.txt; wc -c < web/big; pgrep -x sleep | wc -l; echo "$AGENT37_MANAGED_TOKEN"`); strings.Join(strings.Fields(got), " ") != "kept home 20000000 0 off" {
		t.Errorf("in the one from the snapshot: %q", got)
	}
	step("started from it, files are there")
}
