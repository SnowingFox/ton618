package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// ── trial and rollback ───────────────────────────────────────────────────────

// trialOnStart is the first thing a service daemon does (`run --service`), before it reads its
// pairing: when this binary is a version the updater installed and it already failed to start
// trialMaxStarts times, the previous binary is put back and it returns true (the caller exits
// so the service manager starts that one).
func trialOnStart(configPath string, logf func(string, ...any)) bool {
	bin, err := daemonBinaryPath()
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		bin = real
	}
	u := &updater{binary: bin, current: version, store: &updateStore{path: updatePathFor(configPath)}, now: time.Now, logf: logf}
	return u.beginTrial()
}

// beginTrial runs before a service daemon connects. When this is a version the updater just
// installed and it already failed to start trialMaxStarts times, it puts the previous binary
// back and returns rollback=true (the caller exits so the service manager starts it).
func (u *updater) beginTrial() (rollback bool) {
	var inTrial bool
	var starts int
	u.store.change(func(r *updateRecord) {
		in := r.Installed
		if in == nil {
			return
		}
		switch {
		case selfupdate.Same(in.Version, u.current):
			if !in.Confirmed {
				in.Starts++
				inTrial, starts = true, in.Starts
			}
		case selfupdate.Same(in.Previous, u.current) && !in.Confirmed && in.SHA256 != "" && fileMatches(firstNonEmpty(in.Binary, u.binary), in.SHA256):
			// Installed but this is still the previous binary (it restarts on the new one soon).
		default:
			// Something else replaced the binary since (install.sh, a person): not our trial.
			r.Installed = nil
		}
	})
	if !inTrial {
		return false
	}
	if starts > trialMaxStarts {
		return u.rollback(fmt.Sprintf("it stopped %d times right after starting", starts-1))
	}
	u.logf("self-update: trying %s (start %d of %d; it must connect within %s)", selfupdate.Display(u.current), starts, trialMaxStarts, trialWindow)
	return false
}

// watchTrial confirms the new version once it connects, or rolls back when it doesn't within
// trialWindow although the previous version was connected. restart makes the daemon exit for
// the service manager. Returns at once when there is no trial.
func (u *updater) watchTrial(ctx context.Context, idle func() bool, restart func()) {
	u.watchTrialWithin(ctx, trialWindow, idle, restart)
}

func (u *updater) watchTrialWithin(ctx context.Context, window time.Duration, idle func() bool, restart func()) {
	rec := u.store.load()
	in := rec.Installed
	if in == nil || in.Confirmed || !selfupdate.Same(in.Version, u.current) {
		return
	}
	settle := u.settle
	if settle <= 0 {
		settle = trialSettle
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-u.connectedCh:
		u.confirmAfterSettle(ctx, settle)
		return
	case <-timer.C:
	}
	if u.connected() {
		u.confirmAfterSettle(ctx, settle)
		return
	}
	if !in.ConnectedBefore {
		// The previous version was not connected either; the server or network is the problem.
		u.confirm("running; the server was unreachable before the update too")
		return
	}
	if u.serverUp != nil && !u.serverUp() {
		u.confirm("running; the server does not answer right now, so it is not the new version's fault")
		return
	}
	for !idle() { // never interrupt work (not connected, so there is none to speak of)
		select {
		case <-ctx.Done():
			return
		case <-u.connectedCh:
			u.confirmAfterSettle(ctx, settle)
			return
		case <-time.After(5 * time.Second):
		}
	}
	if u.rollback(fmt.Sprintf("it did not connect within %s", window)) {
		restart()
	}
}

// confirmAfterSettle keeps the new version once it has stayed up for settle after connecting.
// If the process dies before then (a crash on the server's first request), the record stays
// unconfirmed: the next start counts against the trial and the watchdog still rolls it back.
func (u *updater) confirmAfterSettle(ctx context.Context, settle time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(settle):
	}
	u.confirm(fmt.Sprintf("connected and running for %s", settle))
}

func (u *updater) confirm(how string) {
	var prev string
	u.store.change(func(r *updateRecord) {
		if r.Installed != nil && selfupdate.Same(r.Installed.Version, u.current) {
			r.Installed.Confirmed, r.Installed.ConfirmedAt = true, u.stamp()
			prev = r.Installed.Previous
		}
	})
	u.logf("self-update: %s works (%s); keeping it", selfupdate.Display(u.current), how)
	rec := u.store.load()
	u.setStatus(updateStatus{State: "updated", Version: u.current, Latest: rec.Latest, Message: "from " + selfupdate.Display(prev)})
}

