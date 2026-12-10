package node

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFixture(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const netDevFixture = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:  999999     100    0    0    0     0          0         0   999999     100    0    0    0     0       0          0
  eth0: 1048576    2000    0    0    0     0          0         0   524288    1500    0    0    0     0       0          0
  eth1:    1024      10    0    0    0     0          0         0     2048      20    0    0    0     0       0          0
`

func TestCgroupMetricsFromFixtures(t *testing.T) {
	cg, proc := t.TempDir(), t.TempDir()
	writeFixture(t, cg, map[string]string{
		"cpu.stat":       "usage_usec 1000000\nuser_usec 600000\nsystem_usec 400000\n",
		"cpu.max":        "150000 100000\n", // 1.5 CPUs
		"memory.current": "268435456\n",
		"memory.max":     "536870912\n",
		"memory.events":  "low 0\nhigh 0\nmax 3\noom 2\noom_kill 1\n",
		"pids.current":   "17\n",
	})
	writeFixture(t, proc, map[string]string{"net/dev": netDevFixture, "meminfo": "MemTotal:        2000000 kB\n"})

	m := NewCgroupMetrics(cg, proc, t.TempDir())
	clock := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }

	first, ok := m.Sample()
	if !ok {
		t.Fatal("first sample not ok")
	}
	if first.CPUPercent != 0 {
		t.Errorf("first sample has no delta, cpu = %v", first.CPUPercent)
	}
	if first.MemUsedBytes != 268435456 || first.MemLimitBytes != 536870912 || first.OOMKills != 1 || first.Processes != 17 {
		t.Errorf("memory/oom/pids = %+v", first)
	}
	if first.NetRxBytes != 1048576+1024 || first.NetTxBytes != 524288+2048 {
		t.Errorf("net = rx %d tx %d (loopback must be excluded)", first.NetRxBytes, first.NetTxBytes)
	}
	if first.DiskTotalBytes <= 0 || first.DiskUsedBytes < 0 || first.DiskUsedBytes > first.DiskTotalBytes {
		t.Errorf("disk = %d/%d", first.DiskUsedBytes, first.DiskTotalBytes)
	}
	if first.TS != "2026-12-11T00:00:00Z" {
		t.Errorf("ts = %s", first.TS)
	}

	// 15s later the cgroup used 11.25 CPU-seconds out of 1.5 CPUs * 15s = 50%.
	clock = clock.Add(15 * time.Second)
	writeFixture(t, cg, map[string]string{"cpu.stat": "usage_usec 12250000\n"})
	second, _ := m.Sample()
	if second.CPUPercent != 50 {
		t.Errorf("cpu = %v, want 50", second.CPUPercent)
	}

	// No limit: memory.max "max" falls back to MemTotal; cpu.max "max" uses host CPUs.
	writeFixture(t, cg, map[string]string{"memory.max": "max\n", "cpu.max": "max 100000\n"})
	third, _ := m.Sample()
	if third.MemLimitBytes != 2000000*1024 {
		t.Errorf("unlimited memory limit = %d", third.MemLimitBytes)
	}

	if _, ok := NewCgroupMetrics(t.TempDir(), proc, "/").Sample(); ok {
		t.Error("missing cpu.stat must report nothing")
	}
}

func TestHostMetricsFromFixtures(t *testing.T) {
	proc := t.TempDir()
	writeFixture(t, proc, map[string]string{
		"stat":    "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 50 0 50 350 50 0 0 0 0 0\n",
		"meminfo": "MemTotal:        4000000 kB\nMemFree:          500000 kB\nMemAvailable:    1000000 kB\n",
		"vmstat":  "pgfault 10\noom_kill 3\n",
		"net/dev": netDevFixture,
		"1/stat":  "x", "42/stat": "x", "self/stat": "x",
	})
	h := NewHostMetrics(proc, t.TempDir())
	first, ok := h.Sample()
	if !ok || first.CPUPercent != 0 {
		t.Fatalf("first = %+v ok=%v", first, ok)
	}
	if first.MemLimitBytes != 4000000*1024 || first.MemUsedBytes != 3000000*1024 || first.OOMKills != 3 || first.Processes != 2 {
		t.Errorf("host sample = %+v", first)
	}
	// +200 busy of +400 total jiffies = 50%.
	writeFixture(t, proc, map[string]string{"stat": "cpu  200 0 200 800 200 0 0 0 0 0\n"})
	if second, _ := h.Sample(); second.CPUPercent != 50 {
		t.Errorf("cpu = %v, want 50", second.CPUPercent)
	}
	if _, ok := NewHostMetrics(t.TempDir(), "/").Sample(); ok {
		t.Error("host without /proc/stat must report nothing")
	}
}

func TestParseGitCredential(t *testing.T) {
	in, err := ParseGitCredential(strings.NewReader("protocol=https\nhost=github.com\npath=acme/widgets.git\nusername=bob\ncapability[]=authtype\nwwwauth[]=Basic realm=\"GitHub\"\n\nignored=after-blank\n"))
	if err != nil {
		t.Fatal(err)
	}
	if in.Protocol != "https" || in.Host != "github.com" || in.Path != "acme/widgets.git" || in.Username != "bob" {
		t.Fatalf("parsed = %+v", in)
	}
	in, err = ParseGitCredential(strings.NewReader("url=https://user@github.com/acme/widgets.git\r\n"))
	if err != nil || in.Protocol != "https" || in.Host != "github.com" || in.Path != "acme/widgets.git" {
		t.Fatalf("url form = %+v, %v", in, err)
	}
	if _, err := ParseGitCredential(strings.NewReader("garbage\n")); err == nil {
		t.Fatal("malformed line accepted")
	}

	out := FormatGitCredential(CredentialResultPayload{Username: "x-access-token", Password: "ghs_1", ExpiresAt: "2026-12-11T01:00:00Z"})
	wantExpiry := time.Date(2026, 12, 11, 1, 0, 0, 0, time.UTC).Unix()
	if out != fmt.Sprintf("username=x-access-token\npassword=ghs_1\npassword_expiry_utc=%d\n", wantExpiry) {
		t.Fatalf("formatted = %q", out)
	}

	for raw, want := range map[string]string{
		"acme/widgets.git": "acme/widgets", "/acme/widgets/": "acme/widgets", "acme/widgets/info/refs": "acme/widgets",
		"acme": "", "": "",
	} {
		if got := RepoFromCredentialPath(raw); got != want {
			t.Errorf("RepoFromCredentialPath(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestDaemonSocketCredentialRoundTrip(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "w1sock")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "d.sock")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan CredentialRequestPayload, 1)
	served := make(chan error, 1)
	go func() {
		served <- ServeDaemonSocket(ctx, sock, func(_ context.Context, req CredentialRequestPayload) (CredentialResultPayload, error) {
			got <- req
			if req.Host != "github.com" {
				return CredentialResultPayload{}, os.ErrPermission
			}
			return CredentialResultPayload{Username: "x-access-token", Password: "ghs_2"}, nil
		})
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket never appeared")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st, _ := os.Stat(sock); st.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v", st.Mode().Perm())
	}

	reqCtx, reqCancel := context.WithTimeout(ctx, 3*time.Second)
	defer reqCancel()
	res, err := RequestCredentialViaSocket(reqCtx, sock, CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "a/b", ThreadID: "t1"})
	if err != nil || res.Password != "ghs_2" {
		t.Fatalf("round trip = %+v, %v", res, err)
	}
	if req := <-got; req.ThreadID != "t1" || req.Path != "a/b" {
		t.Fatalf("server saw %+v", req)
	}
	if _, err := RequestCredentialViaSocket(reqCtx, sock, CredentialRequestPayload{Host: "evil.example"}); err == nil {
		t.Fatal("expected error to propagate")
	}
	// A second server on the same live socket refuses instead of stealing it.
	if err := ServeDaemonSocket(ctx, sock, nil); err == nil || !strings.Contains(err.Error(), "already served") {
		t.Fatalf("second ServeDaemonSocket = %v", err)
	}
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("ServeDaemonSocket returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("socket server did not stop")
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Errorf("socket file left behind: %v", err)
	}
	if _, err := RequestCredentialViaSocket(context.Background(), sock, CredentialRequestPayload{}); err == nil || !strings.Contains(err.Error(), "not reachable") {
		t.Fatalf("expected unreachable daemon error, got %v", err)
	}
}

func TestResolveReadRootPath(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFixture(t, root, map[string]string{"repo/a.txt": "a"})
	writeFixture(t, outside, map[string]string{"secret": "s"})
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveReadRootPath([]string{root}, filepath.Join(root, "repo/a.txt")); err != nil {
		t.Errorf("inside root: %v", err)
	}
	for _, bad := range []string{
		filepath.Join(root, "../", filepath.Base(outside), "secret"),
		filepath.Join(root, "link"),
		"relative/path",
		filepath.Join(outside, "secret"),
	} {
		if _, err := ResolveReadRootPath([]string{root}, bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if _, err := ResolveReadRootPath(nil, filepath.Join(root, "repo/a.txt")); err == nil {
		t.Error("no roots must refuse")
	}
}
