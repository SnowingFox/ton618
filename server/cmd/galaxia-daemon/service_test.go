package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testSpec(dir string) serviceSpec {
	return serviceSpec{
		Label:      "ai.galaxia.daemon.test",
		Binary:     "/opt/homebrew/bin/galaxia-daemon",
		ConfigPath: filepath.Join(dir, "daemon.json"),
		LogPath:    filepath.Join(dir, "logs", "daemon.log"),
		Home:       "/Users/me",
		Env:        map[string]string{"PATH": "/opt/homebrew/bin:/usr/bin", "LANG": "en_US.UTF-8"},
	}
}

func TestLaunchdPlist(t *testing.T) {
	spec := testSpec("/tmp/x")
	spec.Env["HTTPS_PROXY"] = "http://a&b<c>"
	got := launchdPlist(spec)
	for _, want := range []string{
		"<key>Label</key>\n\t<string>ai.galaxia.daemon.test</string>",
		"<string>/opt/homebrew/bin/galaxia-daemon</string>\n\t\t<string>run</string>\n\t\t<string>--config</string>\n\t\t<string>/tmp/x/daemon.json</string>\n\t\t<string>--service</string>\n\t\t<string>ai.galaxia.daemon.test</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>\n\t<true/>",
		"<key>StandardOutPath</key>\n\t<string>/tmp/x/logs/daemon.log</string>",
		"<key>StandardErrorPath</key>\n\t<string>/tmp/x/logs/daemon.log</string>",
		"<key>HTTPS_PROXY</key>\n\t\t<string>http://a&amp;b&lt;c&gt;</string>",
		"<key>WorkingDirectory</key>\n\t<string>/Users/me</string>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plist missing %q\n%s", want, got)
		}
	}
	// Deterministic: equal specs render byte-identical files (idempotent install).
	if launchdPlist(spec) != got {
		t.Fatal("plist is not deterministic")
	}
	// Env keys are sorted.
	if strings.Index(got, "<key>HTTPS_PROXY</key>") > strings.Index(got, "<key>LANG</key>") ||
		strings.Index(got, "<key>LANG</key>") > strings.Index(got, "<key>PATH</key>") {
		t.Fatal("env keys not sorted")
	}
	if strings.Contains(got, "ton_nt_") {
		t.Fatal("plist must never hold a token")
	}
}

func TestSystemdUnit(t *testing.T) {
	spec := testSpec("/home/me/.galaxia")
	spec.Binary = "/home/me/.local/bin/galaxia-daemon"
	spec.Env["X"] = `a "b" 100% $HOME`
	user := systemdUnit(spec, true, false)
	for _, want := range []string{
		`ExecStart="/home/me/.local/bin/galaxia-daemon" "run" "--config" "/home/me/.galaxia/daemon.json" "--service" "ai.galaxia.daemon.test"`,
		"Restart=always\n",
		"RestartSec=5\n",
		"StartLimitIntervalSec=0\n",
		"StandardOutput=append:/home/me/.galaxia/logs/daemon.log\n",
		"StandardError=append:/home/me/.galaxia/logs/daemon.log\n",
		"WantedBy=default.target\n",
		`Environment="X=a \"b\" 100%% $$HOME"`,
		`Environment="PATH=/opt/homebrew/bin:/usr/bin"`,
	} {
		if !strings.Contains(user, want) {
			t.Errorf("unit missing %q\n%s", want, user)
		}
	}
	old := systemdUnit(spec, false, false)
	if strings.Contains(old, "StandardOutput=") {
		t.Error("systemd < 240 must log to the journal, not append:")
	}
	if sys := systemdUnit(spec, true, true); !strings.Contains(sys, "WantedBy=multi-user.target") {
		t.Error("root install must be wanted by multi-user.target")
	}
	if systemdUnitName(defaultServiceLabel) != "galaxia-daemon.service" || systemdUnitName("t.x") != "t.x.service" {
		t.Error("unit names")
	}
}

