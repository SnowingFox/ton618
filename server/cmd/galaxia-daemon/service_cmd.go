package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Service subcommands (TON-143): status | start | stop | restart | uninstall | logs.

func init() {
	registerCommand("status", "Show whether this computer is paired, its background service and its connection", runStatus)
	registerCommand("start", "Start the background service (installs it for the saved pairing if needed)", runStart)
	registerCommand("stop", "Stop the background service; it stays stopped until `start`", runStop)
	registerCommand("restart", "Restart the background service", runRestart)
	registerCommand("uninstall", "Remove the background service and this computer's saved pairing", runUninstall)
	registerCommand("logs", "Print the daemon's log (-f to follow)", runLogs)
}

type serviceFlags struct {
	fs         *flag.FlagSet
	configPath *string
	label      *string
}

func newServiceFlags(name string) serviceFlags {
	fs := flag.NewFlagSet("galaxia-daemon "+name, flag.ContinueOnError)
	return serviceFlags{
		fs:         fs,
		configPath: fs.String("config", defaultConfigPath(), "Pairing saved by `galaxia-daemon pair`"),
		label:      fs.String("label", "", "Service label (default "+defaultServiceLabel+")"),
	}
}

func (f serviceFlags) parse(args []string) (int, bool) {
	if err := f.fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0, false
		}
		return 2, false
	}
	return 0, true
}

// statusReport is `status --json` (read by the desktop app).
type statusReport struct {
	Paired     bool          `json:"paired"`
	Server     string        `json:"server,omitempty"`
	NodeID     string        `json:"nodeId,omitempty"`
	Name       string        `json:"name,omitempty"`
	ManagedBy  string        `json:"managedBy,omitempty"`
	ConfigPath string        `json:"configPath"`
	Service    string        `json:"service,omitempty"` // launchd | systemd
	Legacy     bool          `json:"legacy,omitempty"`  // the pre-rename (TON-187) unit is what was found
	UnitPath   string        `json:"unitPath,omitempty"`
	Svc        serviceStatus `json:"serviceStatus"`
	Daemon     *daemonState  `json:"daemon,omitempty"` // the running daemon, if any
	Update     updateReport  `json:"update"`           // self-update (TON-198)
	LogPath    string        `json:"logPath,omitempty"`
	Problem    string        `json:"problem,omitempty"`
}

func collectStatus(configPath, label string) statusReport {
	rep := statusReport{ConfigPath: configPath, LogPath: defaultLogPath(label)}
	if saved, err := loadSavedConfig(configPath); err == nil {
		rep.Paired, rep.Server, rep.NodeID, rep.Name, rep.ManagedBy = true, saved.Server, saved.NodeID, saved.Name, saved.ManagedBy
	} else if !errors.Is(err, os.ErrNotExist) {
		rep.Problem = err.Error()
	}
	if mgr, err := newServiceManager(label); err == nil {
		rep.Service, rep.UnitPath = mgr.Kind(), mgr.UnitPath()
		rep.Svc, _ = mgr.Status()
		// The desktop adopts either: a service installed before the TON-187 rename
		// (ai.ton618.daemon / ton618-daemon.service) is reported until it is replaced.
		if !rep.Svc.Installed {
			if lst, ok := mgr.LegacyStatus(); ok {
				rep.Svc, rep.Legacy, rep.UnitPath = lst, true, mgr.LegacyUnitPath()
			}
		}
	} else if rep.Problem == "" {
		rep.Problem = err.Error()
	}
	if st, err := readState(statePathFor(configPath)); err == nil && st.live() {
		rep.Daemon = &st
	}
	var saved *savedConfig
	if cfg, err := loadSavedConfig(configPath); err == nil {
		saved = &cfg
	}
	rep.Update = collectUpdate(configPath, saved, rep.Daemon, rep.Svc.Installed)
	return rep
}

func runStatus(args []string) int {
	f := newServiceFlags("status")
	asJSON := f.fs.Bool("json", false, "Print JSON")
	if code, ok := f.parse(args); !ok {
		return code
	}
	label := serviceLabel(*f.label)
	rep := collectStatus(*f.configPath, label)
	if *asJSON {
		raw, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(raw))
		return 0
	}
	printStatus(os.Stdout, rep)
	if !rep.Paired || rep.Daemon == nil || !rep.Daemon.Connected {
		return 1
	}
	return 0
}

