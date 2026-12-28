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
	server     *string
}

func newServiceFlags(name string) serviceFlags {
	fs := flag.NewFlagSet("ton618-daemon "+name, flag.ContinueOnError)
	return serviceFlags{
		fs:         fs,
		configPath: fs.String("config", defaultConfigPath(), "Pairing saved by `ton618-daemon pair`"),
		label:      fs.String("label", "", "Service label (default "+defaultServiceLabel+")"),
		server:     fs.String("server", "", "Target a specific paired server URL (when multiple servers are paired)"),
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
	Paired     bool           `json:"paired"`
	Server     string         `json:"server,omitempty"`
	NodeID     string         `json:"nodeId,omitempty"`
	Name       string         `json:"name,omitempty"`
	ManagedBy  string         `json:"managedBy,omitempty"`
	Label      string         `json:"label,omitempty"`
	ConfigPath string         `json:"configPath"`
	Service    string         `json:"service,omitempty"` // launchd | systemd
	UnitPath   string         `json:"unitPath,omitempty"`
	Svc        serviceStatus  `json:"serviceStatus"`
	Daemon     *daemonState   `json:"daemon,omitempty"` // the running daemon, if any
	Update     updateReport   `json:"update"`           // self-update (TON-198)
	LogPath    string         `json:"logPath,omitempty"`
	Problem    string         `json:"problem,omitempty"`
	Servers    []statusReport `json:"servers,omitempty"` // populated when multiple servers are paired without --server
}

func collectStatus(configPath, label string) statusReport {
	rep := statusReport{Label: label, ConfigPath: configPath, LogPath: defaultLogPath(label)}
	if saved, err := loadSavedConfig(configPath); err == nil {
		rep.Paired, rep.Server, rep.NodeID, rep.Name, rep.ManagedBy = true, saved.Server, saved.NodeID, saved.Name, saved.ManagedBy
	} else if !errors.Is(err, os.ErrNotExist) {
		rep.Problem = err.Error()
	}
	if mgr, err := openServiceManager(label); err == nil {
		rep.Service, rep.UnitPath = mgr.Kind(), mgr.UnitPath()
		rep.Svc, _ = mgr.Status()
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
	targets, _, err := resolveServiceTargets(f.fs, *f.configPath, *f.label, *f.server)
	if err != nil {
		return fatalf("status: %v", err)
	}
	reports := make([]statusReport, 0, len(targets))
	for _, t := range targets {
		reports = append(reports, collectStatus(t.ConfigPath, t.Label))
	}
	if *asJSON {
		out := reports[0]
		if len(reports) > 1 {
			out.Servers = reports
		}
		raw, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(raw))
		return 0
	}
	allConnected := true
	for i, rep := range reports {
		if len(reports) > 1 {
			if i > 0 {
				fmt.Fprintln(os.Stdout)
			}
			title := rep.Server
			if title == "" {
				title = rep.ConfigPath
			}
			fmt.Fprintf(os.Stdout, "== %s (%s) ==\n", title, rep.Label)
		}
		printStatus(os.Stdout, rep)
		if !rep.Paired || rep.Daemon == nil || !rep.Daemon.Connected {
			allConnected = false
		}
	}
	if !allConnected {
		return 1
	}
	return 0
}

func printStatus(w io.Writer, rep statusReport) {
	if !rep.Paired {
		fmt.Fprintln(w, "Not paired. Connect this computer with `ton618-daemon pair --server <url>`.")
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
			state += ", off until `ton618-daemon start`"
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
		if drops := summarizeDrops(d.Drops, time.Now()); drops != nil {
			fmt.Fprintf(w, "            connection lost %d time(s) in 24 h, last %s: %s\n", drops.Last24h, shortTime(drops.LastAt), drops.LastReason)
		}
		if d.UpgradePending {
			fmt.Fprintln(w, "            a new version is installed; it restarts on it once no agent is running")
		}
	} else if rep.Paired {
		fmt.Fprintln(w, "Daemon:     not running. Start it with `ton618-daemon start`.")
	}
	printUpdate(w, rep.Update)
	if rep.LogPath != "" {
		fmt.Fprintf(w, "Log:        %s\n", rep.LogPath)
	}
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
	targets, matched, err := resolveServiceTargets(f.fs, *f.configPath, *f.label, *f.server)
	if err != nil {
		return fatalf("start: %v", err)
	}
	if strings.TrimSpace(*f.server) != "" && !matched {
		return fatalf("start: this computer is not paired with %s; run `ton618-daemon pair --server %s` first", *f.server, *f.server)
	}
	exitCode := 0
	for _, t := range targets {
		if code := startTarget(t, *wait); code != 0 && exitCode == 0 {
			exitCode = code
		}
	}
	return exitCode
}

func startTarget(t daemonTarget, wait time.Duration) int {
	if _, err := loadSavedConfig(t.ConfigPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fatalf("start: this computer is not paired; run `ton618-daemon pair --server <url>` first")
		}
		return fatalf("start: %v", err)
	}
	mgr, err := openServiceManager(t.Label)
	if err != nil {
		return fatalf("start: %v", err)
	}
	if err := mgr.Start(); err != nil {
		if !errors.Is(err, errServiceNotInstalled) {
			return fatalf("start: %v", err)
		}
		if _, code := ensureService(mgr, t.Label, t.ConfigPath, os.Stdout); code != 0 {
			return code
		}
	} else {
		fmt.Printf("Started %s.\n", mgr.Describe())
	}
	if wait <= 0 {
		return 0
	}
	ctx, stop := signalContext()
	defer stop()
	return waitConnected(ctx, mgr, statePathFor(t.ConfigPath), "", wait, os.Stdout)
}

