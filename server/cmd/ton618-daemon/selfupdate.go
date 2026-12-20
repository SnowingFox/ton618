package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// ── updater ──────────────────────────────────────────────────────────────────

type updater struct {
	mode    updateMode
	reason  string
	binary  string // the file to replace
	current string // this daemon's version
	goos    string
	goarch  string
	source  releaseSource
	store   *updateStore
	lock    string // update lock file
	http    *http.Client
	now     func() time.Time
	logf    func(format string, args ...any)
	// runVersion runs `<path> version` and returns what it printed.
	runVersion func(path string) (string, error)
	// verifyKey (Ed25519/minisign public key) and optional verifyChecksumSig hook verify checksums before execution.
	verifyKey         string
	verifyChecksumSig func(ctx context.Context, rel selfupdate.Release, sums []byte) error
	// renameBinary replaces the binary on disk (defaults to os.Rename; injectable in tests).
	renameBinary func(oldpath, newpath string) error
	// report sends a status to the server and the state file (nil: nowhere).
	report func(updateStatus)
	// connected reports whether the daemon has a live session (the trial and ConnectedBefore).
	connected func() bool
	// serverUp reports whether the server answers at all (a version that can't connect while
	// the server is down is not to blame). Nil: assume it does.
	serverUp func() bool
	// firstDelay overrides the wait before the first automatic check (tests, smoke runs).
	firstDelay time.Duration
	// settle overrides trialSettle (tests).
	settle time.Duration

	swapMu      sync.Mutex
	mu          sync.Mutex
	busy        bool
	last        updateStatus
	kick        chan bool // a check now; true = asked by a person (ignores the rollback hold)
	connectedCh chan struct{}
	connOnce    sync.Once
}

type updaterConfig struct {
	ConfigPath string
	Server     string
	Mode       updateMode
	Reason     string
	Binary     string
	Logf       func(format string, args ...any)
	Report     func(updateStatus)
	Connected  func() bool
}

func newUpdater(c updaterConfig) *updater {
	src := newReleaseSource(c.Server)
	u := &updater{
		mode:         c.Mode,
		reason:       c.Reason,
		binary:       c.Binary,
		current:      version,
		goos:         runtime.GOOS,
		goarch:       runtime.GOARCH,
		source:       src,
		store:        &updateStore{path: updatePathFor(c.ConfigPath)},
		lock:         updateLockPathFor(c.ConfigPath),
		http:         newPinnedDownloadClient(c.Server, src.github.Repo, 0),
		now:          time.Now,
		logf:         c.Logf,
		runVersion:   runVersionOutput,
		verifyKey:    resolveReleaseVerifyKey(),
		renameBinary: os.Rename,
		report:       c.Report,
		connected:    c.Connected,
		serverUp:     serverAnswers(c.Server),
		kick:         make(chan bool, 1),
		connectedCh:  make(chan struct{}),
	}
	if d, err := time.ParseDuration(strings.TrimSpace(os.Getenv(updateDelayEnv))); err == nil && d > 0 {
		u.firstDelay = d
	}
	if u.logf == nil {
		u.logf = func(string, ...any) {}
	}
	if u.connected == nil {
		u.connected = func() bool { return false }
	}
	return u
}