func TestServiceLabelAndLogPath(t *testing.T) {
	t.Setenv("GALAXIA_SERVICE_LABEL", "")
	if serviceLabel("") != defaultServiceLabel || serviceLabel(" x.y ") != "x.y" {
		t.Error("serviceLabel default/flag")
	}
	t.Setenv("GALAXIA_SERVICE_LABEL", "env.label")
	if serviceLabel("") != "env.label" {
		t.Error("serviceLabel env")
	}
	for _, bad := range []string{"", "a/b", "../x", "a b", "-x"} {
		if validLabel(bad) == nil {
			t.Errorf("label %q accepted", bad)
		}
	}
	t.Setenv("XDG_STATE_HOME", "")
	if got := logPathFor("darwin", "/Users/me", defaultServiceLabel, false); got != "/Users/me/Library/Logs/galaxia/daemon.log" {
		t.Errorf("darwin log = %s", got)
	}
	if got := logPathFor("darwin", "/Users/me", "t.x", false); got != "/Users/me/Library/Logs/galaxia/t.x.log" {
		t.Errorf("darwin test-label log = %s", got)
	}
	if got := logPathFor("linux", "/home/me", defaultServiceLabel, false); got != "/home/me/.local/state/galaxia/daemon.log" {
		t.Errorf("linux log = %s", got)
	}
	if got := logPathFor("linux", "/root", defaultServiceLabel, true); got != "/var/log/galaxia/daemon.log" {
		t.Errorf("root log = %s", got)
	}
}

func TestCaptureEnv(t *testing.T) {
	env := map[string]string{
		"PATH":         "/a/bin:relative:/a/bin:/usr/bin",
		"HTTPS_PROXY":  "http://proxy:1",
		"GITHUB_TOKEN": "ghp_secret",
		"LANG":         "C",
	}
	got := captureEnv(func(k string) string { return env[k] }, "/home/me")
	if _, ok := got["GITHUB_TOKEN"]; ok {
		t.Fatal("secrets must not be copied into the service")
	}
	if got["HTTPS_PROXY"] != "http://proxy:1" || got["LANG"] != "C" {
		t.Fatalf("env = %v", got)
	}
	path := strings.Split(got["PATH"], ":")
	if path[0] != "/a/bin" || path[1] != "/usr/bin" || strings.Count(got["PATH"], "/a/bin") != 1 || strings.Contains(got["PATH"], "relative") {
		t.Fatalf("PATH = %s", got["PATH"])
	}
	if !strings.Contains(got["PATH"], "/home/me/.local/bin") || !strings.Contains(got["PATH"], "/opt/homebrew/bin") {
		t.Fatalf("PATH lacks tool dirs: %s", got["PATH"])
	}
}

// fakeLaunchctl records launchctl calls and keeps a tiny model of what is loaded.
type fakeLaunchctl struct {
	mu       sync.Mutex
	calls    []string
	loaded   bool
	disabled bool
	pid      int
}

func (f *fakeLaunchctl) run(name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if name != "launchctl" || len(args) == 0 {
		return "", errors.New("unexpected " + call)
	}
	switch args[0] {
	case "print":
		if strings.HasSuffix(args[1], "/ai.galaxia.daemon.test") {
			if !f.loaded {
				return "", errors.New("not loaded")
			}
			return "state = running\n\tpid = 4242\n\tlast exit code = (never exited)\n", nil
		}
		return "", nil // the domain exists
	case "print-disabled":
		if f.disabled {
			return `"ai.galaxia.daemon.test" => disabled`, nil
		}
		return `"ai.galaxia.daemon.test" => enabled`, nil
	case "bootstrap":
		f.loaded = true
	case "bootout":
		f.loaded = false
	case "enable":
		f.disabled = false
	case "disable":
		f.disabled = true
	case "kickstart":
		if !f.loaded {
			return "", errors.New("not loaded")
		}
	}
	return "", nil
}