// rollback puts the .bak back over the binary. It reports whether it did.
func (u *updater) rollback(reason string) bool {
	rec := u.store.load()
	in := rec.Installed
	if in == nil || in.Confirmed {
		return false
	}
	backup := firstNonEmpty(in.Backup, u.binary+".bak")
	target := firstNonEmpty(in.Binary, u.binary)
	if _, err := os.Stat(backup); err != nil {
		u.logf("self-update: %s fails (%s) but there is no %s to roll back to", selfupdate.Display(u.current), reason, backup)
		return false
	}
	// Decide and swap under the record lock, so a confirmation from the new process (or a
	// rollback by the other side) can't slip in between.
	var did bool
	var renameErr error
	u.store.change(func(r *updateRecord) {
		cur := r.Installed
		if cur == nil || cur.Confirmed || !selfupdate.Same(cur.Version, in.Version) {
			return
		}
		if renameErr = os.Rename(backup, target); renameErr != nil {
			return
		}
		r.RolledBack = &rollbackRecord{Version: in.Version, To: in.Previous, Reason: reason, At: u.stamp()}
		r.Installed = nil
		did = true
	})
	if renameErr != nil {
		u.logf("self-update: roll back to %s: %v", backup, renameErr)
	}
	if !did {
		return false
	}
	u.logf("self-update: rolled back from %s to %s: %s", selfupdate.Display(in.Version), selfupdate.Display(in.Previous), reason)
	return true
}

// startRestartWatchdog runs just before the daemon exits to restart on a version it installed.
// It starts the previous binary (<binary>.bak, known to work) on its own, outside the service,
// as `update-watch`: if the new version has not proved itself within trialWindow+watchdogGrace
// (connected, or kept running when the server was unreachable before), the watchdog puts the
// .bak back and restarts the service on it. That covers a new binary that can't start at all,
// which the new version's own trial can't.
func (u *updater) startRestartWatchdog(label, configPath string) {
	u.swapMu.Lock()
	defer u.swapMu.Unlock()
	rec := u.store.load()
	in := rec.Installed
	if label == "" || in == nil || in.Confirmed || selfupdate.Same(in.Version, u.current) || !selfupdate.Same(in.Previous, u.current) {
		return
	}
	if in.SHA256 != "" && !fileMatches(firstNonEmpty(in.Binary, u.binary), in.SHA256) {
		return
	}
	backup := firstNonEmpty(in.Backup, u.binary+".bak")
	if _, err := os.Stat(backup); err != nil {
		u.logf("self-update: no %s, so no watchdog for %s", backup, selfupdate.Display(in.Version))
		return
	}
	wait := trialWindow + watchdogGrace
	args := []string{"update-watch", "--config", configPath, "--label", label, "--version", in.Version, "--wait", wait.String()}
	if err := spawnDetached(backup, args, label); err != nil {
		u.logf("self-update: could not start the watchdog: %v", err)
		return
	}
	u.logf("self-update: watchdog started; it goes back to %s if %s has not started within %s", selfupdate.Display(u.current), selfupdate.Display(in.Version), wait)
}

// watchRestart is `update-watch`: wait for the new version to prove itself, else roll back and
// restart the service.
func watchRestart(store *updateStore, want string, wait time.Duration, logf func(string, ...any)) int {
	deadline := time.Now().Add(wait)
	for {
		rec := store.load()
		in := rec.Installed
		if in == nil || !selfupdate.Same(in.Version, want) {
			logf("self-update watchdog: %s is no longer the pending update; done", selfupdate.Display(want))
			return 0
		}
		if in.Confirmed {
			logf("self-update watchdog: %s started fine; done", selfupdate.Display(want))
			return 0
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(2 * time.Second)
	}
	in := store.load().Installed
	if in == nil || in.Confirmed || !selfupdate.Same(in.Version, want) {
		return 0 // settled while we looked
	}
	if in.SHA256 != "" {
		if sum, err := fileSHA256(in.Binary); err != nil || sum != in.SHA256 {
			logf("self-update watchdog: %s was replaced by something else since; leaving it", in.Binary)
			return 0
		}
	}
	u := &updater{binary: in.Binary, current: in.Version, store: store, now: time.Now, logf: logf}
	if !u.rollback(fmt.Sprintf("it had not started within %s", wait)) {
		return 1
	}
	// No forced restart (it could cut a running turn): a crashing new version is restarted by
	// the service manager within seconds and now gets the restored binary; one that runs without
	// connecting sees the rollback in its binaryWatcher and restarts once idle.
	logf("self-update watchdog: put %s back; the service restarts on it", selfupdate.Display(in.Previous))
	return 0
}

// manualRollback is `ton618-daemon update --rollback`: put <binary>.bak back.
func manualRollback(binary string, store *updateStore, now func() time.Time) (string, error) {
	backup := binary + ".bak"
	if _, err := os.Stat(backup); err != nil {
		return "", fmt.Errorf("there is no previous version to go back to (%s)", backup)
	}
	lock, ok, err := tryLock(strings.TrimSuffix(store.path, ".update.json") + ".update.lock")
	if err == nil && !ok {
		return "", errUpdateBusy
	}
	defer lock.release()
	prev, err := runVersionOutput(backup)
	if err != nil {
		return "", fmt.Errorf("the previous version (%s) does not run: %w", backup, err)
	}
	if err := os.Rename(backup, binary); err != nil {
		return "", err
	}
	store.change(func(r *updateRecord) {
		if r.Installed != nil {
			r.RolledBack = &rollbackRecord{Version: r.Installed.Version, To: r.Installed.Previous, Reason: "rolled back by hand", At: now().UTC().Format(time.RFC3339Nano)}
		}
		r.Installed = nil
	})
	return lastLine(prev), nil
}
