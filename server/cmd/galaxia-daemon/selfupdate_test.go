package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

func TestDecideUpdateMode(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir()) // macOS: /var → /private/var
	bin := filepath.Join(dir, "galaxia-daemon")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	writable := func(string) error { return nil }
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	base := modeInput{Binary: bin, Version: "v0.2.1", RunsAs: "service", Service: true, Getenv: env(nil), Writable: writable}

	if m, _, target := decideUpdateMode(base); m != modeAuto || target != bin {
		t.Fatalf("service from install.sh = %s (%s)", m, target)
	}
	// The desktop app owns its daemon: never fight its updates.
	for _, in := range []modeInput{
		{Binary: bin, Version: "v0.2.1", RunsAs: "desktop", Service: true},
		{Binary: bin, Version: "v0.2.1", RunsAs: "service", Service: true, ManagedBy: "desktop"},
		{Binary: "/Users/me/.galaxia/bin/galaxia-daemon", Version: "v0.2.1", RunsAs: "service", Service: true},
		{Binary: "/Applications/Galaxia.app/Contents/Resources/bin/galaxia-daemon", Version: "v0.2.1", RunsAs: "service", Service: true},
		{Binary: "/tmp/.mount_TON618xyz/resources/bin/galaxia-daemon", Version: "v0.2.1", RunsAs: "service", Service: true},
	} {
		in.Getenv, in.Writable = env(nil), writable
		if m, _, _ := decideUpdateMode(in); m != modeDesktop {
			t.Fatalf("%+v = %s, want desktop", in, m)
		}
	}
	// Opt out.
	for _, v := range []string{"0", "false", "off"} {
		in := base
		in.Getenv = env(map[string]string{autoUpdateEnv: v})
		if m, reason, _ := decideUpdateMode(in); m != modeOff || !strings.Contains(reason, autoUpdateEnv) {
			t.Fatalf("%s=%s = %s (%s)", autoUpdateEnv, v, m, reason)
		}
	}
	in := base
	in.Getenv = env(map[string]string{autoUpdateEnv: "1"})
	if m, _, _ := decideUpdateMode(in); m != modeAuto {
		t.Fatalf("%s=1 = %s", autoUpdateEnv, m)
	}
	// Development builds and package managers.
	for _, v := range []string{"dev", "", "v0.2.1-3-gabc1234", "v0.2.1-dirty"} {
		in := base
		in.Version = v
		if m, _, _ := decideUpdateMode(in); m != modeDev {
			t.Fatalf("version %q = %s", v, m)
		}
	}
	for _, p := range []string{"/opt/homebrew/Cellar/galaxia/0.2.1/bin/galaxia-daemon", "/usr/bin/galaxia-daemon", "/nix/store/abc/bin/galaxia-daemon"} {
		in := base
		in.Binary = p
		if m, _, _ := decideUpdateMode(in); m != modeManaged {
			t.Fatalf("%s = %s", p, m)
		}
	}
	in = base
	in.Writable = func(string) error { return os.ErrPermission }
	if m, _, _ := decideUpdateMode(in); m != modeManaged {
		t.Fatalf("read-only dir = %s", m)
	}
	in = base
	in.Service, in.RunsAs = false, "terminal"
	if m, _, _ := decideUpdateMode(in); m != modeTerminal || !m.manualAllowed() {
		t.Fatalf("terminal = %s", m)
	}
	// A symlinked install updates its target.
	link := filepath.Join(dir, "link")
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	in = base
	in.Binary = link
	if _, _, target := decideUpdateMode(in); target != bin {
		t.Fatalf("symlink target = %s", target)
	}
}

// fakeRelease serves a daemon release the way the server (/api/daemon/release) and GitHub do.
type fakeRelease struct {
	srv       *httptest.Server
	version   string
	asset     []byte
	sums      string // checksums file
	digest    string // the release's own sha256 (GitHub digest)
	downloads int
	mu        sync.Mutex
}