func runStop(args []string) int {
	f := newServiceFlags("stop")
	if code, ok := f.parse(args); !ok {
		return code
	}
	targets, matched, err := resolveServiceTargets(f.fs, *f.configPath, *f.label, *f.server)
	if err != nil {
		return fatalf("stop: %v", err)
	}
	if strings.TrimSpace(*f.server) != "" && !matched {
		fmt.Printf("Nothing to stop: this computer is not paired with %s.\n", *f.server)
		return 0
	}
	anyStopped := false
	for _, t := range targets {
		stopped, code := stopTarget(t)
		if code != 0 {
			return code
		}
		anyStopped = anyStopped || stopped
	}
	if !anyStopped {
		fmt.Println("Nothing to stop: no background service and no running daemon.")
	}
	return 0
}

func stopTarget(t daemonTarget) (bool, int) {
	stopped := false
	if mgr, err := openServiceManager(t.Label); err == nil {
		if err := verifyServiceOwnership(mgr, t); err != nil {
			return false, fatalf("stop: %v", err)
		}
		switch err := mgr.Stop(); {
		case err == nil:
			fmt.Printf("Stopped %s. It stays off, also after a restart, until `ton618-daemon start`.\n", mgr.Describe())
			stopped = true
		case !errors.Is(err, errServiceNotInstalled):
			return false, fatalf("stop: %v", err)
		}
	}
	// A daemon running in a terminal (or an old `pair`) for this pairing.
	if st, err := readState(statePathFor(t.ConfigPath)); err == nil && st.live() && st.RunsAs != "service" {
		if p, err := os.FindProcess(st.PID); err == nil && p.Signal(os.Interrupt) == nil {
			fmt.Printf("Stopped the ton618-daemon running in a %s (pid %d).\n", st.RunsAs, st.PID)
			stopped = true
		}
	}
	return stopped, 0
}

func runRestart(args []string) int {
	f := newServiceFlags("restart")
	if code, ok := f.parse(args); !ok {
		return code
	}
	targets, matched, err := resolveServiceTargets(f.fs, *f.configPath, *f.label, *f.server)
	if err != nil {
		return fatalf("restart: %v", err)
	}
	if strings.TrimSpace(*f.server) != "" && !matched {
		return fatalf("restart: this computer is not paired with %s", *f.server)
	}
	exitCode := 0
	for _, t := range targets {
		if code := restartTarget(t); code != 0 && exitCode == 0 {
			exitCode = code
		}
	}
	return exitCode
}

func restartTarget(t daemonTarget) int {
	mgr, err := openServiceManager(t.Label)
	if err != nil {
		return fatalf("restart: %v", err)
	}
	if err := mgr.Restart(); err != nil {
		if errors.Is(err, errServiceNotInstalled) {
			return startTarget(t, 45*time.Second)
		}
		return fatalf("restart: %v", err)
	}
	fmt.Printf("Restarted %s.\n", mgr.Describe())
	ctx, stop := signalContext()
	defer stop()
	return waitConnected(ctx, mgr, statePathFor(t.ConfigPath), "", 45*time.Second, os.Stdout)
}

