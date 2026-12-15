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

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// savedConfig is ~/.ton618/daemon.json, written by `pair` and read by `run`.
type savedConfig struct {
	Server      string `json:"server"` // http(s)://host:port
	NodeID      string `json:"nodeId"`
	Token       string `json:"token"`
	Kind        string `json:"kind,omitempty"` // device | pool
	Name        string `json:"name,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	PairedAt    string `json:"pairedAt,omitempty"`
}

func defaultConfigPath() string { return config.ExpandHome("~/.ton618/daemon.json") }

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
		return savedConfig{}, fmt.Errorf("%s is incomplete; pair again with `ton618-daemon pair`", path)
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
// ~/.ton618/daemon.json and then runs as that node.
func runPair(args []string) int {
	hostname, _ := os.Hostname()
	fs := flag.NewFlagSet("ton618-daemon pair", flag.ContinueOnError)
	server := fs.String("server", "", "Server URL, e.g. https://ton618.example.com or http://192.168.1.5:8618")
	name := fs.String("name", hostname, "Display name for this computer")
	pool := fs.Bool("pool", false, "Pair as a docker pool node that hosts cloud machines")
	key := fs.String("key", os.Getenv("TON618_SETUP_KEY"), "Setup key from the app's Add a device dialog (connects without a code)")
	configPath := fs.String("config", defaultConfigPath(), "Where to save the pairing")
	noRun := fs.Bool("no-run", false, "Save the pairing and exit instead of running")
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
		kind = "pool"
	}

	ctx, stop := signalContext()
	defer stop()

	p := pairer{server: strings.TrimRight(*server, "/"), http: &http.Client{Timeout: 20 * time.Second}, out: os.Stdout}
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
		Server:   strings.TrimRight(*server, "/"),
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
	return runWithConfig(ctx, saved)
}

// runSaved runs with the saved pairing.
func runSaved(args []string) int {
	fs := flag.NewFlagSet("ton618-daemon run", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath(), "Pairing saved by `ton618-daemon pair`")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	saved, err := loadSavedConfig(*configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fatalf("run: no pairing at %s; run `ton618-daemon pair --server <url>` first", *configPath)
		}
		return fatalf("run: %v", err)
	}
	ctx, stop := signalContext()
	defer stop()
	return runWithConfig(ctx, saved)
}

func runWithConfig(ctx context.Context, saved savedConfig) int {
	wsURL, err := wsURLFor(saved.Server)
	if err != nil {
		return fatalf("%v", err)
	}
	kind := saved.Kind
	if kind == "" {
		kind = "device"
	}
	logger := newLogger()
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL:   wsURL,
		NodeID:        saved.NodeID,
		WorkspaceID:   saved.WorkspaceID,
		Name:          saved.Name,
		SSHControlDir: config.DefaultSSHControlDir(),
		WorktreeRoot:  config.ExpandHome("~/.ton618/worktrees"),
		Logger:        logger,
		Token:         saved.Token,
		Kind:          kind,
		Version:       version,
		Metrics:       node.NewHostMetrics("", ""),
	})
	logger.Printf("starting %s node %s (server=%s)", kind, saved.NodeID, wsURL)
	if err := client.RunWithReconnect(ctx); err != nil && ctx.Err() == nil {
		logger.Printf("daemon exited with error: %v", err)
		return 1
	}
	logger.Printf("daemon stopped cleanly")
	return 0
}
