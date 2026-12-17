package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// savedConfig is ~/.galaxia/daemon.json, written by `pair` and read by `run`.
type savedConfig struct {
	Server      string `json:"server"` // http(s)://host:port
	NodeID      string `json:"nodeId"`
	Token       string `json:"token"`
	Kind        string `json:"kind,omitempty"` // device | pool
	Name        string `json:"name,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	PairedAt    string `json:"pairedAt,omitempty"`
	// ManagedBy is "desktop" when the desktop app added this computer and owns the service
	// (it then reports runsAs=desktop and the desktop removes it on sign-out).
	ManagedBy string `json:"managedBy,omitempty"`
}

// defaultConfigPath is ~/.galaxia/daemon.json, or $GALAXIA_DAEMON_CONFIG (smoke tests and the
// desktop app's scratch profiles use their own).
func defaultConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("GALAXIA_DAEMON_CONFIG")); v != "" {
		return config.ExpandHome(v)
	}
	return config.ExpandHome("~/.galaxia/daemon.json")
}

func loadSavedConfig(path string) (savedConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return savedConfig{}, err
	}
	var cfg savedConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return savedConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Server == "" || cfg.NodeID == "" || cfg.Token == "" {
		return savedConfig{}, fmt.Errorf("%s is incomplete; pair again with `galaxia-daemon pair`", path)
	}
	return cfg, nil
}

// writeSavedConfig writes cfg with mode 0600 (it holds the node token).
func writeSavedConfig(path string, cfg savedConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// wsURLFor turns a server base URL into its /ws/nodes WebSocket URL.
func wsURLFor(server string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(server), "/"))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid server URL %q (want http(s)://host:port)", server)
	}
	switch u.Scheme {
	case "http", "ws":
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("invalid server URL %q (want http(s)://host:port)", server)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/nodes"
	return u.String(), nil
}

// Pairing wire types (POST /api/devices/pair/start and /poll).
type pairStartRequest struct {
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	// SetupKey (from the app's Add a device dialog) approves the pairing on the spot.
	SetupKey string `json:"setupKey,omitempty"`
}

type pairStartResponse struct {
	PairingID  string `json:"pairingId"`
	Code       string `json:"code"`
	PollSecret string `json:"pollSecret"`
	ExpiresAt  string `json:"expiresAt"`
	ApproveURL string `json:"approveUrl"`
	Approved   bool   `json:"approved"`
}

type pairPollResponse struct {
	Status string `json:"status"`
	NodeID string `json:"nodeId,omitempty"`
	Token  string `json:"token,omitempty"`
	// Who approved the code and into which workspace (TON-121: shown so the person at this
	// computer notices if it was not them).
	ApprovedBy    string `json:"approvedBy,omitempty"`
	WorkspaceName string `json:"workspaceName,omitempty"`
}

type pairer struct {
	server   string
	http     *http.Client
	out      io.Writer
	interval time.Duration
}

func (p pairer) post(ctx context.Context, path string, body, dst any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.server, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var apiErr struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &apiErr)
		if apiErr.Message == "" {
			apiErr.Message = strings.TrimSpace(string(data))
		}
		return fmt.Errorf("%s %s: %s", path, resp.Status, apiErr.Message)
	}
	return json.Unmarshal(data, dst)
}

// pair starts a pairing, prints the code and waits for approval. It returns the node id and
// token handed out on the first poll after approval.
func (p pairer) pair(ctx context.Context, start pairStartRequest) (pairPollResponse, error) {
	var started pairStartResponse
	if err := p.post(ctx, "/api/devices/pair/start", start, &started); err != nil {
		return pairPollResponse{}, err
	}
	if started.Approved {
		fmt.Fprintln(p.out, "\nApproved by your setup key. Connecting…")
	} else {
		fmt.Fprintf(p.out, "\nPairing code: %s\n", started.Code)
		fmt.Fprintln(p.out, "Only type this code yourself. Anyone who enters it adds this computer to their account.")
		if started.ApproveURL != "" {
			fmt.Fprintf(p.out, "Open %s and type the code,\n", started.ApproveURL)
		}
		fmt.Fprintf(p.out, "or run `galaxia devices approve %s` on a computer signed in to the server.\n", started.Code)
		if started.ExpiresAt != "" {
			fmt.Fprintf(p.out, "The code expires at %s.\n", started.ExpiresAt)
		}
		fmt.Fprintln(p.out, "\nWaiting for approval…")
	}

	interval := p.interval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		var polled pairPollResponse
		err := p.post(ctx, "/api/devices/pair/poll", map[string]string{
			"pairingId":  started.PairingID,
			"pollSecret": started.PollSecret,
		}, &polled)
		if err != nil {
			return pairPollResponse{}, err
		}
		switch polled.Status {
		case "approved", "claimed":
			if polled.Token == "" || polled.NodeID == "" {
				return pairPollResponse{}, errors.New("pairing was approved but its token was already handed out; pair again")
			}
			if polled.ApprovedBy != "" {
				where := ""
				if polled.WorkspaceName != "" {
					where = " to " + polled.WorkspaceName
				}
				fmt.Fprintf(p.out, "Approved by %s%s. If that is not you, stop this command and remove the device.\n", polled.ApprovedBy, where)
			}
			return polled, nil
		case "rejected":
			return pairPollResponse{}, errors.New("pairing was rejected")
		case "expired":
			return pairPollResponse{}, errors.New("pairing code expired; run pair again")
		}
		select {
		case <-ctx.Done():
			return pairPollResponse{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

// runPair pairs this computer (or a pool host) with a server, saves the node token to
// ~/.galaxia/daemon.json, installs the background service and returns once it is connected
// (TON-143). On a computer that is already paired with that server it only makes sure the
// service is installed and running.
func runPair(args []string) int {
	hostname, _ := os.Hostname()
	fs := flag.NewFlagSet("galaxia-daemon pair", flag.ContinueOnError)
	server := fs.String("server", "", "Server URL, e.g. https://galaxia.example.com or http://192.168.1.5:8618")
	name := fs.String("name", hostname, "Display name for this computer")
	pool := fs.Bool("pool", false, "Retired: pool hosts ran the docker machines (pair as a shared device instead)")
	key := fs.String("key", os.Getenv("GALAXIA_SETUP_KEY"), "Setup key from the app's Add a device dialog (connects without a code)")
	configPath := fs.String("config", defaultConfigPath(), "Where to save the pairing")
	noRun := fs.Bool("no-run", false, "Save the pairing and exit (no service, nothing runs)")
	foreground := fs.Bool("foreground", false, "Run in this terminal instead of installing the background service")
	force := fs.Bool("force", false, "Pair again even if this computer is already paired with the server")
	label := fs.String("label", "", "Service label (default "+defaultServiceLabel+")")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if strings.TrimSpace(*server) == "" {
		return fatalf("pair: --server is required (e.g. --server http://192.168.1.5:8618)")
	}
	if _, err := wsURLFor(*server); err != nil {
		return fatalf("pair: %v", err)
	}
	kind := "device"
	if *pool {
		return fatalf("pair: --pool is retired with the docker machines (TON-207); pair without it and ask an admin to share the device")
	}
	serverURL := strings.TrimRight(strings.TrimSpace(*server), "/")
	svcLabel := serviceLabel(*label)

	ctx, stop := signalContext()
	defer stop()

	// Already paired with this server: keep the pairing, just make sure it runs.
	if existing, err := loadSavedConfig(*configPath); err == nil && !*force && sameServer(existing.Server, serverURL) && existing.Kind == kind {
		fmt.Printf("This computer is already paired with %s as %s.\n", existing.Server, existing.NodeID)
		if *noRun {
			return 0
		}
		if *foreground {
			return runForeground(ctx, *configPath, existing)
		}
		return installAndWait(ctx, svcLabel, *configPath, existing, false, os.Stdout)
	}

	p := pairer{server: serverURL, http: &http.Client{Timeout: 20 * time.Second}, out: os.Stdout}
	res, err := p.pair(ctx, pairStartRequest{
		Hostname: hostname,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Name:     strings.TrimSpace(*name),
		Kind:     kind,
		SetupKey: strings.TrimSpace(*key),
	})
	if err != nil {
		return fatalf("pair: %v", err)
	}
	saved := savedConfig{
		Server:   serverURL,
		NodeID:   res.NodeID,
		Token:    res.Token,
		Kind:     kind,
		Name:     strings.TrimSpace(*name),
		PairedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := writeSavedConfig(*configPath, saved); err != nil {
		return fatalf("pair: save %s: %v", *configPath, err)
	}
	fmt.Printf("Paired as %s. Saved to %s.\n", res.NodeID, *configPath)
	if *noRun {
		return 0
	}
	if *foreground {
		return runForeground(ctx, *configPath, saved)
	}
	return installAndWait(ctx, svcLabel, *configPath, saved, true, os.Stdout)
}

func sameServer(a, b string) bool {
	norm := func(s string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), "/")) }
	return norm(a) == norm(b)
}

// runForeground runs the saved pairing in this terminal (pair --foreground, run).
func runForeground(ctx context.Context, configPath string, saved savedConfig) int {
	return runWithConfig(ctx, configPath, saved, "terminal", "")
}

// installAndWait installs (or refreshes) the service for the pairing and waits until the
// daemon reports it is connected. Where no service manager is available it says so and runs
// in the foreground, as before.
// newPairing: a pairing was just written, so a service already running the old one restarts.
func installAndWait(ctx context.Context, label, configPath string, saved savedConfig, newPairing bool, out io.Writer) int {
	mgr, err := newServiceManager(label)
	if err != nil {
		fmt.Fprintf(out, "Can't install the background service: %v.\nRunning in this terminal instead; keep it open.\n", err)
		return runForeground(ctx, configPath, saved)
	}
	changed, code := ensureService(mgr, label, configPath, out)
	if code != 0 {
		return code
	}
	if newPairing && !changed {
		if err := mgr.Restart(); err != nil {
			return fatalf("restart %s: %v", mgr.Describe(), err)
		}
	}
	return waitConnected(ctx, mgr, statePathFor(configPath), saved.NodeID, 45*time.Second, out)
}

// ensureService installs or refreshes the service. Another daemon already running this pairing
// in the foreground (an older `pair`, `run`) is stopped first so the two never fight.
func ensureService(mgr serviceManager, label, configPath string, out io.Writer) (changed bool, code int) {
	bin, err := daemonBinaryPath()
	if err != nil {
		return false, fatalf("can't find this program's path: %v", err)
	}
	if st, err := readState(statePathFor(configPath)); err == nil && st.live() && st.Label == "" && st.PID != os.Getpid() {
		fmt.Fprintf(out, "Stopping the galaxia-daemon already running in a terminal (pid %d)...\n", st.PID)
		if p, err := os.FindProcess(st.PID); err == nil {
			_ = p.Signal(os.Interrupt)
		}
		for i := 0; i < 50 && processAlive(st.PID); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
	home, _ := os.UserHomeDir()
	abs, _ := filepath.Abs(configPath)
	spec := serviceSpec{
		Label:      label,
		Binary:     bin,
		ConfigPath: abs,
		LogPath:    defaultLogPath(label),
		Home:       home,
		Env:        captureEnv(os.Getenv, home),
	}
	// TON-187: an install from before the rename (ai.ton618.daemon / ton618-daemon.service) is
	// removed before the new unit is written, so only one daemon service ever runs.
	if removed, err := mgr.RemoveLegacy(); err != nil {
		return false, fatalf("remove old service: %v", err)
	} else if removed {
		fmt.Fprintf(out, "Removed the old service (%s).\n", legacyUnitName(mgr.Kind()))
	}
	changed, err = mgr.Install(spec)
	if err != nil {
		return false, fatalf("install %s: %v", mgr.Describe(), err)
	}
	if changed {
		fmt.Fprintf(out, "Installed %s (%s).\n", mgr.Describe(), mgr.UnitPath())
	} else {
		fmt.Fprintf(out, "%s is already installed and running.\n", mgr.Describe())
	}
	for _, n := range mgr.Notes() {
		fmt.Fprintln(out, n)
	}
	return changed, 0
}

// daemonBinaryPath is the absolute, symlink-resolved path of this program. A Homebrew-style
// symlink is kept as is, so upgrading through it keeps the service pointed at the new binary.
func daemonBinaryPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(exe) {
		if exe, err = filepath.Abs(exe); err != nil {
			return "", err
		}
	}
	if strings.Contains(exe, string(filepath.Separator)+"go-build") {
		return "", errors.New("this is a `go run` build; build the binary first (make build-server)")
	}
	return exe, nil
}

// waitConnected polls the daemon's state file until the daemon running nodeID (any, when empty)
// reports a connection.
func waitConnected(ctx context.Context, mgr serviceManager, statePath, nodeID string, timeout time.Duration, out io.Writer) int {
	deadline := time.Now().Add(timeout)
	var last daemonState
	for {
		if st, err := readState(statePath); err == nil && (nodeID == "" || st.NodeID == nodeID) {
			last = st
			if st.Connected && st.live() {
				fmt.Fprintf(out, "Connected as %s. It keeps running in the background, after you close this terminal and after a restart.\n", st.NodeID)
				fmt.Fprintln(out, "Check it with `galaxia-daemon status`; see its log with `galaxia-daemon logs`.")
				return 0
			}
			if st.LastError != "" && tokenRejected(st.LastError) {
				fmt.Fprintf(out, "The server rejected this computer's token (%s). Pair again with `galaxia-daemon pair --server <url> --force`.\n", st.LastError)
				return 1
			}
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			fmt.Fprintln(out, "\nStopped waiting. The background service keeps trying; check it with `galaxia-daemon status`.")
			return 0
		case <-time.After(500 * time.Millisecond):
		}
	}
	svc, _ := mgr.Status()
	switch {
	case !svc.Running:
		fmt.Fprintf(out, "The service is installed but not running (%s). See `galaxia-daemon logs`.\n", orUnknown(svc.LastExit))
	case last.LastError != "":
		fmt.Fprintf(out, "The service is running but not connected yet: %s\nIt keeps retrying in the background. See `galaxia-daemon logs`.\n", last.LastError)
	default:
		fmt.Fprintln(out, "The service is running but has not connected yet. It keeps retrying in the background; see `galaxia-daemon status`.")
	}
	return 1
}

func orUnknown(s string) string {
	if s == "" {
		return "no exit status"
	}
	return "last exit " + s
}

// runSaved runs with the saved pairing (the service's command, or `run` by hand).
func runSaved(args []string) int {
	fs := flag.NewFlagSet("galaxia-daemon run", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath(), "Pairing saved by `galaxia-daemon pair`")
	service := fs.String("service", "", "Set by the background service: its label")
	runsAs := fs.String("runs-as", "", "How this run is kept alive: service | desktop | terminal")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	// A version the self-update just installed gets one trial (TON-198): after too many failed
	// starts the previous binary is put back before anything else can fail.
	if *service != "" && trialOnStart(*configPath, newLogger().Printf) {
		return 3 // the service manager starts the restored binary
	}
	saved, err := loadSavedConfig(*configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if *service != "" {
				// The pairing was removed (uninstall, desktop sign-out) but the service is still
				// loaded: idle instead of exiting, so launchd/systemd do not restart us in a loop.
				return idleWithoutPairing(*configPath)
			}
			return fatalf("run: no pairing at %s; run `galaxia-daemon pair --server <url>` first", *configPath)
		}
		return fatalf("run: %v", err)
	}
	mode := strings.TrimSpace(*runsAs)
	if mode == "" {
		mode = "terminal"
		if *service != "" {
			mode = "service"
			if saved.ManagedBy == "desktop" {
				mode = "desktop"
			}
		}
	}
	ctx, stop := signalContext()
	defer stop()
	return runWithConfig(ctx, *configPath, saved, mode, *service)
}

// idleWithoutPairing waits (as a service with nothing to run) until the pairing appears or the
// process is stopped. Exiting instead would make launchd/systemd restart it every few seconds.
func idleWithoutPairing(configPath string) int {
	logger := newLogger()
	logger.Printf("no pairing at %s; waiting (run `galaxia-daemon pair` or `galaxia-daemon uninstall`)", configPath)
	ctx, stop := signalContext()
	defer stop()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
			if _, err := loadSavedConfig(configPath); err == nil {
				logger.Printf("pairing found; restarting")
				return 1 // the service manager restarts us with the pairing
			}
		}
	}
}

// revokedRetry is how long a daemon whose token was rejected waits between attempts.
const revokedRetry = 5 * time.Minute

func runWithConfig(ctx context.Context, configPath string, saved savedConfig, runsAs, label string) int {
	wsURL, err := wsURLFor(saved.Server)
	if err != nil {
		return fatalf("%v", err)
	}
	kind := saved.Kind
	if kind == "" {
		kind = "device"
	}
	logger := newLogger()

	// One daemon per pairing.
	lock, ok, err := tryLock(lockPathFor(configPath))
	if err != nil {
		return fatalf("lock %s: %v", lockPathFor(configPath), err)
	}
	if !ok {
		st, _ := readState(statePathFor(configPath))
		how := "another galaxia-daemon"
		if st.RunsAs != "" {
			how = fmt.Sprintf("galaxia-daemon (%s, pid %d)", st.RunsAs, st.PID)
		}
		if label != "" {
			// Someone else runs it (a terminal): stay out of the way without exiting, so the
			// service manager does not restart us in a loop.
			logger.Printf("%s already runs this pairing; waiting for it to stop", how)
			return waitForLock(ctx, configPath, saved, runsAs, label, logger)
		}
		return fatalf("%s already runs this pairing (%s). Check it with `galaxia-daemon status`.", how, configPath)
	}
	defer lock.release()
	return runLocked(ctx, configPath, saved, wsURL, kind, runsAs, label, logger)
}

// waitForLock waits until the other daemon releases the pairing, then runs.
func waitForLock(ctx context.Context, configPath string, saved savedConfig, runsAs, label string, logger interface{ Printf(string, ...any) }) int {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
		}
		lock, ok, err := tryLock(lockPathFor(configPath))
		if err != nil || !ok {
			continue
		}
		defer lock.release()
		wsURL, _ := wsURLFor(saved.Server)
		kind := saved.Kind
		if kind == "" {
			kind = "device"
		}
		return runLocked(ctx, configPath, saved, wsURL, kind, runsAs, label, newLogger())
	}
}

func runLocked(ctx context.Context, configPath string, saved savedConfig, wsURL, kind, runsAs, label string, logger *log.Logger) int {
	bin, binErr := daemonBinaryPath()
	mode, reason, target := decideUpdateMode(modeInput{
		Binary: bin, Version: version, RunsAs: runsAs, Service: label != "" && binErr == nil, ManagedBy: saved.ManagedBy,
	})
	if binErr != nil {
		mode, reason = modeDev, binErr.Error()
	}
	state := newStateWriter(statePathFor(configPath), daemonState{
		PID:        os.Getpid(),
		RunsAs:     runsAs,
		Label:      label,
		NodeID:     saved.NodeID,
		Server:     saved.Server,
		Version:    version,
		StartedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		UpdateMode: string(mode),
	})

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	var upgraded atomic.Bool
	restartOnNewVersion := func() {
		upgraded.Store(true)
		cancelRun()
	}

	var client *node.DaemonClient
	upd := newUpdater(updaterConfig{
		ConfigPath: configPath,
		Server:     saved.Server,
		Mode:       mode,
		Reason:     reason,
		Binary:     target,
		Logf:       logger.Printf,
		Report: func(st updateStatus) {
			state.update(func(s *daemonState) { cp := st; s.Update = &cp })
			if client != nil {
				client.SendEvent("update.status", st.eventData())
			}
		},
		Connected: func() bool { return client != nil && client.Connected() },
	})
	upd.initialStatus()

	client = node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL:   wsURL,
		NodeID:        saved.NodeID,
		WorkspaceID:   saved.WorkspaceID,
		Name:          saved.Name,
		SSHControlDir: config.DefaultSSHControlDir(),
		WorktreeRoot:  config.ExpandHome("~/.galaxia/worktrees"),
		Logger:        logger,
		Token:         saved.Token,
		Kind:          kind,
		Version:       version,
		RunsAs:        runsAs,
		UpdateMode:    string(mode),
		Metrics:       node.NewHostMetrics("", ""),
		OnConnected: func(context.Context) {
			state.connected()
			upd.markConnected()
			if st, ok := upd.lastStatus(); ok {
				client.SendEvent("update.status", st.eventData())
			}
		},
		OnDisconnected: state.disconnected,
		OnUpdateCheck:  upd.requestNow,
		RetryAfter: func(err error) time.Duration {
			if err != nil && tokenRejected(err.Error()) {
				return revokedRetry
			}
			return 0
		},
	})

	// A service restarts itself on a new binary once it is idle (install.sh, an update).
	if label != "" && binErr == nil {
		go binaryWatcher{
			path:      bin,
			idle:      func() bool { return client.ActiveWork() == 0 },
			verify:    verifyBinary,
			onPending: func() { state.update(func(st *daemonState) { st.UpgradePending = true }) },
			restart: func() {
				upd.startRestartWatchdog(label, configPath)
				logger.Printf("restarting on the new version")
				restartOnNewVersion()
			},
			logf: logger.Printf,
		}.run(runCtx)
		go upd.watchTrial(runCtx, func() bool { return client.ActiveWork() == 0 }, func() {
			logger.Printf("restarting on the previous version")
			restartOnNewVersion()
		})
	}
	go upd.run(runCtx)

	logger.Printf("starting %s node %s %s (server=%s, %s, updates: %s)", kind, saved.NodeID, version, wsURL, runsAs, mode)
	err := client.RunWithReconnect(runCtx)
	state.stopped()
	if upgraded.Load() {
		// Exit non-zero: launchd KeepAlive and systemd Restart=always start the new binary.
		return 3
	}
	if err != nil && ctx.Err() == nil {
		logger.Printf("daemon exited with error: %v", err)
		return 1
	}
	logger.Printf("daemon stopped cleanly")
	return 0
}