func runUninstall(args []string) int {
	f := newServiceFlags("uninstall")
	keepPairing := f.fs.Bool("keep-pairing", false, "Remove only the service; keep the saved pairing")
	allFlag := f.fs.Bool("all", false, "Remove all paired servers and their services")
	if code, ok := f.parse(args); !ok {
		return code
	}
	releaseLock, lockErr := acquireRegistryLock(context.Background())
	if lockErr != nil {
		return fatalf("uninstall: %v", lockErr)
	}
	defer releaseLock()

	targets, matched, err := resolveServiceTargets(f.fs, *f.configPath, *f.label, *f.server)
	if err != nil {
		return fatalf("uninstall: %v", err)
	}
	if strings.TrimSpace(*f.server) != "" && !matched {
		fmt.Printf("Nothing to uninstall: this computer is not paired with %s.\n", *f.server)
		return 0
	}
	if len(targets) > 1 && !*allFlag {
		fmt.Fprintln(os.Stderr, "ton618-daemon: multiple servers are paired:")
		for _, t := range targets {
			fmt.Fprintf(os.Stderr, "  %s (%s)\n", t.Server, t.Label)
		}
		fmt.Fprintln(os.Stderr, "Pass --server <url> to remove one, or --all to remove all.")
		return 2
	}
	for _, t := range targets {
		if code := uninstallTarget(t, *keepPairing); code != 0 {
			return code
		}
	}
	return 0
}

