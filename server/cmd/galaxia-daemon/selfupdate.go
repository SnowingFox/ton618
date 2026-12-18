package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// Self-update (TON-198). A daemon kept running by its background service checks for a new
// release every 6 hours (and soon after it starts), downloads the build for this OS and CPU next
// to its binary, verifies its sha256 against the release's checksums file, runs `version` on it
// and renames it over the running binary, keeping the old one as <binary>.bak. binaryWatcher
// then restarts the daemon on the new file once no agent is running. The new version gets one
// trial: if it crashes on start three times, or (when the old one was connected) does not reach
// the server within 60 seconds, it puts the .bak back and restarts on it.
//
// It never updates a binary the desktop app owns (the app ships its own), one a package manager
// installed or that sits in a directory it can't write, a development build, or when
// GALAXIA_DAEMON_AUTO_UPDATE=0. `galaxia-daemon update` checks and installs by hand.

const (
	updateEvery     = 6 * time.Hour
	updateRetryBase = 30 * time.Minute
	updateRetryMax  = 24 * time.Hour
	// A version that was rolled back is not tried again automatically for this long.
	rolledBackHold = 24 * time.Hour
	// The trial of a new version: it must reach the server within trialWindow (when the old one
	// was connected) and must not crash on start more than trialMaxStarts times.
	trialWindow    = 60 * time.Second
	trialMaxStarts = 3
	// A new version is kept once it has stayed connected this long (a crash right after
	// connecting, e.g. on the server's first probe, still counts as a failed start).
	trialSettle = 30 * time.Second
	// The watchdog (the previous binary, run outside the service) waits this much longer than
	// the trial before it puts the previous binary back itself.
	watchdogGrace = 45 * time.Second

	maxDaemonDownload    = 256 << 20
	maxChecksumsDownload = 256 << 10
	downloadTimeout      = 10 * time.Minute

	autoUpdateEnv = "GALAXIA_DAEMON_AUTO_UPDATE"
	// updateDelayEnv (a duration) sets when the first automatic check runs; smoke tests use it.
	updateDelayEnv = "GALAXIA_DAEMON_UPDATE_DELAY"

	// Pre-rename (TON-187) names of the two variables above. A v0.2.x service file sets these,
	// so they are still read (the new name wins) and still copied into a reinstalled service:
	// an opt-out made before the rename must keep working.
	legacyAutoUpdateEnv  = "TON618_DAEMON_AUTO_UPDATE"
	legacyUpdateDelayEnv = "TON618_DAEMON_UPDATE_DELAY"
)

// updateMode is how this daemon gets new versions (sent to the server as RegisterPayload.UpdateMode).
type updateMode string

const (
	modeAuto     updateMode = "auto"     // it updates itself
	modeDesktop  updateMode = "desktop"  // the desktop app ships and updates it
	modeOff      updateMode = "off"      // GALAXIA_DAEMON_AUTO_UPDATE=0
	modeManaged  updateMode = "managed"  // a package manager installed it, or its directory is read-only
	modeDev      updateMode = "dev"      // a development build
	modeTerminal updateMode = "terminal" // a foreground run: nothing would restart it on a new binary
)

// manualAllowed reports whether `galaxia-daemon update` may install in this mode.
func (m updateMode) manualAllowed() bool {
	return m == modeAuto || m == modeOff || m == modeTerminal
}

type modeInput struct {
	Binary    string // the daemon binary (as the service runs it)
	Version   string
	RunsAs    string // service | desktop | terminal
	Service   bool   // kept running by a service manager (restarts it on a new binary)
	ManagedBy string // savedConfig.ManagedBy
	Getenv    func(string) string
	Writable  func(dir string) error
}