func printStatus(w io.Writer, rep statusReport) {
	if !rep.Paired {
		fmt.Fprintln(w, "Not paired. Connect this computer with `galaxia-daemon pair --server <url>`.")
	} else {
		fmt.Fprintf(w, "Paired:     %s as %s (%s)\n", rep.Server, rep.NodeID, rep.Name)
	}
	switch {
	case rep.Service == "":
		fmt.Fprintf(w, "Service:    not available (%s)\n", rep.Problem)
	case !rep.Svc.Installed:
		fmt.Fprintln(w, "Service:    not installed")
	default:
		state := "stopped"
		if rep.Svc.Running {
			state = "running"
			if rep.Svc.PID > 0 {
				state += fmt.Sprintf(" (pid %d)", rep.Svc.PID)
			}
		}
		if !rep.Svc.Enabled {
			state += ", off until `galaxia-daemon start`"
		}
		fmt.Fprintf(w, "Service:    %s, %s\n", rep.UnitPath, state)
	}
	if d := rep.Daemon; d != nil {
		conn := "not connected"
		if d.Connected {
			conn = "connected since " + shortTime(d.ConnectedAt)
		} else if d.LastError != "" {
			conn = "not connected: " + d.LastError
		}
		fmt.Fprintf(w, "Daemon:     %s %s, pid %d, %s\n", d.RunsAs, d.Version, d.PID, conn)
		if d.UpgradePending {
			fmt.Fprintln(w, "            a new version is installed; it restarts on it once no agent is running")
		}
	} else if rep.Paired {
		fmt.Fprintln(w, "Daemon:     not running. Start it with `galaxia-daemon start`.")
	}
	printUpdate(w, rep.Update)
	if rep.LogPath != "" {
		fmt.Fprintf(w, "Log:        %s\n", rep.LogPath)
	}
}

// legacyUnitName is the pre-rename (TON-187) service name for messages.
func legacyUnitName(kind string) string {
	if kind == "systemd" {
		return legacySystemdUnit
	}
	return "LaunchAgent " + legacyServiceLabel
}