func (f *fakeLaunchctl) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestLaunchdInstallIdempotent(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeLaunchctl{}
	m := &launchdManager{label: "ai.galaxia.daemon.test", agentsDir: filepath.Join(dir, "LaunchAgents"), uid: 501, domain: "gui/501", run: fake.run, sleep: func(time.Duration) {}}
	spec := testSpec(dir)

	changed, err := m.Install(spec)
	if err != nil || !changed {
		t.Fatalf("first install: changed=%v err=%v", changed, err)
	}
	if fake.count("launchctl bootstrap gui/501 "+m.UnitPath()) != 1 {
		t.Fatalf("calls = %v", fake.calls)
	}
	raw, _ := os.ReadFile(m.UnitPath())
	if string(raw) != launchdPlist(spec) {
		t.Fatal("plist on disk differs from the rendered one")
	}
	if st, err := os.Stat(filepath.Dir(spec.LogPath)); err != nil || !st.IsDir() {
		t.Fatal("log directory not created")
	}

	// Same spec, running: nothing is reloaded.
	changed, err = m.Install(spec)
	if err != nil || changed {
		t.Fatalf("second install: changed=%v err=%v", changed, err)
	}
	if fake.count("launchctl bootstrap") != 1 || fake.count("launchctl bootout") != 0 {
		t.Fatalf("idempotent install reloaded: %v", fake.calls)
	}

	// A new binary path (upgrade to another location): rewritten and reloaded.
	spec.Binary = "/usr/local/bin/galaxia-daemon"
	if changed, err = m.Install(spec); err != nil || !changed {
		t.Fatalf("changed install: changed=%v err=%v", changed, err)
	}
	if fake.count("launchctl bootout") != 1 || fake.count("launchctl bootstrap") != 2 {
		t.Fatalf("calls = %v", fake.calls)
	}

	st, _ := m.Status()
	if !st.Installed || !st.Running || !st.Enabled || st.PID != 4242 {
		t.Fatalf("status = %+v", st)
	}

	// Stop disables it (stays off across logins); Start re-enables.
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	if st, _ := m.Status(); st.Running || st.Enabled {
		t.Fatalf("after stop: %+v", st)
	}
	// Install after stop turns it back on (re-running pair).
	if changed, err = m.Install(spec); err != nil || !changed {
		t.Fatalf("install after stop: changed=%v err=%v", changed, err)
	}
	if st, _ := m.Status(); !st.Running || !st.Enabled {
		t.Fatalf("after reinstall: %+v", st)
	}

	if err := m.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.UnitPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("plist left behind")
	}
	if err := m.Uninstall(); err != nil {
		t.Fatalf("second uninstall: %v", err)
	}
	if err := m.Start(); !errors.Is(err, errServiceNotInstalled) {
		t.Fatalf("start without install = %v", err)
	}
}

// fakeSystemctl models systemctl --user for one unit.
type fakeSystemctl struct {
	calls   []string
	active  bool
	enabled bool
	linger  string
	lingerE error
}

func (f *fakeSystemctl) run(name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	switch name {
	case "loginctl":
		if args[0] == "show-user" {
			return f.linger, nil
		}
		if args[0] == "enable-linger" {
			return "", f.lingerE
		}
	case "systemctl":
		a := args
		if a[0] == "--user" {
			a = a[1:]
		}
		switch a[0] {
		case "show":
			state, file := "inactive", "disabled"
			if f.active {
				state = "active"
			}
			if f.enabled {
				file = "enabled"
			}
			return "ActiveState=" + state + "\nUnitFileState=" + file + "\nMainPID=77\nExecMainStatus=0\n", nil
		case "enable":
			f.enabled = true
			if len(a) > 1 && a[1] == "--now" {
				f.active = true
			}
		case "disable":
			f.enabled = false
			f.active = false
		case "restart":
			f.active = true
		}
	}
	return "", nil
}

func TestSystemdInstallIdempotentAndLinger(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeSystemctl{linger: "no", lingerE: errors.New("access denied")}
	m := &systemdManager{label: "ai.galaxia.daemon.test", unitDir: filepath.Join(dir, "systemd", "user"), user: "me", appendLogs: true, run: fake.run}
	spec := testSpec(dir)

	changed, err := m.Install(spec)
	if err != nil || !changed {
		t.Fatalf("install: %v %v", changed, err)
	}
	want := []string{"systemctl --user daemon-reload", "systemctl --user enable ai.galaxia.daemon.test.service", "systemctl --user restart ai.galaxia.daemon.test.service"}
	for _, w := range want {
		found := false
		for _, c := range fake.calls {
			found = found || c == w
		}
		if !found {
			t.Errorf("missing call %q in %v", w, fake.calls)
		}
	}
	notes := strings.Join(m.Notes(), "\n")
	if !strings.Contains(notes, "sudo loginctl enable-linger me") {
		t.Fatalf("no linger note: %q", notes)
	}

	before := len(fake.calls)
	if changed, err = m.Install(spec); err != nil || changed {
		t.Fatalf("second install: %v %v", changed, err)
	}
	for _, c := range fake.calls[before:] {
		if strings.Contains(c, "restart") || strings.Contains(c, "daemon-reload") {
			t.Fatalf("idempotent install restarted: %v", fake.calls[before:])
		}
	}

	// Lingering allowed: turned on, with a note saying so.
	fake2 := &fakeSystemctl{linger: "no"}
	m2 := &systemdManager{label: "t2", unitDir: filepath.Join(dir, "u2"), user: "me", run: fake2.run}
	if _, err := m2.Install(spec); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(m2.Notes(), " "), "Turned on lingering") {
		t.Fatalf("notes = %v", m2.Notes())
	}

	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	if st, _ := m.Status(); st.Running || st.Enabled {
		t.Fatalf("after stop %+v", st)
	}
	if err := m.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.UnitPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unit left behind")
	}
}