// serverAnswers returns a check that the server's /api/health answers (any HTTP status).
func serverAnswers(server string) func() bool {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if server == "" {
		return nil
	}
	return func() bool {
		client := newPinnedServerClient(server, 5*time.Second)
		resp, err := client.Get(server + "/api/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode < 500
	}
}

func runVersionOutput(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (u *updater) stamp() string { return u.now().UTC().Format(time.RFC3339Nano) }

func (u *updater) setStatus(st updateStatus) {
	st.Mode, st.Current, st.At = string(u.mode), u.current, u.stamp()
	u.mu.Lock()
	u.last = st
	u.mu.Unlock()
	if u.report != nil {
		u.report(st)
	}
}

// lastStatus is what to send again after a reconnect.
func (u *updater) lastStatus() (updateStatus, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.last, u.last.State != ""
}

// initialStatus is the status a starting daemon reports, from the record.
func (u *updater) initialStatus() {
	rec := u.store.load()
	switch {
	case u.mode != modeAuto:
		u.setStatus(updateStatus{State: "disabled", Message: u.reason, Latest: rec.Latest})
	case rec.RolledBack != nil && selfupdate.Same(rec.RolledBack.To, u.current) && u.recent(rec.RolledBack.At, rolledBackHold):
		u.setStatus(updateStatus{State: "rolled_back", Version: rec.RolledBack.Version, Latest: rec.Latest, Message: rec.RolledBack.Reason})
	case rec.Installed != nil && selfupdate.Same(rec.Installed.Version, u.current) && u.recent(rec.Installed.InstalledAt, 24*time.Hour):
		u.setStatus(updateStatus{State: "updated", Version: u.current, Latest: rec.Latest, Message: "from " + selfupdate.Display(rec.Installed.Previous)})
	case rec.Latest != "" && selfupdate.IsNewer(rec.Latest, u.current):
		u.setStatus(updateStatus{State: "available", Latest: rec.Latest, Version: rec.Latest})
	case rec.LastCheckAt != "":
		u.setStatus(updateStatus{State: "up_to_date", Latest: rec.Latest})
	}
}

func (u *updater) recent(rfc string, within time.Duration) bool {
	t, err := time.Parse(time.RFC3339Nano, rfc)
	return err == nil && u.now().Sub(t) < within
}

// markConnected is the daemon's OnConnected: ends a trial well and re-sends the last status.
func (u *updater) markConnected() {
	u.connOnce.Do(func() { close(u.connectedCh) })
}

// run checks on schedule (and when kicked) until ctx ends. Only in modeAuto.
func (u *updater) run(ctx context.Context) {
	if u.mode != modeAuto {
		u.logf("self-update is off: %s", u.reason)
		return
	}
	wait := u.firstWait()
	u.logf("self-update: first check in %s, then every %s", wait.Round(time.Second), updateEvery)
	for {
		timer := time.NewTimer(wait)
		manual := false
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case manual = <-u.kick:
			timer.Stop()
		}
		wait = u.cycle(ctx, manual)
	}
}

// firstWait: soon after start (with jitter), unless the last check was recent or a failure
// backoff is still running.
func (u *updater) firstWait() time.Duration {
	if u.firstDelay > 0 {
		return u.firstDelay
	}
	now := u.now()
	wait := 30*time.Second + time.Duration(rand.Int64N(int64(270*time.Second)))
	rec := u.store.load()
	if t, err := time.Parse(time.RFC3339Nano, rec.LastCheckAt); err == nil {
		if due := t.Add(updateEvery).Sub(now); due > wait {
			wait = jitter(due)
		}
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.NextCheckAt); err == nil {
		if due := t.Sub(now); due > wait {
			wait = due
		}
	}
	return wait
}

// jitter spreads d by ±10% so devices don't all ask at once.
func jitter(d time.Duration) time.Duration {
	spread := int64(d / 10)
	if spread <= 0 {
		return d
	}
	return d - time.Duration(spread) + time.Duration(rand.Int64N(2*spread))
}

func retryDelay(failures int) time.Duration {
	d := updateRetryBase
	for i := 1; i < failures && d < updateRetryMax; i++ {
		d *= 2
	}
	if d > updateRetryMax {
		d = updateRetryMax
	}
	return d
}

// requestNow is node.update_check (the server's "Update now"): answer at once, check in the
// background.
func (u *updater) requestNow(req node.UpdateCheckPayload) node.UpdateCheckResultPayload {
	out := node.UpdateCheckResultPayload{Mode: string(u.mode)}
	if u.mode != modeAuto {
		out.Message = "this daemon does not update itself: " + u.reason
		return out
	}
	who := strings.TrimSpace(req.RequestedBy)
	if who == "" {
		who = "the server"
	}
	u.mu.Lock()
	busy := u.busy
	u.mu.Unlock()
	if in := u.pendingInstall(); in != nil {
		out.Accepted, out.State, out.Version = true, "installed", in.Version
		out.Message = "installed; it restarts on it once no agent is running"
		return out
	}
	out.Accepted, out.State = true, "checking"
	if busy {
		return out
	}
	u.logf("self-update: %s asked for an update check", who)
	select {
	case u.kick <- true:
	default:
	}
	return out
}

// cycle runs one check (and install when there is something newer) and returns the wait until
// the next one.
func (u *updater) cycle(ctx context.Context, manual bool) time.Duration {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return updateEvery
	}
	u.busy = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	if in := u.pendingInstall(); in != nil {
		// Already installed; binaryWatcher restarts on it once idle.
		u.setStatus(updateStatus{State: "installed", Version: in.Version, Latest: u.store.load().Latest})
		return updateEvery
	}
	u.setStatus(updateStatus{State: "checking"})
	rel, err := u.check(ctx)
	if err != nil {
		return u.failed("check", err)
	}
	if !selfupdate.IsNewer(rel.Version, u.current) {
		rec := u.store.change(func(r *updateRecord) { r.Failures, r.NextCheckAt, r.LastError = 0, "", "" })
		u.logf("self-update: %s is the latest version", selfupdate.Display(u.current))
		if in := rec.Installed; in != nil && in.Confirmed && selfupdate.Same(in.Version, u.current) && u.recent(in.InstalledAt, 24*time.Hour) {
			// Keep saying "Updated to" for a day after an update.
			u.setStatus(updateStatus{State: "updated", Version: u.current, Latest: rel.Version, Message: "from " + selfupdate.Display(in.Previous)})
		} else {
			u.setStatus(updateStatus{State: "up_to_date", Latest: rel.Version})
		}
		return jitter(updateEvery)
	}
	rec := u.store.load()
	if rb := rec.RolledBack; !manual && rb != nil && selfupdate.Same(rb.Version, rel.Version) && u.recent(rb.At, rolledBackHold) {
		msg := fmt.Sprintf("%s was rolled back (%s); not trying it again automatically until a day has passed", selfupdate.Display(rb.Version), rb.Reason)
		u.logf("self-update: %s", msg)
		u.setStatus(updateStatus{State: "available", Latest: rel.Version, Version: rel.Version, Message: msg})
		return jitter(updateEvery)
	}
	if rel.URL == "" {
		msg := rel.Message
		if msg == "" {
			msg = "no build for " + u.goos + "/" + u.goarch
		}
		u.logf("self-update: %s is out, but %s", selfupdate.Display(rel.Version), msg)
		u.setStatus(updateStatus{State: "available", Latest: rel.Version, Version: rel.Version, Message: msg})
		return jitter(updateEvery)
	}
	u.setStatus(updateStatus{State: "downloading", Latest: rel.Version, Version: rel.Version})
	if err := u.install(ctx, rel); err != nil {
		return u.failed("install "+selfupdate.Display(rel.Version), err)
	}
	u.store.change(func(r *updateRecord) { r.Failures, r.NextCheckAt, r.LastError = 0, "", "" })
	u.setStatus(updateStatus{State: "installed", Latest: rel.Version, Version: rel.Version,
		Message: "restarts on it once no agent is running"})
	return jitter(updateEvery)
}