func shortTime(rfc string) string {
	t, err := time.Parse(time.RFC3339Nano, rfc)
	if err != nil {
		return rfc
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func runStart(args []string) int {
	f := newServiceFlags("start")
	wait := f.fs.Duration("wait", 45*time.Second, "How long to wait for the connection (0: don't wait)")
	if code, ok := f.parse(args); !ok {
		return code
	}
	label := serviceLabel(*f.label)
	if _, err := loadSavedConfig(*f.configPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fatalf("start: this computer is not paired; run `galaxia-daemon pair --server <url>` first")
		}
		return fatalf("start: %v", err)
	}
	mgr, err := newServiceManager(label)
	if err != nil {
		return fatalf("start: %v", err)
	}
	// TON-187: a service installed under the pre-rename name is removed before the new one runs.
	if removed, err := mgr.RemoveLegacy(); err != nil {
		return fatalf("start: %v", err)
	} else if removed {
		fmt.Println("Removed the old service (" + legacyUnitName(mgr.Kind()) + ").")
	}
	if err := mgr.Start(); err != nil {
		if !errors.Is(err, errServiceNotInstalled) {
			return fatalf("start: %v", err)
		}
		if _, code := ensureService(mgr, label, *f.configPath, os.Stdout); code != 0 {
			return code
		}
	} else {
		fmt.Printf("Started %s.\n", mgr.Describe())
	}
	if *wait <= 0 {
		return 0
	}
	ctx, stop := signalContext()
	defer stop()
	return waitConnected(ctx, mgr, statePathFor(*f.configPath), "", *wait, os.Stdout)
}

func runStop(args []string) int {
	f := newServiceFlags("stop")
	if code, ok := f.parse(args); !ok {
		return code
	}
	label := serviceLabel(*f.label)
	stopped := false
	if mgr, err := newServiceManager(label); err == nil {
		switch err := mgr.Stop(); {
		case err == nil:
			fmt.Printf("Stopped %s. It stays off, also after a restart, until `galaxia-daemon start`.\n", mgr.Describe())
			stopped = true
		case errors.Is(err, errServiceNotInstalled):
			if removed, rerr := mgr.RemoveLegacy(); rerr == nil && removed {
				fmt.Printf("Stopped the old service (%s).\n", legacyUnitName(mgr.Kind()))
				stopped = true
			}
		default:
			return fatalf("stop: %v", err)
		}
	}
	// A daemon running in a terminal (or an old `pair`) for this pairing.
	if st, err := readState(statePathFor(*f.configPath)); err == nil && st.live() && st.RunsAs != "service" {
		if p, err := os.FindProcess(st.PID); err == nil && p.Signal(os.Interrupt) == nil {
			fmt.Printf("Stopped the galaxia-daemon running in a %s (pid %d).\n", st.RunsAs, st.PID)
			stopped = true
		}
	}
	if !stopped {
		fmt.Println("Nothing to stop: no background service and no running daemon.")
	}
	return 0
}

func runRestart(args []string) int {
	f := newServiceFlags("restart")
	if code, ok := f.parse(args); !ok {
		return code
	}
	label := serviceLabel(*f.label)
	mgr, err := newServiceManager(label)
	if err != nil {
		return fatalf("restart: %v", err)
	}
	if err := mgr.Restart(); err != nil {
		if errors.Is(err, errServiceNotInstalled) {
			return runStart(args)
		}
		return fatalf("restart: %v", err)
	}
	fmt.Printf("Restarted %s.\n", mgr.Describe())
	ctx, stop := signalContext()
	defer stop()
	return waitConnected(ctx, mgr, statePathFor(*f.configPath), "", 45*time.Second, os.Stdout)
}

func runUninstall(args []string) int {
	f := newServiceFlags("uninstall")
	keepPairing := f.fs.Bool("keep-pairing", false, "Remove only the service; keep the saved pairing")
	if code, ok := f.parse(args); !ok {
		return code
	}
	label := serviceLabel(*f.label)
	if mgr, err := newServiceManager(label); err == nil {
		st, _ := mgr.Status()
		_, legacyInstalled := mgr.LegacyStatus()
		if err := mgr.Uninstall(); err != nil {
			return fatalf("uninstall: %v", err)
		}
		if removed, err := mgr.RemoveLegacy(); err != nil {
			return fatalf("uninstall: %v", err)
		} else if removed {
			legacyInstalled = true
		}
		if st.Installed {
			fmt.Printf("Removed %s.\n", mgr.Describe())
		} else if legacyInstalled {
			fmt.Printf("Removed the old service (%s).\n", legacyUnitName(mgr.Kind()))
		}
	} else {
		fmt.Fprintf(os.Stderr, "galaxia-daemon: %v\n", err)
	}
	if st, err := readState(statePathFor(*f.configPath)); err == nil && st.live() {
		if p, err := os.FindProcess(st.PID); err == nil {
			_ = p.Signal(os.Interrupt)
		}
	}
	if *keepPairing {
		return 0
	}
	saved, loadErr := loadSavedConfig(*f.configPath)
	for _, p := range []string{*f.configPath, statePathFor(*f.configPath), lockPathFor(*f.configPath)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fatalf("uninstall: remove %s: %v", p, err)
		}
	}
	if loadErr == nil {
		fmt.Printf("Removed the pairing with %s (%s). To remove the device from your account too, open Devices in Galaxia and revoke it.\n", saved.Server, saved.NodeID)
	}
	return 0
}

func runLogs(args []string) int {
	f := newServiceFlags("logs")
	follow := f.fs.Bool("f", false, "Keep printing new lines")
	lines := f.fs.Int("n", 100, "Number of lines to print")
	if code, ok := f.parse(args); !ok {
		return code
	}
	label := serviceLabel(*f.label)
	path := defaultLogPath(label)
	if _, err := os.Stat(path); err != nil {
		// Older systemd writes to the journal instead of the file.
		if mgr, mErr := newServiceManager(label); mErr == nil && mgr.Kind() == "systemd" {
			sm := mgr.(*systemdManager)
			jargs := []string{"-u", systemdUnitName(label), "-n", fmt.Sprint(*lines), "--no-pager"}
			if !sm.system {
				jargs = append([]string{"--user"}, jargs...)
			}
			if *follow {
				jargs = append(jargs, "-f")
			}
			cmd := exec.Command("journalctl", jargs...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return fatalf("logs: %v", err)
			}
			return 0
		}
		return fatalf("logs: no log at %s yet", path)
	}
	if err := printTail(os.Stdout, path, *lines); err != nil {
		return fatalf("logs: %v", err)
	}
	if !*follow {
		return 0
	}
	ctx, stop := signalContext()
	defer stop()
	return followFile(ctx, os.Stdout, path)
}