func newFakeRelease(t *testing.T, version string, asset []byte) *fakeRelease {
	t.Helper()
	f := &fakeRelease{version: version, asset: asset}
	sum := sha256.Sum256(asset)
	f.sums = hex.EncodeToString(sum[:]) + "  " + selfupdate.AssetName("galaxia", "linux", "amd64") + "\n"
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/api/daemon/release":
			fmt.Fprintf(w, `{"source":"server","version":%q,"assetName":%q,"url":%q,"checksumsUrl":%q,"sha256":%q}`,
				f.version, selfupdate.AssetName("galaxia", "linux", "amd64"), f.srv.URL+"/downloads/daemon/bin", f.srv.URL+"/downloads/daemon/sums", f.digest)
		case "/downloads/daemon/bin":
			f.downloads++
			_, _ = w.Write(f.asset)
		case "/downloads/daemon/sums":
			_, _ = w.Write([]byte(f.sums))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type testUpdater struct {
	*updater
	bin     string
	config  string
	logs    *strings.Builder
	reports []updateStatus
	mu      *sync.Mutex
}

func newTestUpdater(t *testing.T, server string, current string) testUpdater {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "galaxia-daemon")
	if err := os.WriteFile(bin, []byte("old binary "+current), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "daemon.json")
	logs := &strings.Builder{}
	mu := &sync.Mutex{}
	tu := testUpdater{bin: bin, config: cfg, logs: logs, mu: mu}
	u := newUpdater(updaterConfig{
		ConfigPath: cfg, Server: server, Mode: modeAuto, Reason: "test", Binary: bin,
		Logf:      func(f string, a ...any) { mu.Lock(); fmt.Fprintf(logs, f+"\n", a...); mu.Unlock() },
		Connected: func() bool { return true },
	})
	u.current, u.goos, u.goarch = current, "linux", "amd64"
	u.settle = 10 * time.Millisecond
	// The "binary" is a script-less blob; `version` is faked from the downloaded bytes.
	u.runVersion = func(path string) (string, error) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if v, ok := strings.CutPrefix(string(raw), "daemon "); ok {
			return v, nil
		}
		return "", errors.New("exec format error")
	}
	tu.updater = u
	u.report = func(st updateStatus) { mu.Lock(); tu.reports = append(tu.reports, st); mu.Unlock() }
	return tu
}

func (tu testUpdater) logText() string {
	tu.mu.Lock()
	defer tu.mu.Unlock()
	return tu.logs.String()
}

func TestSelfUpdateInstallsVerifiedRelease(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")

	wait := tu.cycle(context.Background(), false)
	if wait < 5*time.Hour {
		t.Fatalf("next check in %s, want ~6h", wait)
	}
	got, _ := os.ReadFile(tu.bin)
	if string(got) != "daemon v0.2.2" {
		t.Fatalf("binary = %q", got)
	}
	if bak, _ := os.ReadFile(tu.bin + ".bak"); string(bak) != "old binary v0.2.1" {
		t.Fatalf("backup = %q", bak)
	}
	if st, err := os.Stat(tu.bin); err != nil || st.Mode().Perm()&0o111 == 0 {
		t.Fatalf("not executable: %v %v", st, err)
	}
	rec := tu.store.load()
	if rec.Installed == nil || rec.Installed.Version != "v0.2.2" || rec.Installed.Previous != "v0.2.1" || !rec.Installed.ConnectedBefore || rec.Latest != "v0.2.2" {
		t.Fatalf("record = %+v", rec)
	}
	if last, _ := tu.lastStatus(); last.State != "installed" || last.Version != "v0.2.2" {
		t.Fatalf("status = %+v", last)
	}
	logs := tu.logText()
	for _, want := range []string{"downloading checksums", "sha256", "the new binary runs", "installed v0.2.2"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log lacks %q:\n%s", want, logs)
		}
	}
	// No temp files left next to the binary.
	entries, _ := os.ReadDir(filepath.Dir(tu.bin))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".update-") {
			t.Fatalf("left %s behind", e.Name())
		}
	}
	// A second cycle does not download again: the new version waits for the idle restart.
	tu.cycle(context.Background(), false)
	if rel.downloads != 1 {
		t.Fatalf("downloads = %d", rel.downloads)
	}
}