func (u *updater) failed(what string, err error) time.Duration {
	rec := u.store.change(func(r *updateRecord) {
		r.Failures++
		r.LastError = err.Error()
		r.NextCheckAt = u.now().Add(retryDelay(r.Failures)).UTC().Format(time.RFC3339Nano)
	})
	wait := retryDelay(rec.Failures)
	u.logf("self-update: %s failed: %v; trying again in %s", what, err, wait)
	u.setStatus(updateStatus{State: "failed", Latest: rec.Latest, Message: err.Error()})
	return wait
}

// check asks the source for the latest version and records the answer.
func (u *updater) check(ctx context.Context) (selfupdate.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	rel, err := u.source.latest(ctx, u.goos, u.goarch)
	if err == nil && strings.TrimSpace(rel.Version) == "" {
		err = errors.New(firstNonEmpty(rel.Message, "the release has no version"))
	}
	if err == nil {
		if _, ok := selfupdate.Parse(rel.Version); !ok {
			err = fmt.Errorf("the latest release %q is not a version", rel.Version)
		}
	}
	u.store.change(func(r *updateRecord) {
		r.LastCheckAt = u.stamp()
		if err == nil {
			r.Latest, r.Source = rel.Version, rel.Source
		}
	})
	return rel, err
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// pendingInstall is the version this daemon installed and has not restarted on yet. A record
// whose file was replaced since (install.sh, a person, a package) is dropped: the binary on disk
// is what the service restarts on.
func (u *updater) pendingInstall() *installRecord {
	rec := u.store.load()
	in := rec.Installed
	if in == nil || selfupdate.Same(in.Version, u.current) {
		return nil
	}
	if in.SHA256 != "" {
		if sum, err := fileSHA256(firstNonEmpty(in.Binary, u.binary)); err == nil && sum == in.SHA256 {
			return in
		}
	} else if out, err := u.runVersion(firstNonEmpty(in.Binary, u.binary)); err == nil && selfupdate.Same(lastLine(out), in.Version) {
		return in
	}
	u.logf("self-update: %s is no longer the file at %s; forgetting it", selfupdate.Display(in.Version), firstNonEmpty(in.Binary, u.binary))
	u.store.change(func(r *updateRecord) {
		if r.Installed != nil && selfupdate.Same(r.Installed.Version, in.Version) {
			r.Installed = nil
		}
	})
	return nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}
