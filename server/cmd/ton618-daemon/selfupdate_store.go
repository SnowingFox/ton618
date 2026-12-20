package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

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
// TON618_DAEMON_AUTO_UPDATE=0. `ton618-daemon update` checks and installs by hand.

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

	autoUpdateEnv = "TON618_DAEMON_AUTO_UPDATE"
	// updateDelayEnv (a duration) sets when the first automatic check runs; smoke tests use it.
	updateDelayEnv = "TON618_DAEMON_UPDATE_DELAY"
)

// updateMode is how this daemon gets new versions (sent to the server as RegisterPayload.UpdateMode).
type updateMode string

const (
	modeAuto     updateMode = "auto"     // it updates itself
	modeDesktop  updateMode = "desktop"  // the desktop app ships and updates it
	modeOff      updateMode = "off"      // TON618_DAEMON_AUTO_UPDATE=0
	modeManaged  updateMode = "managed"  // a package manager installed it, or its directory is read-only
	modeDev      updateMode = "dev"      // a development build
	modeTerminal updateMode = "terminal" // a foreground run: nothing would restart it on a new binary
)

// manualAllowed reports whether `ton618-daemon update` may install in this mode.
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
	if v := strings.ToLower(strings.TrimSpace(getenv(autoUpdateEnv))); v == "0" || v == "false" || v == "off" || v == "no" {
		mode, reason = modeOff, autoUpdateEnv+"="+getenv(autoUpdateEnv)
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
		return modeTerminal, "it runs in a terminal; `ton618-daemon update` installs new versions", target
	}
	return modeAuto, "it updates itself every 6 hours", target
}

func orDev(v string) string {
	if strings.TrimSpace(v) == "" {
		return "dev"
	}
	return v
}

// desktopOwnedPath: the copy the desktop app keeps for its service (~/.ton618/bin), or a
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
	f, err := os.CreateTemp(dir, ".ton618-daemon-write-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// ── persisted record ─────────────────────────────────────────────────────────

// updateRecord is <config>.update.json (~/.ton618/daemon.update.json): the last check, the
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

// change applies fn to the record and saves it. The service, its watchdog and `ton618-daemon
// update` are separate processes, so the read-modify-write holds a file lock.
func (s *updateStore) change(fn func(*updateRecord)) updateRecord {
	rec, _ := s.changeErr(fn)
	return rec
}

func (s *updateStore) changeErr(fn func(*updateRecord)) (updateRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return updateRecord{}, err
	}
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
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return rec, err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), "."+filepath.Base(s.path)+".*")
	if err != nil {
		return rec, err
	}
	_, werr := f.Write(append(raw, '\n'))
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(f.Name())
		if werr != nil {
			return rec, werr
		}
		return rec, cerr
	}
	if err := os.Rename(f.Name(), s.path); err != nil {
		_ = os.Remove(f.Name())
		return rec, err
	}
	return rec, nil
}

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