func TestSelfUpdateChecksumMismatchNoSwap(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	rel.sums = strings.Repeat("0", 64) + "  " + selfupdate.AssetName("galaxia", "linux", "amd64") + "\n"
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")

	wait := tu.cycle(context.Background(), false)
	if got, _ := os.ReadFile(tu.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("swapped despite a checksum mismatch: %q", got)
	}
	if _, err := os.Stat(tu.bin + ".bak"); err == nil {
		t.Fatal("made a backup for a failed update")
	}
	if wait != updateRetryBase {
		t.Fatalf("retry in %s, want %s", wait, updateRetryBase)
	}
	if last, _ := tu.lastStatus(); last.State != "failed" || !strings.Contains(last.Message, "checksum mismatch") {
		t.Fatalf("status = %+v", last)
	}
	if !strings.Contains(tu.logText(), "checksum mismatch") {
		t.Fatalf("log = %s", tu.logText())
	}
	// Backs off, doubling, at most a day.
	if w := tu.cycle(context.Background(), false); w != 2*updateRetryBase {
		t.Fatalf("second retry in %s", w)
	}
	if retryDelay(20) != updateRetryMax {
		t.Fatal("backoff must stop at a day")
	}
	if rec := tu.store.load(); rec.Failures != 2 || rec.NextCheckAt == "" {
		t.Fatalf("record = %+v", rec)
	}
}

func TestSelfUpdateRejectsDigestDisagreement(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	rel.digest = strings.Repeat("a", 64) // the release says something else than the checksums file
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)
	if got, _ := os.ReadFile(tu.bin); string(got) != "old binary v0.2.1" || rel.downloads != 0 {
		t.Fatalf("binary = %q, downloads = %d", got, rel.downloads)
	}
}

func TestSelfUpdateBinaryThatDoesNotRun(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("garbage"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)
	if got, _ := os.ReadFile(tu.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("swapped in a binary that does not run: %q", got)
	}
	// One that runs but reports another version is refused too.
	rel2 := newFakeRelease(t, "v0.2.2", []byte("daemon v0.1.0"))
	tu2 := newTestUpdater(t, rel2.srv.URL, "v0.2.1")
	tu2.cycle(context.Background(), false)
	if got, _ := os.ReadFile(tu2.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("swapped in the wrong version: %q", got)
	}
}

func TestSelfUpdateUpToDateAndForeignURLs(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.1", []byte("daemon v0.2.1"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)
	if last, _ := tu.lastStatus(); last.State != "up_to_date" || rel.downloads != 0 {
		t.Fatalf("status = %+v downloads = %d", last, rel.downloads)
	}
	src := newReleaseSource("https://galaxia.example")
	for url, ok := range map[string]bool{
		"https://galaxia.example/downloads/daemon/galaxia-daemon-linux-amd64":            true,
		"https://github.com/SnowingFox/ton618/releases/download/v0.2.2/galaxia-daemon-x": true,
		"http://galaxia.example/downloads/daemon/x":                                      false,
		"https://evil.example/galaxia-daemon":                                            false,
		"https://github.com/SnowingFox/ton618/archive/main.zip":                          false,
	} {
		if src.allowed(url) != ok {
			t.Errorf("allowed(%s) = %v", url, !ok)
		}
	}
}

// A server-hosted build behind a proxy that rewrote Host still downloads from the paired server.
func TestServerBuildURLsFollowThePairedServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"source":"server","version":"v0.2.2","assetName":"galaxia-daemon-linux-amd64","url":"http://internal:8618/downloads/daemon/galaxia-daemon-linux-amd64","checksumsUrl":"http://internal:8618/downloads/daemon/galaxia-daemon-checksums.txt"}`)
	}))
	defer srv.Close()
	src := newReleaseSource(srv.URL)
	rel, err := src.latest(context.Background(), "linux", "amd64")
	if err != nil || rel.URL != srv.URL+"/downloads/daemon/galaxia-daemon-linux-amd64" || !src.allowed(rel.URL) || !src.allowed(rel.ChecksumsURL) {
		t.Fatalf("rel = %+v, %v", rel, err)
	}
}

// A server from before TON-198 has no /api/daemon/release: the daemon asks GitHub itself.
func TestReleaseSourceFallsBackToGitHub(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v0.2.2","assets":[{"name":"galaxia-daemon-linux-amd64","browser_download_url":"https://github.com/o/r/releases/download/v0.2.2/galaxia-daemon-linux-amd64"},{"name":"galaxia-daemon-checksums.txt","browser_download_url":"https://github.com/o/r/releases/download/v0.2.2/galaxia-daemon-checksums.txt"}]}`)
	}))
	defer gh.Close()
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized, http.StatusServiceUnavailable} {
		old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		src := newReleaseSource(old.URL)
		src.github.APIBase = gh.URL
		rel, err := src.latest(context.Background(), "linux", "amd64")
		old.Close()
		if err != nil || rel.Version != "v0.2.2" || rel.Source != "github" || rel.AssetName != "galaxia-daemon-linux-amd64" {
			t.Fatalf("HTTP %d: rel = %+v, %v", status, rel, err)
		}
	}
}