func TestStateFileAndLock(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "daemon.json")
	if statePathFor(cfg) != filepath.Join(dir, "daemon.state.json") || lockPathFor(cfg) != filepath.Join(dir, "daemon.lock") {
		t.Fatal("derived paths")
	}
	w := newStateWriter(statePathFor(cfg), daemonState{PID: os.Getpid(), RunsAs: "service", NodeID: "device-1"})
	st, err := readState(statePathFor(cfg))
	if err != nil || st.Connected || !st.live() || st.RunsAs != "service" {
		t.Fatalf("initial state %+v %v", st, err)
	}
	w.connected()
	if st, _ = readState(statePathFor(cfg)); !st.Connected || st.ConnectedAt == "" {
		t.Fatalf("connected state %+v", st)
	}
	w.disconnected(errors.New("dial: node token rejected"))
	if st, _ = readState(statePathFor(cfg)); st.Connected || !tokenRejected(st.LastError) || st.DisconnectedAt == "" {
		t.Fatalf("disconnected state %+v", st)
	}
	w.stopped()
	if st, _ = readState(statePathFor(cfg)); st.live() {
		t.Fatalf("stopped state still live: %+v", st)
	}
	if fi, _ := os.Stat(statePathFor(cfg)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("state mode %v", fi.Mode().Perm())
	}

	l1, ok, err := tryLock(lockPathFor(cfg))
	if err != nil || !ok {
		t.Fatalf("first lock: %v %v", ok, err)
	}
	if _, ok, _ := tryLock(lockPathFor(cfg)); ok {
		t.Fatal("second lock on the same pairing must fail")
	}
	l1.release()
	l2, ok, _ := tryLock(lockPathFor(cfg))
	if !ok {
		t.Fatal("lock not released")
	}
	l2.release()
}

func TestBinaryWatcherWaitsForIdle(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "galaxia-daemon")
	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	idle, pending, restarted := false, false, make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go binaryWatcher{
		path:      bin,
		interval:  10 * time.Millisecond,
		idle:      func() bool { mu.Lock(); defer mu.Unlock(); return idle },
		verify:    func(string) error { return nil },
		onPending: func() { mu.Lock(); pending = true; mu.Unlock() },
		restart:   func() { close(restarted) },
	}.run(ctx)

	time.Sleep(30 * time.Millisecond)
	// Replace the binary the way install.sh does (new file, rename over).
	tmp := bin + ".new"
	_ = os.WriteFile(tmp, []byte("v2-longer"), 0o755)
	_ = os.Rename(tmp, bin)

	deadline := time.After(2 * time.Second)
	for {
		mu.Lock()
		p := pending
		mu.Unlock()
		if p {
			break
		}
		select {
		case <-restarted:
			t.Fatal("restarted while busy")
		case <-deadline:
			t.Fatal("upgrade never noticed")
		case <-time.After(10 * time.Millisecond):
		}
	}
	select {
	case <-restarted:
		t.Fatal("restarted while an agent was running")
	case <-time.After(60 * time.Millisecond):
	}
	mu.Lock()
	idle = true
	mu.Unlock()
	select {
	case <-restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("never restarted once idle")
	}
}

func TestBinaryWatcherSkipsBrokenBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "galaxia-daemon")
	_ = os.WriteFile(bin, []byte("v1"), 0o755)
	var restarted bool
	var logs bytes.Buffer
	var mu sync.Mutex
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = os.WriteFile(bin+".n", []byte("broken!"), 0o755)
		_ = os.Rename(bin+".n", bin)
	}()
	binaryWatcher{
		path:     bin,
		interval: 10 * time.Millisecond,
		idle:     func() bool { return true },
		verify:   func(string) error { return errors.New("exec format error") },
		restart:  func() { restarted = true },
		logf: func(f string, a ...any) {
			mu.Lock()
			defer mu.Unlock()
			logs.WriteString(f)
		},
	}.run(ctx)
	if restarted {
		t.Fatal("restarted into a binary that does not run")
	}
	if !strings.Contains(logs.String(), "does not run") {
		t.Fatalf("logs = %q", logs.String())
	}
}

func TestSameServerAndTokenRejected(t *testing.T) {
	if !sameServer("https://Galaxia.example/", "https://galaxia.example") || sameServer("https://a", "https://b") {
		t.Error("sameServer")
	}
	for _, msg := range []string{"dial wss://x/ws/nodes: 401 Unauthorized (node token rejected)", "registration rejected: type=error err=unauthorized: invalid or unknown token"} {
		if !tokenRejected(msg) {
			t.Errorf("tokenRejected(%q) = false", msg)
		}
	}
	if tokenRejected("dial tcp: connection refused") {
		t.Error("a network error is not a rejected token")
	}
}