func uninstallTarget(t daemonTarget, keepPairing bool) int {
	if mgr, err := openServiceManager(t.Label); err == nil {
		if err := verifyServiceOwnership(mgr, t); err != nil {
			return fatalf("uninstall: %v", err)
		}
		st, _ := mgr.Status()
		if err := mgr.Uninstall(); err != nil {
			return fatalf("uninstall: %v", err)
		}
		if st.Installed {
			fmt.Printf("Removed %s.\n", mgr.Describe())
		}
	} else {
		fmt.Fprintf(os.Stderr, "ton618-daemon: %v\n", err)
	}
	if st, err := readState(statePathFor(t.ConfigPath)); err == nil && st.live() {
		if p, err := os.FindProcess(st.PID); err == nil {
			_ = p.Signal(os.Interrupt)
		}
	}
	if keepPairing {
		return 0
	}
	saved, loadErr := loadSavedConfig(t.ConfigPath)
	if err := removePairingFiles(t.ConfigPath); err != nil {
		return fatalf("uninstall: %v", err)
	}
	if loadErr == nil {
		fmt.Printf("Removed the pairing with %s (%s). To remove the device from your account too, open Devices in Ton618 and revoke it.\n", saved.Server, saved.NodeID)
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
	targets, matched, err := resolveServiceTargets(f.fs, *f.configPath, *f.label, *f.server)
	if err != nil {
		return fatalf("logs: %v", err)
	}
	if strings.TrimSpace(*f.server) != "" && !matched {
		return fatalf("logs: this computer is not paired with %s", *f.server)
	}
	if len(targets) > 1 {
		fmt.Fprintln(os.Stderr, "ton618-daemon: multiple servers are paired; pass --server <url>:")
		for _, t := range targets {
			fmt.Fprintf(os.Stderr, "  %s -> %s\n", t.Server, defaultLogPath(t.Label))
		}
		return 2
	}
	label := targets[0].Label
	path := defaultLogPath(label)
	if _, err := os.Stat(path); err != nil {
		// Older systemd writes to the journal instead of the file.
		if mgr, mErr := openServiceManager(label); mErr == nil && mgr.Kind() == "systemd" {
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
	registerCommand("install", "Save a pairing handed over by the desktop app (token in TON618_NODE_TOKEN) and install the service", runInstall)
}

// runInstall is how the desktop app keeps its computer online (TON-143). With a token it saves
// the pairing (keeping separate servers in their own per-server config/service slot, and refusing
// to overwrite a CLI pairing for the same server) and installs the service; without one it
// installs the service for the pairing already saved. It prints `status --json`.
// Exit 4: this computer is already paired by the CLI with this server (or another server when
// an explicit config path was given).
func runInstall(args []string) int {
	f := newServiceFlags("install")
	nodeID := f.fs.String("node-id", "", "Node id the token belongs to")
	name := f.fs.String("name", "", "Display name")
	managedBy := f.fs.String("managed-by", "", "Who owns the service: desktop | (empty for the CLI)")
	wait := f.fs.Duration("wait", 20*time.Second, "How long to wait for the connection")
	if code, ok := f.parse(args); !ok {
		return code
	}
	token := strings.TrimSpace(os.Getenv("TON618_NODE_TOKEN"))
	releaseLock, lockErr := acquireRegistryLock(context.Background())
	if lockErr != nil {
		return fatalf("install: %v", lockErr)
	}
	locked := true
	unlock := func() {
		if locked {
			locked = false
			releaseLock()
		}
	}
	defer unlock()

	var target daemonTarget
	if token != "" {
		srv := strings.TrimRight(strings.TrimSpace(*f.server), "/")
		if _, err := wsURLFor(srv); err != nil || strings.TrimSpace(*nodeID) == "" {
			return fatalf("install: --server and --node-id are required with a token")
		}
		var err error
		target, err = resolveTargetForServer(f.fs, *f.configPath, *f.label, srv)
		if err != nil {
			return fatalf("install: %v", err)
		}
	} else {
		targets, matched, err := resolveServiceTargets(f.fs, *f.configPath, *f.label, *f.server)
		if err != nil {
			return fatalf("install: %v", err)
		}
		if strings.TrimSpace(*f.server) != "" && !matched {
			return fatalf("install: this computer is not paired with %s", *f.server)
		}
		if len(targets) != 1 {
			return fatalf("install: multiple servers are paired; pass --server <url>")
		}
		target = targets[0]
	}
	cfgPath := target.ConfigPath
	label := target.Label
	existing, loadErr := loadSavedConfig(cfgPath)
	mgr, err := openServiceManager(label)
	if err != nil {
		return fatalf("install: %v", err)
	}
	if token != "" {
		srv := strings.TrimRight(strings.TrimSpace(*f.server), "/")
		// Never replace a pairing someone made with the CLI (another server on an explicit config,
		// or another node on this server): the caller adopts it or runs its own daemon instead.
		if loadErr == nil && existing.ManagedBy != "desktop" && (!sameServer(existing.Server, srv) || existing.NodeID != strings.TrimSpace(*nodeID)) {
			fmt.Fprintf(os.Stderr, "ton618-daemon: this computer is already paired with %s as %s\n", existing.Server, existing.NodeID)
			return 4
		}
		// Never overwrite another server's saved pairing on a pinned config path (even Desktop-owned).
		if loadErr == nil && !sameServer(existing.Server, srv) {
			return fatalf("install: config %s is paired with %s, not %s", cfgPath, existing.Server, srv)
		}
		if err := verifyServiceOwnership(mgr, daemonTarget{ConfigPath: cfgPath, Label: label, Server: srv}); err != nil {
			return fatalf("install: %v", err)
		}
		saved := savedConfig{Server: srv, NodeID: strings.TrimSpace(*nodeID), Token: token, Kind: "device",
			Name: strings.TrimSpace(*name), PairedAt: time.Now().UTC().Format(time.RFC3339), ManagedBy: strings.TrimSpace(*managedBy)}
		if loadErr == nil && existing.NodeID == saved.NodeID && existing.PairedAt != "" {
			saved.PairedAt = existing.PairedAt
		}
		if err := replacePairing(cfgPath, saved); err != nil {
			return fatalf("install: save %s: %v", cfgPath, err)
		}
	} else if loadErr != nil {
		return fatalf("install: %v", loadErr)
	}
	if _, code := ensureService(mgr, label, cfgPath, os.Stderr); code != 0 {
		return code
	}
	if token != "" && loadErr == nil && existing.Token != token {
		if now, err := loadSavedConfig(cfgPath); err == nil && now.Token == token {
			// A new token for the same pairing (re-enrolled): the running daemon holds the old one.
			if err := mgr.Restart(); err != nil {
				return fatalf("install: restart: %v", err)
			}
		}
	}
	unlock()
	if *wait > 0 {
		ctx, stop := signalContext()
		_ = waitConnected(ctx, mgr, statePathFor(cfgPath), "", *wait, io.Discard)
		stop()
	}
	raw, _ := json.MarshalIndent(collectStatus(cfgPath, label), "", "  ")
	fmt.Println(string(raw))
	return 0
}