func TestUpdateRequestNow(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	res := tu.requestNow(node.UpdateCheckPayload{RequestedBy: "usr-1"})
	if !res.Accepted || res.State != "checking" {
		t.Fatalf("res = %+v", res)
	}
	select {
	case manual := <-tu.kick:
		if !manual {
			t.Fatal("kick not marked manual")
		}
	default:
		t.Fatal("no check was started")
	}
	off := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	off.mode, off.reason = modeDesktop, "the desktop app updates it"
	if res := off.requestNow(node.UpdateCheckPayload{}); res.Accepted || !strings.Contains(res.Message, "desktop") {
		t.Fatalf("desktop = %+v", res)
	}
}

// A version that crashes on start is rolled back after trialMaxStarts tries.
func TestSelfUpdateRollbackAfterFailedStarts(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)

	// The service restarted on the new binary: now it is v0.2.2.
	next := &updater{binary: tu.bin, current: "v0.2.2", store: tu.store, now: time.Now, logf: tu.logf}
	for i := 1; i <= trialMaxStarts; i++ {
		if next.beginTrial() {
			t.Fatalf("rolled back on start %d", i)
		}
	}
	if !next.beginTrial() {
		t.Fatal("did not roll back after too many failed starts")
	}
	if got, _ := os.ReadFile(tu.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("binary after rollback = %q", got)
	}
	rec := tu.store.load()
	if rec.Installed != nil || rec.RolledBack == nil || rec.RolledBack.Version != "v0.2.2" || rec.RolledBack.To != "v0.2.1" {
		t.Fatalf("record = %+v", rec)
	}
	// The old version does not install the failed one again automatically for a day…
	back := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	back.bin, back.binary, back.store = tu.bin, tu.bin, tu.store
	back.cycle(context.Background(), false)
	if got, _ := os.ReadFile(tu.bin); string(got) != "old binary v0.2.1" || rel.downloads != 1 {
		t.Fatalf("retried a rolled-back version: %q (downloads %d)", got, rel.downloads)
	}
	// …unless a person asks.
	back.cycle(context.Background(), true)
	if got, _ := os.ReadFile(tu.bin); string(got) != "daemon v0.2.2" {
		t.Fatalf("manual update after rollback: %q", got)
	}
}

// A version that runs but never connects (when the old one did) is rolled back after the window.
func TestSelfUpdateRollbackWhenNotConnecting(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)

	next := newTestUpdater(t, rel.srv.URL, "v0.2.2")
	next.bin, next.binary, next.store = tu.bin, tu.bin, tu.store
	next.connected = func() bool { return false }
	if next.beginTrial() {
		t.Fatal("rolled back on the first start")
	}
	restarted := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go next.watchTrialWithin(ctx, 30*time.Millisecond, func() bool { return true }, func() { close(restarted) })
	select {
	case <-restarted:
	case <-time.After(3 * time.Second):
		t.Fatal("no rollback when the new version could not connect")
	}
	if got, _ := os.ReadFile(tu.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("binary after rollback = %q", got)
	}

	// One that connects is kept.
	rel3 := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu3 := newTestUpdater(t, rel3.srv.URL, "v0.2.1")
	tu3.cycle(context.Background(), false)
	ok := newTestUpdater(t, rel3.srv.URL, "v0.2.2")
	ok.bin, ok.binary, ok.store = tu3.bin, tu3.bin, tu3.store
	ok.beginTrial()
	done := make(chan struct{})
	go func() {
		ok.watchTrialWithin(context.Background(), time.Second, func() bool { return true }, func() { t.Error("rolled back a working version") })
		close(done)
	}()
	ok.markConnected()
	<-done
	if rec := ok.store.load(); rec.Installed == nil || !rec.Installed.Confirmed {
		t.Fatalf("record = %+v", rec)
	}
	if got, _ := os.ReadFile(tu3.bin); string(got) != "daemon v0.2.2" {
		t.Fatalf("binary = %q", got)
	}
	// Later checks keep saying "updated" for a day.
	ok.cycle(context.Background(), false)
	if last, _ := ok.lastStatus(); last.State != "updated" || last.Message != "from v0.2.1" {
		t.Fatalf("status after the next check = %+v", last)
	}
}