// printTail prints the last n lines of path.
func printTail(w io.Writer, path string, n int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	const maxRead = 4 << 20
	if st, err := f.Stat(); err == nil && st.Size() > maxRead {
		_, _ = f.Seek(-maxRead, io.SeekEnd)
	}
	ring := make([]string, 0, n)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		if n <= 0 {
			continue
		}
		if len(ring) == n {
			ring = ring[1:]
		}
		ring = append(ring, sc.Text())
	}
	for _, l := range ring {
		fmt.Fprintln(w, l)
	}
	return sc.Err()
}

// followFile prints what is appended to path until ctx ends (log rotation is not handled).
func followFile(ctx context.Context, w io.Writer, path string) int {
	f, err := os.Open(path)
	if err != nil {
		return fatalf("logs: %v", err)
	}
	defer f.Close()
	_, _ = f.Seek(0, io.SeekEnd)
	buf := make([]byte, 32*1024)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return fatalf("logs: %v", err)
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func init() {
	registerCommand("install", "Save a pairing handed over by the desktop app (token in GALAXIA_NODE_TOKEN) and install the service", runInstall)
}

// runInstall is how the desktop app keeps its computer online (TON-143). With a token it saves
// the pairing (refusing to replace a pairing with another server) and installs the service;
// without one it installs the service for the pairing already saved. It prints `status --json`.
// Exit 4: this computer is paired with another server.
func runInstall(args []string) int {
	f := newServiceFlags("install")
	server := f.fs.String("server", "", "Server URL the token belongs to")
	nodeID := f.fs.String("node-id", "", "Node id the token belongs to")
	name := f.fs.String("name", "", "Display name")
	managedBy := f.fs.String("managed-by", "", "Who owns the service: desktop | (empty for the CLI)")
	wait := f.fs.Duration("wait", 20*time.Second, "How long to wait for the connection")
	if code, ok := f.parse(args); !ok {
		return code
	}
	label := serviceLabel(*f.label)
	token := strings.TrimSpace(os.Getenv("GALAXIA_NODE_TOKEN"))
	existing, loadErr := loadSavedConfig(*f.configPath)
	if token != "" {
		srv := strings.TrimRight(strings.TrimSpace(*server), "/")
		if _, err := wsURLFor(srv); err != nil || strings.TrimSpace(*nodeID) == "" {
			return fatalf("install: --server and --node-id are required with a token")
		}
		// Never replace a pairing someone made with the CLI (another server, or another node on
		// this one): the caller adopts it or runs its own daemon instead.
		if loadErr == nil && existing.ManagedBy != "desktop" && (!sameServer(existing.Server, srv) || existing.NodeID != strings.TrimSpace(*nodeID)) {
			fmt.Fprintf(os.Stderr, "galaxia-daemon: this computer is already paired with %s as %s\n", existing.Server, existing.NodeID)
			return 4
		}
		saved := savedConfig{Server: srv, NodeID: strings.TrimSpace(*nodeID), Token: token, Kind: "device",
			Name: strings.TrimSpace(*name), PairedAt: time.Now().UTC().Format(time.RFC3339), ManagedBy: strings.TrimSpace(*managedBy)}
		if loadErr == nil && existing.NodeID == saved.NodeID && existing.PairedAt != "" {
			saved.PairedAt = existing.PairedAt
		}
		if err := writeSavedConfig(*f.configPath, saved); err != nil {
			return fatalf("install: save %s: %v", *f.configPath, err)
		}
	} else if loadErr != nil {
		return fatalf("install: %v", loadErr)
	}
	mgr, err := newServiceManager(label)
	if err != nil {
		return fatalf("install: %v", err)
	}
	if _, code := ensureService(mgr, label, *f.configPath, os.Stderr); code != 0 {
		return code
	}
	if token != "" && loadErr == nil && existing.Token != token {
		if now, err := loadSavedConfig(*f.configPath); err == nil && now.Token == token {
			// A new token for the same pairing (re-enrolled): the running daemon holds the old one.
			if err := mgr.Restart(); err != nil {
				return fatalf("install: restart: %v", err)
			}
		}
	}
	if *wait > 0 {
		ctx, stop := signalContext()
		_ = waitConnected(ctx, mgr, statePathFor(*f.configPath), "", *wait, io.Discard)
		stop()
	}
	raw, _ := json.MarshalIndent(collectStatus(*f.configPath, label), "", "  ")
	fmt.Println(string(raw))
	return 0
}
