package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// `ton618-daemon update [--check] [--rollback]` (TON-198).

func init() {
	registerCommand("update", "Check for a new version and install it (--check: only check; --rollback: go back to the previous one)", runUpdate)
	registerCommand("update-watch", "Used by the self-update: goes back to the previous version if a new one does not start", runUpdateWatch)
}

func runUpdateWatch(args []string) int {
	fs := flag.NewFlagSet("ton618-daemon update-watch", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath(), "Pairing saved by `ton618-daemon pair`")
	label := fs.String("label", "", "Service label")
	want := fs.String("version", "", "The version that was installed")
	wait := fs.Duration("wait", trialWindow+watchdogGrace, "How long the new version has to start")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*label) == "" || strings.TrimSpace(*want) == "" {
		return fatalf("update-watch: --label and --version are required")
	}
	logger := newLogger() // stderr: the service log (spawnDetached)
	return watchRestart(&updateStore{path: updatePathFor(*configPath)}, *want, *wait, logger.Printf)
}

// updateReport is the self-update part of `status` (and `status --json`).
type updateReport struct {
	Mode        string `json:"mode"`
	Reason      string `json:"reason,omitempty"`
	Current     string `json:"current"`
	Latest      string `json:"latest,omitempty"`
	LastCheckAt string `json:"lastCheckAt,omitempty"`
	NextCheckAt string `json:"nextCheckAt,omitempty"`
	LastError   string `json:"lastError,omitempty"`
	// State and Message: what the running daemon last did (see updateStatus).
	State      string          `json:"state,omitempty"`
	Message    string          `json:"message,omitempty"`
	Installed  *installRecord  `json:"installed,omitempty"`
	RolledBack *rollbackRecord `json:"rolledBack,omitempty"`
}

// collectUpdate describes the self-update of the daemon for configPath: the running daemon's
// view when it runs, else what this binary would do.
func collectUpdate(configPath string, saved *savedConfig, running *daemonState, serviceInstalled bool) updateReport {
	rep := updateReport{Current: version}
	managedBy := ""
	if saved != nil {
		managedBy = saved.ManagedBy
	}
	if running != nil && running.UpdateMode != "" {
		rep.Mode, rep.Current = running.UpdateMode, running.Version
		if u := running.Update; u != nil {
			rep.State, rep.Message = u.State, u.Message
			if u.State == "disabled" {
				rep.Reason = u.Message
			}
		}
	} else if bin, err := daemonBinaryPath(); err == nil {
		m, reason, _ := decideUpdateMode(modeInput{Binary: bin, Version: version, RunsAs: "service", Service: serviceInstalled, ManagedBy: managedBy})
		rep.Mode, rep.Reason = string(m), reason
	} else {
		rep.Mode, rep.Reason = string(modeDev), err.Error()
	}
	rec := (&updateStore{path: updatePathFor(configPath)}).load()
	rep.Latest, rep.LastCheckAt, rep.NextCheckAt, rep.LastError = rec.Latest, rec.LastCheckAt, rec.NextCheckAt, rec.LastError
	rep.Installed, rep.RolledBack = rec.Installed, rec.RolledBack
	return rep
}

func printUpdate(w io.Writer, u updateReport) {
	line := selfupdate.Display(orDev(u.Current))
	switch {
	case u.Latest != "" && selfupdate.IsNewer(u.Latest, u.Current):
		line += ", " + selfupdate.Display(u.Latest) + " is available"
	case u.Latest != "":
		line += ", the latest"
	}
	if u.LastCheckAt != "" {
		line += " (checked " + shortTime(u.LastCheckAt) + ")"
	}
	fmt.Fprintf(w, "Version:    %s\n", line)
	switch updateMode(u.Mode) {
	case modeAuto:
		msg := "updates itself every 6 hours, once no agent is running"
		switch u.State {
		case "installed":
			if u.Installed != nil {
				msg = selfupdate.Display(u.Installed.Version) + " is installed; it restarts on it once no agent is running"
			}
		case "failed":
			msg = "last attempt failed: " + u.Message
			if u.NextCheckAt != "" {
				msg += "; next try " + shortTime(u.NextCheckAt)
			}
		case "rolled_back":
			if u.RolledBack != nil {
				msg = "went back from " + selfupdate.Display(u.RolledBack.Version) + ": " + u.RolledBack.Reason
			}
		}
		fmt.Fprintf(w, "Updates:    %s\n", msg)
	case modeDesktop:
		fmt.Fprintln(w, "Updates:    the desktop app updates it")
	case modeOff:
		fmt.Fprintf(w, "Updates:    off (%s); `ton618-daemon update` installs new versions\n", autoUpdateEnv+"=0")
	default:
		if u.Reason != "" {
			fmt.Fprintf(w, "Updates:    not automatic: %s\n", u.Reason)
		}
	}
}