func TestManualRollback(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "galaxia-daemon")
	store := &updateStore{path: filepath.Join(dir, "daemon.update.json")}
	if _, err := manualRollback(bin, store, time.Now); err == nil {
		t.Fatal("rolled back without a .bak")
	}
	_ = os.WriteFile(bin, []byte("new"), 0o755)
	_ = os.WriteFile(bin+".bak", []byte("garbage"), 0o755)
	if _, err := manualRollback(bin, store, time.Now); err == nil {
		t.Fatal("rolled back to a .bak that does not run")
	}
	_ = os.WriteFile(bin+".bak", []byte("#!/bin/sh\necho v0.2.0\n"), 0o755)
	prev, err := manualRollback(bin, store, time.Now)
	if err != nil || prev != "v0.2.0" {
		t.Fatalf("prev = %q, %v", prev, err)
	}
	if got, _ := os.ReadFile(bin); !strings.Contains(string(got), "v0.2.0") {
		t.Fatalf("binary = %q", got)
	}
}

func TestFirstWaitRespectsBackoffAndLastCheck(t *testing.T) {
	tu := newTestUpdater(t, "", "v0.2.1")
	if w := tu.firstWait(); w < 30*time.Second || w > 5*time.Minute {
		t.Fatalf("fresh start waits %s", w)
	}
	now := time.Now()
	tu.store.change(func(r *updateRecord) { r.LastCheckAt = now.Add(-time.Hour).UTC().Format(time.RFC3339Nano) })
	if w := tu.firstWait(); w < 4*time.Hour {
		t.Fatalf("checked an hour ago, waits only %s", w)
	}
	tu.store.change(func(r *updateRecord) {
		r.LastCheckAt = ""
		r.NextCheckAt = now.Add(10 * time.Hour).UTC().Format(time.RFC3339Nano)
	})
	if w := tu.firstWait(); w < 9*time.Hour {
		t.Fatalf("backoff ignored: %s", w)
	}
}

func TestServiceKeepsAutoUpdateOptOut(t *testing.T) {
	got := captureEnv(func(k string) string {
		if k == autoUpdateEnv {
			return "0"
		}
		return ""
	}, "/home/me")
	if got[autoUpdateEnv] != "0" {
		t.Fatalf("the service must keep %s: %v", autoUpdateEnv, got)
	}
}

// An installed version whose file was replaced since (install.sh, a person) no longer blocks
// checks: the daemon forgets it and checks again.
func TestSelfUpdateForgetsReplacedInstall(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)
	if tu.pendingInstall() == nil {
		t.Fatal("the fresh install is pending")
	}
	// Someone puts another binary in place before the restart.
	if err := os.WriteFile(tu.bin, []byte("daemon v0.2.1 rebuilt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if tu.pendingInstall() != nil {
		t.Fatal("a replaced install still counts as pending")
	}
	if rec := tu.store.load(); rec.Installed != nil {
		t.Fatalf("record = %+v", rec.Installed)
	}
	tu.cycle(context.Background(), true)
	if got, _ := os.ReadFile(tu.bin); string(got) != "daemon v0.2.2" || rel.downloads != 2 {
		t.Fatalf("binary = %q downloads = %d", got, rel.downloads)
	}
}