// decideUpdateMode picks the mode and says why, and resolves the file to replace (symlinks
// followed, so a symlinked install updates its target).
func decideUpdateMode(in modeInput) (mode updateMode, reason, target string) {
	getenv := in.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	target = in.Binary
	if real, err := filepath.EvalSymlinks(in.Binary); err == nil {
		target = real
	}
	for _, name := range []string{autoUpdateEnv, legacyAutoUpdateEnv} {
		raw := getenv(name)
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if v := strings.ToLower(strings.TrimSpace(raw)); v == "0" || v == "false" || v == "off" || v == "no" {
			mode, reason = modeOff, name+"="+raw
		}
		break // the first name that is set decides (GALAXIA_ wins over the pre-rename name)
	}
	switch {
	case in.RunsAs == "desktop" || in.ManagedBy == "desktop" || desktopOwnedPath(target):
		return modeDesktop, "the desktop app updates it", target
	case !selfupdate.IsRelease(in.Version):
		return modeDev, "a development build (" + orDev(in.Version) + ")", target
	}
	if manager := packageManager(target); manager != "" {
		return modeManaged, "installed by " + manager + " (" + target + ")", target
	}
	writable := in.Writable
	if writable == nil {
		writable = dirWritable
	}
	if err := writable(filepath.Dir(target)); err != nil {
		return modeManaged, "can't write " + filepath.Dir(target), target
	}
	if mode == modeOff {
		return mode, reason, target
	}
	if !in.Service {
		return modeTerminal, "it runs in a terminal; `galaxia-daemon update` installs new versions", target
	}
	return modeAuto, "it updates itself every 6 hours", target
}

func orDev(v string) string {
	if strings.TrimSpace(v) == "" {
		return "dev"
	}
	return v
}

// desktopOwnedPath: the copy the desktop app keeps for its service (~/.galaxia/bin), or a
// binary inside an installed app (.app bundle, AppImage mount, the .deb's resources).
func desktopOwnedPath(p string) bool {
	s := filepath.ToSlash(p)
	l := strings.ToLower(s)
	return strings.Contains(s, "/.ton618/bin/") || strings.Contains(s, "/.galaxia/bin/") ||
		strings.Contains(s, ".app/Contents/") || strings.Contains(s, "/.mount_") ||
		strings.Contains(l, "/resources/bin/")
}

// packageManager names the package manager that owns p, if any.
func packageManager(p string) string {
	s := filepath.ToSlash(p)
	switch {
	case strings.Contains(s, "/Cellar/"), strings.Contains(s, "/Caskroom/"):
		return "Homebrew"
	case strings.HasPrefix(s, "/nix/"):
		return "Nix"
	case strings.HasPrefix(s, "/snap/"):
		return "snap"
	}
	for _, sys := range []string{"/usr/bin/", "/usr/sbin/", "/bin/", "/sbin/", "/usr/lib/", "/usr/libexec/"} {
		if strings.HasPrefix(s, sys) {
			return "the system package manager"
		}
	}
	return ""
}

func dirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".galaxia-daemon-write-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// ── persisted record ─────────────────────────────────────────────────────────

// updateRecord is <config>.update.json (~/.galaxia/daemon.update.json): the last check, the
// failure backoff, the version installed and its trial, and the last rollback.
type updateRecord struct {
	LastCheckAt string `json:"lastCheckAt,omitempty"`
	LastError   string `json:"lastError,omitempty"`
	Latest      string `json:"latest,omitempty"`
	Source      string `json:"source,omitempty"`
	// Failures in a row; the next automatic check waits updateRetryBase·2^(n-1), at most a day.
	Failures    int             `json:"failures,omitempty"`
	NextCheckAt string          `json:"nextCheckAt,omitempty"`
	Installed   *installRecord  `json:"installed,omitempty"`
	RolledBack  *rollbackRecord `json:"rolledBack,omitempty"`
}

// installRecord is a version this daemon put in place, until it proved itself (Confirmed).
type installRecord struct {
	Version     string `json:"version"`
	Previous    string `json:"previous"`
	Binary      string `json:"binary"`
	Backup      string `json:"backup"`
	SHA256      string `json:"sha256,omitempty"` // of the installed file: a watchdog leaves a binary someone else replaced alone
	InstalledAt string `json:"installedAt"`
	// ConnectedBefore: the old version was connected when it installed this one, so a new
	// version that can't connect is to blame.
	ConnectedBefore bool   `json:"connectedBefore,omitempty"`
	Starts          int    `json:"starts,omitempty"`
	Confirmed       bool   `json:"confirmed,omitempty"`
	ConfirmedAt     string `json:"confirmedAt,omitempty"`
}

type rollbackRecord struct {
	Version string `json:"version"` // the version that failed
	To      string `json:"to"`      // the version put back
	Reason  string `json:"reason"`
	At      string `json:"at"`
}