func runUpdate(args []string) int {
	fs := flag.NewFlagSet("ton618-daemon update", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath(), "Pairing saved by `ton618-daemon pair`")
	serverFlag := fs.String("server", "", "Server URL when multiple servers are paired")
	checkOnly := fs.Bool("check", false, "Only check; install nothing")
	rollback := fs.Bool("rollback", false, "Go back to the previous version (<binary>.bak)")
	asJSON := fs.Bool("json", false, "Print the result as JSON")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if !isExplicitConfig(fs) {
		targets, matched, err := resolveServiceTargets(fs, *configPath, "", *serverFlag)
		if err != nil {
			return fatalf("update: %v", err)
		}
		if strings.TrimSpace(*serverFlag) != "" && !matched {
			return fatalf("update: this computer is not paired with %s", *serverFlag)
		}
		if len(targets) > 1 {
			return fatalf("update: multiple servers are paired; pass --server <url> (see `ton618-daemon status`)")
		}
		if len(targets) == 1 {
			*configPath = targets[0].ConfigPath
		}
	}
	bin, err := daemonBinaryPath()
	if err != nil {
		return fatalf("update: %v", err)
	}
	server := ""
	var saved *savedConfig
	if cfg, err := loadSavedConfig(*configPath); err == nil {
		server, saved = cfg.Server, &cfg
	} else if !errors.Is(err, os.ErrNotExist) {
		return fatalf("update: %v", err)
	}
	running := (*daemonState)(nil)
	if st, err := readState(statePathFor(*configPath)); err == nil && st.live() {
		running = &st
	}
	managedBy := ""
	if saved != nil {
		managedBy = saved.ManagedBy
	}
	mode, reason, target := decideUpdateMode(modeInput{Binary: bin, Version: version, RunsAs: "terminal", ManagedBy: managedBy})
	store := &updateStore{path: updatePathFor(*configPath)}
	logger := newLogger()

	if *rollback {
		if mode == modeDesktop || mode == modeManaged {
			return fatalf("update: %s; it is not rolled back here", reason)
		}
		prev, err := manualRollback(target, store, time.Now)
		if err != nil {
			return fatalf("update: %v", err)
		}
		logger.Printf("self-update: rolled back %s to %s by hand", target, orDev(prev))
		fmt.Printf("Went back to %s at %s.\n", selfupdate.Display(orDev(prev)), target)
		printRestartNote(running)
		return 0
	}

	u := newUpdater(updaterConfig{
		ConfigPath: *configPath,
		Server:     server,
		Mode:       mode,
		Reason:     reason,
		Binary:     target,
		Logf:       logger.Printf,
		Connected:  func() bool { return running != nil && running.Connected },
	})
	u.logf = func(format string, args ...any) {} // the command prints its own lines
	ctx, stop := signalContext()
	defer stop()

	rel, err := u.check(ctx)
	if err != nil {
		return fatalf("update: can't check for a new version: %v", err)
	}
	newer := selfupdate.IsNewer(rel.Version, version)
	if *asJSON && *checkOnly {
		raw, _ := json.MarshalIndent(map[string]any{
			"current": version, "latest": rel.Version, "available": newer, "mode": mode, "reason": reason,
			"source": rel.Source, "message": rel.Message,
		}, "", "  ")
		fmt.Println(string(raw))
		return 0
	}
	if !newer {
		fmt.Printf("%s is the latest version.\n", selfupdate.Display(orDev(version)))
		if mode == modeDev && selfupdate.IsNewer(rel.Version, "0.0.0") {
			fmt.Printf("This is a development build; the latest release is %s.\n", selfupdate.Display(rel.Version))
		}
		return 0
	}
	fmt.Printf("%s is available (this is %s).\n", selfupdate.Display(rel.Version), selfupdate.Display(orDev(version)))
	if *checkOnly {
		if mode.manualAllowed() {
			fmt.Println("Install it with `ton618-daemon update`.")
		} else {
			fmt.Printf("It is not installed here: %s.\n", reason)
		}
		return 0
	}
	if !mode.manualAllowed() {
		return fatalf("update: not installing it here: %s", reason)
	}
	if rel.URL == "" {
		return fatalf("update: %s", firstNonEmpty(rel.Message, "the release has no build for this computer"))
	}
	fmt.Printf("Downloading %s...\n", rel.AssetName)
	if err := u.install(ctx, rel); err != nil {
		return fatalf("update: %v", err)
	}
	logger.Printf("self-update: installed %s at %s by hand (previous kept as %s.bak)", selfupdate.Display(rel.Version), target, target)
	fmt.Printf("Installed %s at %s (checksum verified). The previous version is kept as %s.bak.\n", selfupdate.Display(rel.Version), target, target)
	printRestartNote(running)
	return 0
}

func printRestartNote(running *daemonState) {
	switch {
	case running != nil && running.Label != "":
		fmt.Println("The background service restarts on it once no agent is running.")
	case running != nil:
		fmt.Printf("Restart the ton618-daemon running in a %s (pid %d) to use it.\n", running.RunsAs, running.PID)
	}
}