// The watchdog (the previous binary, outside the service) rolls back a version that never
// started, and leaves alone one that did, or a file someone else put there.
func TestRestartWatchdog(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)
	logf := func(string, ...any) {}

	// Confirmed in time: nothing to do.
	tu.store.change(func(r *updateRecord) { r.Installed.Confirmed = true })
	if code := watchRestart(tu.store, "v0.2.2", 50*time.Millisecond, logf); code != 0 {
		t.Fatalf("code = %d", code)
	}
	if got, _ := os.ReadFile(tu.bin); string(got) != "daemon v0.2.2" {
		t.Fatalf("binary = %q", got)
	}

	// Replaced by something else: left alone.
	tu.store.change(func(r *updateRecord) { r.Installed.Confirmed = false })
	_ = os.WriteFile(tu.bin, []byte("someone else's"), 0o755)
	watchRestart(tu.store, "v0.2.2", 50*time.Millisecond, logf)
	if got, _ := os.ReadFile(tu.bin); string(got) != "someone else's" {
		t.Fatalf("watchdog touched a replaced binary: %q", got)
	}

	// Never started: rolled back.
	_ = os.WriteFile(tu.bin, []byte("daemon v0.2.2"), 0o755)
	watchRestart(tu.store, "v0.2.2", 50*time.Millisecond, logf)
	if got, _ := os.ReadFile(tu.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("binary after watchdog = %q", got)
	}
	if rec := tu.store.load(); rec.RolledBack == nil || rec.RolledBack.Version != "v0.2.2" {
		t.Fatalf("record = %+v", rec)
	}
}

// A new version that can't connect while the server itself is down is not rolled back.
func TestSelfUpdateNoRollbackWhenServerDown(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)

	next := newTestUpdater(t, rel.srv.URL, "v0.2.2")
	next.bin, next.binary, next.store = tu.bin, tu.bin, tu.store
	next.connected = func() bool { return false }
	next.serverUp = func() bool { return false }
	next.beginTrial()
	next.watchTrialWithin(context.Background(), 20*time.Millisecond, func() bool { return true }, func() { t.Error("restarted during a server outage") })
	if got, _ := os.ReadFile(tu.bin); string(got) != "daemon v0.2.2" {
		t.Fatalf("rolled back during a server outage: %q", got)
	}
}

// Writers in separate processes share the record; each change is a locked read-modify-write.
func TestUpdateStoreConcurrentChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.update.json")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := &updateStore{path: path} // separate stores: no shared mutex, like separate processes
			s.change(func(r *updateRecord) { r.Failures++ })
		}()
	}
	wg.Wait()
	if got := (&updateStore{path: path}).load().Failures; got != 20 {
		t.Fatalf("failures = %d, want 20 (lost updates)", got)
	}
}

// TON-187: a v0.2.x service was installed with TON618_DAEMON_AUTO_UPDATE=0. After the rename the
// opt-out must still hold, a reinstalled service keeps it, and the new name wins when both are set.
func TestAutoUpdateOptOutReadsThePreRenameName(t *testing.T) {
	base := modeInput{Binary: "/usr/local/bin/galaxia-daemon", Version: "v0.3.0", RunsAs: "service", Service: true,
		Writable: func(string) error { return nil }}
	in := base
	in.Getenv = func(k string) string {
		if k == legacyAutoUpdateEnv {
			return "0"
		}
		return ""
	}
	if m, reason, _ := decideUpdateMode(in); m != modeOff || !strings.Contains(reason, legacyAutoUpdateEnv) {
		t.Fatalf("legacy opt-out = %s (%s), want off", m, reason)
	}
	in.Getenv = func(k string) string {
		switch k {
		case autoUpdateEnv:
			return "1"
		case legacyAutoUpdateEnv:
			return "0"
		}
		return ""
	}
	if m, _, _ := decideUpdateMode(in); m == modeOff {
		t.Fatalf("%s=1 must win over %s=0", autoUpdateEnv, legacyAutoUpdateEnv)
	}
	got := captureEnv(func(k string) string {
		if k == legacyAutoUpdateEnv {
			return "0"
		}
		return ""
	}, "/home/me")
	if got[legacyAutoUpdateEnv] != "0" {
		t.Fatalf("a reinstalled service must keep %s: %v", legacyAutoUpdateEnv, got)
	}
}
