package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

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
	// PreviousTokens are this computer's earlier tokens from this same server: its proof that it
	// is the same computer (TON-367).
	PreviousTokens []string `json:"previousTokens,omitempty"`
	// DeviceProof announces that this daemon can send them, also when it has none.
	DeviceProof bool `json:"deviceProof,omitempty"`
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
	// Reconnected: this computer kept its earlier device id; Access is how it is shared.
	Reconnected bool   `json:"reconnected,omitempty"`
	Access      string `json:"access,omitempty"`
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
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf("%s: the server redirects to another address; use that address with --server", path)
	}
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
	starter := p
	if len(start.PreviousTokens) > 0 {
		starter.http = noRedirectClient(p.http) // tokens go to this server and nowhere else
	}
	if err := starter.post(ctx, "/api/devices/pair/start", start, &started); err != nil {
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
		fmt.Fprintf(p.out, "or run `ton devices approve %s` on a computer signed in to the server.\n", started.Code)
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
// ~/.ton618/daemon.json, installs the background service and returns once it is connected
// (TON-143). On a computer that is already paired with that server it only makes sure the
// service is installed and running.
func runPair(args []string) int { return runPairTo(args, os.Stdout) }

func runPairTo(args []string, out io.Writer) int {
	hostname, _ := os.Hostname()
	fs := flag.NewFlagSet("ton618-daemon pair", flag.ContinueOnError)
	server := fs.String("server", "", "Server URL, e.g. https://ton618.example.com or http://192.168.1.5:8618")
	name := fs.String("name", hostname, "Display name for this computer")
	pool := fs.Bool("pool", false, "Retired: pool hosts ran the docker machines (pair as a shared device instead)")
	key := fs.String("key", os.Getenv("TON618_SETUP_KEY"), "Setup key from the app's Add a device dialog (connects without a code)")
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
	target, err := resolveTargetForServer(fs, *configPath, *label, serverURL)
	if err != nil {
		return fatalf("pair: %v", err)
	}
	cfgPath := target.ConfigPath
	svcLabel := target.Label

	ctx, stop := signalContext()
	defer stop()

	p := pairer{server: serverURL, http: &http.Client{Timeout: 20 * time.Second}, out: out}

	// Already paired with this server: keep the pairing (redeeming --key if given so the dialog
	// resolves instead of waiting), or pair fresh if revoked / owned by someone else (TON-334).
	if existing, err := loadSavedConfig(cfgPath); err == nil && !*force && sameServer(existing.Server, serverURL) && (existing.Kind == "" || existing.Kind == kind) {
		if code, keep := tryKeepExistingPairing(ctx, p, existing, strings.TrimSpace(*key), out); keep {
			if code != 0 || *noRun {
				return code
			}
			if *foreground {
				return runForeground(ctx, cfgPath, existing)
			}
			return installAndWait(ctx, svcLabel, cfgPath, existing, false, out)
		}
	}

	previous := previousTokens(cfgPath, serverURL)
	res, err := p.pair(ctx, pairStartRequest{
		Hostname: hostname,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Name:     strings.TrimSpace(*name),
		Kind:     kind,
		SetupKey: strings.TrimSpace(*key),

		PreviousTokens: previous,
		DeviceProof:    true,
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

	// Re-resolve under the shared cross-process registry lock after approval so a concurrent
	// Desktop install or CLI pair for another server cannot race for the same slot.
	releaseLock, lockErr := acquireRegistryLock(ctx)
	if lockErr != nil {
		return fatalf("pair: %v", lockErr)
	}
	target, err = resolveTargetForServer(fs, *configPath, *label, serverURL)
	if err != nil {
		releaseLock()
		return fatalf("pair: %v", err)
	}
	cfgPath = target.ConfigPath
	svcLabel = target.Label
	if err := replacePairing(cfgPath, saved); err != nil {
		releaseLock()
		return fatalf("pair: save %s: %v", cfgPath, err)
	}
	releaseLock()
	fmt.Fprintf(out, "Paired as %s. Saved to %s.\n", res.NodeID, cfgPath)
	printPairingOutcome(out, res, len(previous) > 0)
	if *noRun {
		return 0
	}
	if *foreground {
		return runForeground(ctx, cfgPath, saved)
	}
	return installAndWait(ctx, svcLabel, cfgPath, saved, true, out)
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
	mgr, err := openServiceManager(label)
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

// resolveDaemonBinary is overridden in tests running under `go test` (whose executable lives in go-build).
var resolveDaemonBinary = daemonBinaryPath

// ensureService installs or refreshes the service. Another daemon already running this pairing
// in the foreground (an older `pair`, `run`) is stopped first so the two never fight.
func ensureService(mgr serviceManager, label, configPath string, out io.Writer) (changed bool, code int) {
	srv := ""
	if cfg, err := loadSavedConfig(configPath); err == nil {
		srv = cfg.Server
	}
	if err := verifyServiceOwnership(mgr, daemonTarget{ConfigPath: configPath, Label: label, Server: srv}); err != nil {
		return false, fatalf("%v", err)
	}
	bin, err := resolveDaemonBinary()
	if err != nil {
		return false, fatalf("can't find this program's path: %v", err)
	}
	if st, err := readState(statePathFor(configPath)); err == nil && st.live() && st.Label == "" && st.PID != os.Getpid() {
		fmt.Fprintf(out, "Stopping the ton618-daemon already running in a terminal (pid %d)...\n", st.PID)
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
				fmt.Fprintln(out, "Check it with `ton618-daemon status`; see its log with `ton618-daemon logs`.")
				return 0
			}
			if st.LastError != "" && tokenRejected(st.LastError) {
				fmt.Fprintf(out, "The server rejected this computer's token (%s). Pair again with `ton618-daemon pair --server <url> --force`.\n", st.LastError)
				return 1
			}
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			fmt.Fprintln(out, "\nStopped waiting. The background service keeps trying; check it with `ton618-daemon status`.")
			return 0
		case <-time.After(500 * time.Millisecond):
		}
	}
	svc, _ := mgr.Status()
	switch {
	case !svc.Running:
		fmt.Fprintf(out, "The service is installed but not running (%s). See `ton618-daemon logs`.\n", orUnknown(svc.LastExit))
	case last.LastError != "":
		fmt.Fprintf(out, "The service is running but not connected yet: %s\nIt keeps retrying in the background. See `ton618-daemon logs`.\n", last.LastError)
	default:
		fmt.Fprintln(out, "The service is running but has not connected yet. It keeps retrying in the background; see `ton618-daemon status`.")
	}
	return 1
}

func orUnknown(s string) string {
	if s == "" {
		return "no exit status"
	}
	return "last exit " + s
}