func updatePathFor(configPath string) string {
	return strings.TrimSuffix(configPath, ".json") + ".update.json"
}

func updateLockPathFor(configPath string) string {
	return strings.TrimSuffix(configPath, ".json") + ".update.lock"
}

type updateStore struct {
	mu   sync.Mutex
	path string
}

func (s *updateStore) load() updateRecord {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return updateRecord{}
	}
	var rec updateRecord
	_ = json.Unmarshal(raw, &rec)
	return rec
}

// change applies fn to the record and saves it. The service, its watchdog and `galaxia-daemon
// update` are separate processes, so the read-modify-write holds a file lock.
func (s *updateStore) change(fn func(*updateRecord)) updateRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = os.MkdirAll(filepath.Dir(s.path), 0o700)
	var lock *instanceLock
	for i := 0; i < 100; i++ { // up to ~2 s; then go ahead rather than lose the write
		l, ok, err := tryLock(s.path + ".lock")
		if err != nil || ok {
			lock = l
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer lock.release()
	rec := s.load()
	fn(&rec)
	if raw, err := json.MarshalIndent(rec, "", "  "); err == nil {
		if f, err := os.CreateTemp(filepath.Dir(s.path), "."+filepath.Base(s.path)+".*"); err == nil {
			_, werr := f.Write(append(raw, '\n'))
			if cerr := f.Close(); werr == nil && cerr == nil {
				_ = os.Rename(f.Name(), s.path)
			} else {
				_ = os.Remove(f.Name())
			}
		}
	}
	return rec
}

// ── release source ───────────────────────────────────────────────────────────

// releaseSource answers which daemon build is the latest for this OS and CPU.
type releaseSource interface {
	latest(ctx context.Context, goos, goarch string) (selfupdate.Release, error)
	// allowed reports whether a download URL belongs to this source.
	allowed(rawURL string) bool
}

// serverReleases asks the paired server (GET /api/daemon/release), which answers with its own
// builds (GALAXIA_DOWNLOADS_DIR/daemon) or its GitHub release. A server from before TON-198 has
// no such endpoint (404, or 401 where unknown paths need a sign-in): the daemon then asks GitHub
// itself, like install.sh does.
type serverReleases struct {
	server string // http(s)://host:port
	http   *http.Client
	github selfupdate.GitHub
	ua     string
}

func newReleaseSource(server string) serverReleases {
	return serverReleases{
		server: strings.TrimRight(strings.TrimSpace(server), "/"),
		http:   &http.Client{Timeout: 20 * time.Second},
		github: selfupdate.GitHub{
			Repo:      os.Getenv("GALAXIA_RELEASE_REPO"),
			APIBase:   os.Getenv("GALAXIA_RELEASE_API_BASE_URL"),
			UserAgent: "galaxia-daemon/" + version,
			Token:     os.Getenv("GALAXIA_GITHUB_TOKEN"),
		},
		ua: "galaxia-daemon/" + version,
	}
}

func (s serverReleases) latest(ctx context.Context, goos, goarch string) (selfupdate.Release, error) {
	if s.server == "" {
		return s.fromGitHub(ctx, goos, goarch)
	}
	q := url.Values{"os": {goos}, "arch": {goarch}, "current": {version}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.server+"/api/daemon/release?"+q.Encode(), nil)
	if err != nil {
		return selfupdate.Release{}, err
	}
	req.Header.Set("User-Agent", s.ua)
	resp, err := s.http.Do(req)
	if err != nil {
		return selfupdate.Release{}, fmt.Errorf("ask %s for the latest version: %w", s.server, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden, http.StatusMethodNotAllowed,
		http.StatusBadGateway, http.StatusServiceUnavailable:
		return s.fromGitHub(ctx, goos, goarch)
	}
	if resp.StatusCode != http.StatusOK {
		return selfupdate.Release{}, fmt.Errorf("ask %s for the latest version: HTTP %d", s.server, resp.StatusCode)
	}
	var rel selfupdate.Release
	if err := json.Unmarshal(body, &rel); err != nil {
		return selfupdate.Release{}, fmt.Errorf("ask %s for the latest version: %w", s.server, err)
	}
	if rel.Source == "server" {
		// The server built these URLs from the request; behind a proxy that rewrites Host they
		// can name another origin. Its own builds are always on the paired server's address.
		rel.URL, rel.ChecksumsURL = s.onServer(rel.URL), s.onServer(rel.ChecksumsURL)
	}
	return rel, nil
}

// onServer moves a /downloads/… URL onto the paired server's scheme and host.
func (s serverReleases) onServer(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || s.server == "" || !strings.Contains(u.Path, "/downloads/") {
		return raw
	}
	path := u.Path[strings.Index(u.Path, "/downloads/"):]
	return strings.TrimRight(s.server, "/") + path
}

func (s serverReleases) fromGitHub(ctx context.Context, goos, goarch string) (selfupdate.Release, error) {
	rel, err := s.github.LatestRelease(ctx)
	if err != nil {
		return selfupdate.Release{}, err
	}
	return rel.For(goos, goarch), nil
}

// allowed: the paired server's own origin, or a GitHub release download.
func (s serverReleases) allowed(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" && strings.EqualFold(u.Host, "github.com") && strings.Contains(u.Path, "/releases/download/") {
		return true
	}
	srv, err := url.Parse(s.server)
	return err == nil && srv.Host != "" && u.Scheme == srv.Scheme && strings.EqualFold(u.Host, srv.Host)
}

// ── updater ──────────────────────────────────────────────────────────────────

// updateStatus is what the daemon reports to the server (node.event "update.status") and shows
// in `status`.
type updateStatus struct {
	// State: checking | downloading | up_to_date | available | installed | updated | failed |
	// rolled_back | disabled.
	State   string `json:"state"`
	Mode    string `json:"mode"`
	Current string `json:"current"`
	Latest  string `json:"latest,omitempty"`
	// Version is the one being installed, installed, updated to, or rolled back from.
	Version string `json:"version,omitempty"`
	Message string `json:"message,omitempty"`
	At      string `json:"at"`
}

func (s updateStatus) eventData() map[string]any {
	data := map[string]any{"state": s.State, "mode": s.Mode, "current": s.Current, "at": s.At}
	for k, v := range map[string]string{"latest": s.Latest, "version": s.Version, "message": s.Message} {
		if v != "" {
			data[k] = v
		}
	}
	return data
}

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
	u := &updater{
		mode:        c.Mode,
		reason:      c.Reason,
		binary:      c.Binary,
		current:     version,
		goos:        runtime.GOOS,
		goarch:      runtime.GOARCH,
		source:      newReleaseSource(c.Server),
		store:       &updateStore{path: updatePathFor(c.ConfigPath)},
		lock:        updateLockPathFor(c.ConfigPath),
		http:        &http.Client{},
		now:         time.Now,
		logf:        c.Logf,
		runVersion:  runVersionOutput,
		report:      c.Report,
		connected:   c.Connected,
		serverUp:    serverAnswers(c.Server),
		kick:        make(chan bool, 1),
		connectedCh: make(chan struct{}),
	}
	delay := strings.TrimSpace(os.Getenv(updateDelayEnv))
	if delay == "" {
		delay = strings.TrimSpace(os.Getenv(legacyUpdateDelayEnv))
	}
	if d, err := time.ParseDuration(delay); err == nil && d > 0 {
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
		client := &http.Client{Timeout: 5 * time.Second}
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

// errUpdateBusy: another process (the service, or `galaxia-daemon update`) is installing.
var errUpdateBusy = errors.New("another update is being installed right now")

// install downloads rel, verifies it and swaps it in. The running binary stays untouched until
// every check passed; the old one is kept as <binary>.bak.
func (u *updater) install(ctx context.Context, rel selfupdate.Release) error {
	lock, ok, err := tryLock(u.lock)
	if err != nil {
		return fmt.Errorf("lock %s: %w", u.lock, err)
	}
	if !ok {
		return errUpdateBusy
	}
	defer lock.release()

	if !u.source.allowed(rel.URL) || !u.source.allowed(rel.ChecksumsURL) {
		return fmt.Errorf("refusing to download from %s (not this server or a GitHub release)", rel.URL)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	u.logf("self-update: downloading checksums %s", rel.ChecksumsURL)
	sums, err := u.fetchText(ctx, rel.ChecksumsURL, maxChecksumsDownload)
	if err != nil {
		return fmt.Errorf("download checksums: %w", err)
	}
	want, listed := selfupdate.ParseChecksums(sums)[rel.AssetName]
	if !listed {
		return fmt.Errorf("the checksums file does not list %s", rel.AssetName)
	}
	if extra := strings.ToLower(strings.TrimSpace(rel.SHA256)); extra != "" && extra != want {
		return fmt.Errorf("checksum mismatch: %s is %s in the checksums file but %s in the release", rel.AssetName, want, extra)
	}

	dir := filepath.Dir(u.binary)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(u.binary)+".update-*")
	if err != nil {
		return fmt.Errorf("can't write next to %s: %w", u.binary, err)
	}
	tmpPath := tmp.Name()
	swapped := false
	defer func() {
		if !swapped {
			_ = os.Remove(tmpPath)
		}
	}()
	u.logf("self-update: downloading %s (%s) to %s", rel.AssetName, selfupdate.Display(rel.Version), tmpPath)
	got, n, err := u.download(ctx, rel.URL, tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download %s: %w", rel.AssetName, err)
	}
	if got != want {
		u.logf("self-update: checksum mismatch for %s: got %s, want %s; not installing", rel.AssetName, got, want)
		return fmt.Errorf("checksum mismatch for %s (got %s, want %s)", rel.AssetName, got, want)
	}
	u.logf("self-update: sha256 of %s matches (%d bytes)", rel.AssetName, n)
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return err
	}
	out, err := u.runVersion(tmpPath)
	if err != nil {
		return fmt.Errorf("the downloaded binary does not run: %w", err)
	}
	if !selfupdate.Same(lastLine(out), rel.Version) {
		return fmt.Errorf("the downloaded binary says %q, expected %s", lastLine(out), rel.Version)
	}
	u.logf("self-update: the new binary runs (%s)", lastLine(out))

	backup := u.binary + ".bak"
	if err := keepBackup(u.binary, backup); err != nil {
		return fmt.Errorf("keep the current binary as %s: %w", backup, err)
	}
	if err := os.Rename(tmpPath, u.binary); err != nil {
		return fmt.Errorf("replace %s: %w", u.binary, err)
	}
	swapped = true
	u.store.change(func(r *updateRecord) {
		r.Installed = &installRecord{
			Version: rel.Version, Previous: u.current, Binary: u.binary, Backup: backup, SHA256: got,
			InstalledAt: u.stamp(), ConnectedBefore: u.connected(),
		}
	})
	u.logf("self-update: installed %s at %s (previous %s kept as %s)", selfupdate.Display(rel.Version), u.binary, selfupdate.Display(u.current), backup)
	return nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}

func (u *updater) get(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "galaxia-daemon/"+u.current)
	resp, err := u.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func (u *updater) fetchText(ctx context.Context, rawURL string, max int64) (string, error) {
	resp, err := u.get(ctx, rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > max {
		return "", fmt.Errorf("larger than %d bytes", max)
	}
	return string(raw), nil
}

func (u *updater) download(ctx context.Context, rawURL string, dst io.Writer) (sum string, n int64, err error) {
	resp, err := u.get(ctx, rawURL)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	h := sha256.New()
	n, err = io.Copy(io.MultiWriter(dst, h), io.LimitReader(resp.Body, maxDaemonDownload+1))
	if err != nil {
		return "", n, err
	}
	if n > maxDaemonDownload {
		return "", n, fmt.Errorf("larger than %d bytes", maxDaemonDownload)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// keepBackup makes backup a copy of bin (a hard link when possible), replacing an older one.
func keepBackup(bin, backup string) error {
	tmp := backup + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Link(bin, tmp); err != nil {
		if err := copyFile(bin, tmp); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return os.Rename(tmp, backup)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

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
	rec := u.store.load()
	in := rec.Installed
	if label == "" || in == nil || in.Confirmed || selfupdate.Same(in.Version, u.current) || !selfupdate.Same(in.Previous, u.current) {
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

func fileMatches(path, sum string) bool {
	got, err := fileSHA256(path)
	return err == nil && got == sum
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// manualRollback is `galaxia-daemon update --rollback`: put <binary>.bak back.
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
