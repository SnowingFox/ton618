package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// TON-143: a paired computer stays online. `pair` installs a per-user service and returns:
// a LaunchAgent on macOS (RunAtLoad + KeepAlive) and a systemd unit on Linux (a user unit with
// Restart=always and lingering when allowed, or a system unit when run as root). The service
// runs `galaxia-daemon run --config <file> --service <label>`.

// defaultServiceLabel is the launchd label of the daemon (and the systemd unit's base name).
const defaultServiceLabel = "ai.galaxia.daemon"

// Pre-rename (TON-187) service names: an install from before the rename is still reported by
// `status` (the desktop adopts either) and is removed by `install` / `start` before the new
// unit is written.
const (
	legacyServiceLabel = "ai.ton618.daemon"
	legacySystemdUnit  = "ton618-daemon.service"
)

// serviceLabel is the label to manage: --label, else $GALAXIA_SERVICE_LABEL (tests and smoke
// runs use their own), else the default.
func serviceLabel(flagValue string) string {
	if v := strings.TrimSpace(flagValue); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("GALAXIA_SERVICE_LABEL")); v != "" {
		return v
	}
	return defaultServiceLabel
}

var labelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func validLabel(label string) error {
	if !labelRE.MatchString(label) {
		return fmt.Errorf("invalid service label %q (letters, digits, dot, dash, underscore)", label)
	}
	return nil
}

// serviceSpec is what a service runs. Two installs with equal specs write identical files.
type serviceSpec struct {
	Label      string
	Binary     string // absolute path of galaxia-daemon
	ConfigPath string // the saved pairing
	LogPath    string
	Home       string
	Env        map[string]string // PATH, locale and proxy settings captured at install
}

func (s serviceSpec) args() []string {
	return []string{s.Binary, "run", "--config", s.ConfigPath, "--service", s.Label}
}

// serviceStatus is what the service manager reports.
type serviceStatus struct {
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"` // starts at login / boot; false after `stop`
	Running   bool   `json:"running"`
	PID       int    `json:"pid,omitempty"`
	LastExit  string `json:"lastExit,omitempty"`
}

var errServiceNotInstalled = errors.New("the background service is not installed")

// serviceManager installs and controls the daemon's service on this OS. Every method is
// idempotent.
type serviceManager interface {
	Kind() string     // launchd | systemd
	Describe() string // "LaunchAgent ai.galaxia.daemon", "systemd user unit galaxia-daemon.service"
	UnitPath() string
	// Install writes the service file and (re)loads it so it runs now and at login. It changes
	// nothing and returns false when the same file is already installed and running.
	Install(spec serviceSpec) (changed bool, err error)
	Start() error // enable and run; errServiceNotInstalled when there is no service file
	Stop() error  // stop and keep it stopped across logins until Start
	Restart() error
	Uninstall() error
	Status() (serviceStatus, error)
	// LegacyStatus reports the pre-rename (TON-187) unit for the default label when it is
	// still installed: the ai.ton618.daemon LaunchAgent or the ton618-daemon.service user unit.
	LegacyStatus() (serviceStatus, bool)
	// LegacyUnitPath is where that pre-rename unit lives.
	LegacyUnitPath() string
	// RemoveLegacy stops and removes the pre-rename unit (no-op when absent, or for a custom
	// label). Reports whether there was one to remove.
	RemoveLegacy() (bool, error)
	// Notes are extra lines for the person after Install (e.g. lingering on Linux).
	Notes() []string
}

// runner runs a command and returns its combined output.
type runner func(name string, args ...string) (string, error)

func execRunner(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text != "" {
			return text, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, text)
		}
		return text, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return text, nil
}

// newServiceManager returns the manager for this OS, or an error saying why there is none
// (the caller then runs in the foreground).
func newServiceManager(label string) (serviceManager, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("no home directory: %w", err)
	}
	switch runtime.GOOS {
	case "darwin":
		if os.Geteuid() == 0 {
			return nil, errors.New("run it as yourself, not with sudo: the service is a LaunchAgent of your user")
		}
		m := &launchdManager{
			label:     label,
			agentsDir: filepath.Join(home, "Library", "LaunchAgents"),
			uid:       os.Getuid(),
			run:       execRunner,
			sleep:     time.Sleep,
		}
		m.domain = m.pickDomain()
		return m, nil
	case "linux":
		if _, err := exec.LookPath("systemctl"); err != nil {
			return nil, errors.New("systemd is not available here (no systemctl)")
		}
		system := os.Geteuid() == 0
		m := &systemdManager{label: label, system: system, run: execRunner}
		if system {
			m.unitDir = "/etc/systemd/system"
		} else {
			cfg := os.Getenv("XDG_CONFIG_HOME")
			if cfg == "" {
				cfg = filepath.Join(home, ".config")
			}
			m.unitDir = filepath.Join(cfg, "systemd", "user")
			if u, err := user.Current(); err == nil {
				m.user = u.Username
			}
			if m.user == "" {
				m.user = os.Getenv("USER")
			}
		}
		if _, err := m.ctl("show-environment"); err != nil && !system {
			return nil, fmt.Errorf("systemd user services are not available in this session (%v); log in directly instead of via su/sudo", firstLine(err.Error()))
		}
		m.appendLogs = systemdVersion(m.run) >= 240
		return m, nil
	default:
		return nil, fmt.Errorf("background services are not supported on %s", runtime.GOOS)
	}
}

// logPathFor is where the service writes its output: ~/Library/Logs/galaxia on macOS,
// $XDG_STATE_HOME/galaxia (~/.local/state/galaxia) on Linux, /var/log/galaxia for root.
func logPathFor(goos, home, label string, root bool) string {
	name := "daemon.log"
	if label != defaultServiceLabel {
		name = label + ".log"
	}
	switch {
	case goos == "darwin":
		return filepath.Join(home, "Library", "Logs", "galaxia", name)
	case root:
		return filepath.Join("/var/log/galaxia", name)
	default:
		state := os.Getenv("XDG_STATE_HOME")
		if state == "" {
			state = filepath.Join(home, ".local", "state")
		}
		return filepath.Join(state, "galaxia", name)
	}
}

func defaultLogPath(label string) string {
	home, _ := os.UserHomeDir()
	return logPathFor(runtime.GOOS, home, label, runtime.GOOS == "linux" && os.Geteuid() == 0)
}

// captureEnv is the environment the service gets: the PATH of the shell that installed it
// (agents need claude, codex, git, gh, ssh, docker...) plus the usual tool directories, and
// locale and proxy settings, and GALAXIA_DAEMON_AUTO_UPDATE (TON-198). Nothing else from the
// shell is copied, so no secrets end up in the service file.
func captureEnv(getenv func(string) string, home string) map[string]string {
	env := map[string]string{}
	dirs := strings.Split(getenv("PATH"), string(os.PathListSeparator))
	dirs = append(dirs,
		filepath.Join(home, ".local", "bin"), filepath.Join(home, ".bun", "bin"),
		"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
	seen := map[string]bool{}
	var path []string
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" || seen[d] || !filepath.IsAbs(d) {
			continue
		}
		seen[d] = true
		path = append(path, d)
	}
	env["PATH"] = strings.Join(path, string(os.PathListSeparator))
	for _, k := range []string{"LANG", "LC_ALL", "LC_CTYPE",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
		"http_proxy", "https_proxy", "no_proxy", "all_proxy",
		autoUpdateEnv, updateDelayEnv, legacyAutoUpdateEnv, legacyUpdateDelayEnv} {
		if v := getenv(k); v != "" {
			env[k] = v
		}
	}
	return env
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// writeFileAtomic writes data to path through a temp file and rename.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// ── launchd (macOS) ──────────────────────────────────────────────────────────

type launchdManager struct {
	label     string
	agentsDir string
	uid       int
	domain    string // gui/<uid>, or user/<uid> without a GUI login (ssh)
	run       runner
	sleep     func(time.Duration)
}

func (m *launchdManager) Kind() string     { return "launchd" }
func (m *launchdManager) Describe() string { return "LaunchAgent " + m.label }
func (m *launchdManager) UnitPath() string { return filepath.Join(m.agentsDir, m.label+".plist") }
func (m *launchdManager) target() string   { return m.domain + "/" + m.label }
func (m *launchdManager) Notes() []string  { return nil }

func (m *launchdManager) pickDomain() string {
	gui := fmt.Sprintf("gui/%d", m.uid)
	if _, err := m.run("launchctl", "print", gui); err == nil {
		return gui
	}
	return fmt.Sprintf("user/%d", m.uid)
}

// launchdPlist renders the LaunchAgent: run at load (login), restart whenever it exits, output
// appended to LogPath.
func launchdPlist(s serviceSpec) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Installed by galaxia-daemon. Manage it with: galaxia-daemon status | stop | start | uninstall -->
<plist version="1.0">
<dict>
`)
	kv := func(k, v string) {
		fmt.Fprintf(&b, "\t<key>%s</key>\n\t<string>%s</string>\n", k, xmlEscape(v))
	}
	kv("Label", s.Label)
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, a := range s.args() {
		fmt.Fprintf(&b, "\t\t<string>%s</string>\n", xmlEscape(a))
	}
	b.WriteString("\t</array>\n")
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n\t<true/>\n")
	b.WriteString("\t<key>ThrottleInterval</key>\n\t<integer>10</integer>\n")
	b.WriteString("\t<key>ProcessType</key>\n\t<string>Standard</string>\n")
	if s.Home != "" {
		kv("WorkingDirectory", s.Home)
	}
	kv("StandardOutPath", s.LogPath)
	kv("StandardErrorPath", s.LogPath)
	if len(s.Env) > 0 {
		b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
		for _, k := range sortedKeys(s.Env) {
			fmt.Fprintf(&b, "\t\t<key>%s</key>\n\t\t<string>%s</string>\n", xmlEscape(k), xmlEscape(s.Env[k]))
		}
		b.WriteString("\t</dict>\n")
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

func (m *launchdManager) loaded() (string, bool) {
	out, err := m.run("launchctl", "print", m.target())
	return out, err == nil
}

var (
	launchdStateRE = regexp.MustCompile(`(?m)^\s*state = (\S+)`)
	launchdPIDRE   = regexp.MustCompile(`(?m)^\s*pid = (\d+)`)
	launchdExitRE  = regexp.MustCompile(`(?m)^\s*last exit (?:code|reason) = (.+)$`)
)

func (m *launchdManager) disabled() bool {
	out, err := m.run("launchctl", "print-disabled", m.domain)
	if err != nil {
		return false
	}
	re := regexp.MustCompile(`"` + regexp.QuoteMeta(m.label) + `"\s*=>\s*(disabled|true)`)
	return re.MatchString(out)
}

func (m *launchdManager) Status() (serviceStatus, error) {
	var st serviceStatus
	if _, err := os.Stat(m.UnitPath()); err == nil {
		st.Installed = true
	}
	st.Enabled = st.Installed && !m.disabled()
	out, ok := m.loaded()
	if !ok {
		return st, nil
	}
	if mm := launchdStateRE.FindStringSubmatch(out); mm != nil {
		st.Running = mm[1] == "running"
	}
	if mm := launchdPIDRE.FindStringSubmatch(out); mm != nil {
		st.PID, _ = strconv.Atoi(mm[1])
		st.Running = st.Running || st.PID > 0
	}
	if mm := launchdExitRE.FindStringSubmatch(out); mm != nil {
		st.LastExit = strings.TrimSpace(mm[1])
	}
	return st, nil
}

func (m *launchdManager) Install(spec serviceSpec) (bool, error) {
	content := launchdPlist(spec)
	if existing, err := os.ReadFile(m.UnitPath()); err == nil && string(existing) == content {
		if st, err := m.Status(); err == nil && st.Running && st.Enabled {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(spec.LogPath), 0o700); err != nil {
		return false, fmt.Errorf("create log directory: %w", err)
	}
	if err := writeFileAtomic(m.UnitPath(), []byte(content), 0o644); err != nil {
		return false, fmt.Errorf("write %s: %w", m.UnitPath(), err)
	}
	if err := m.bootout(); err != nil {
		return false, err
	}
	if _, err := m.run("launchctl", "enable", m.target()); err != nil {
		return false, err
	}
	return true, m.bootstrap()
}

func (m *launchdManager) bootout() error {
	if _, ok := m.loaded(); !ok {
		return nil
	}
	_, err := m.run("launchctl", "bootout", m.target())
	for i := 0; i < 50; i++ {
		if _, ok := m.loaded(); !ok {
			return nil
		}
		m.sleep(200 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("launchctl bootout %s: still loaded", m.target())
}

func (m *launchdManager) bootstrap() error {
	var err error
	for i := 0; i < 3; i++ {
		if _, err = m.run("launchctl", "bootstrap", m.domain, m.UnitPath()); err == nil {
			return nil
		}
		if _, ok := m.loaded(); ok {
			return nil
		}
		m.sleep(500 * time.Millisecond)
	}
	return err
}

func (m *launchdManager) Start() error {
	if _, err := os.Stat(m.UnitPath()); err != nil {
		return errServiceNotInstalled
	}
	if _, err := m.run("launchctl", "enable", m.target()); err != nil {
		return err
	}
	if _, ok := m.loaded(); ok {
		_, err := m.run("launchctl", "kickstart", m.target())
		return err
	}
	return m.bootstrap()
}

func (m *launchdManager) Stop() error {
	if _, err := os.Stat(m.UnitPath()); err != nil {
		return errServiceNotInstalled
	}
	// disable keeps it from loading again at the next login until Start enables it.
	if _, err := m.run("launchctl", "disable", m.target()); err != nil {
		return err
	}
	return m.bootout()
}

func (m *launchdManager) Restart() error {
	if _, err := os.Stat(m.UnitPath()); err != nil {
		return errServiceNotInstalled
	}
	if _, ok := m.loaded(); ok {
		if _, err := m.run("launchctl", "enable", m.target()); err != nil {
			return err
		}
		_, err := m.run("launchctl", "kickstart", "-k", m.target())
		return err
	}
	return m.Start()
}

func (m *launchdManager) Uninstall() error {
	if err := m.bootout(); err != nil {
		return err
	}
	// Clear a `stop` override so a later install starts normally.
	_, _ = m.run("launchctl", "enable", m.target())
	if err := os.Remove(m.UnitPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ── pre-rename (TON-187) LaunchAgent ────────────────────────────────────────

func (m *launchdManager) LegacyUnitPath() string {
	return filepath.Join(m.agentsDir, legacyServiceLabel+".plist")
}

func (m *launchdManager) legacyTarget() string { return m.domain + "/" + legacyServiceLabel }

func (m *launchdManager) legacyLoaded() (string, bool) {
	if m.label != defaultServiceLabel {
		return "", false
	}
	out, err := m.run("launchctl", "print", m.legacyTarget())
	return out, err == nil
}

func (m *launchdManager) LegacyStatus() (serviceStatus, bool) {
	if m.label != defaultServiceLabel {
		return serviceStatus{}, false
	}
	var st serviceStatus
	if _, err := os.Stat(m.LegacyUnitPath()); err == nil {
		st.Installed = true
	}
	out, ok := m.legacyLoaded()
	if ok {
		st.Installed = true
	}
	if !st.Installed {
		return serviceStatus{}, false
	}
	st.Enabled = !m.legacyDisabled()
	if ok {
		if mm := launchdStateRE.FindStringSubmatch(out); mm != nil {
			st.Running = mm[1] == "running"
		}
		if mm := launchdPIDRE.FindStringSubmatch(out); mm != nil {
			st.PID, _ = strconv.Atoi(mm[1])
			st.Running = st.Running || st.PID > 0
		}
		if mm := launchdExitRE.FindStringSubmatch(out); mm != nil {
			st.LastExit = strings.TrimSpace(mm[1])
		}
	}
	return st, true
}

func (m *launchdManager) legacyDisabled() bool {
	out, err := m.run("launchctl", "print-disabled", m.domain)
	if err != nil {
		return false
	}
	re := regexp.MustCompile(`"` + regexp.QuoteMeta(legacyServiceLabel) + `"\s*=>\s*(disabled|true)`)
	return re.MatchString(out)
}

func (m *launchdManager) RemoveLegacy() (bool, error) {
	if m.label != defaultServiceLabel {
		return false, nil
	}
	path := m.LegacyUnitPath()
	_, statErr := os.Stat(path)
	_, loaded := m.legacyLoaded()
	if statErr != nil && !loaded {
		return false, nil
	}
	if loaded {
		_, _ = m.run("launchctl", "bootout", m.legacyTarget())
		for i := 0; i < 50; i++ {
			if _, ok := m.legacyLoaded(); !ok {
				break
			}
			m.sleep(200 * time.Millisecond)
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	// Clear a `stop` override left on the old label.
	_, _ = m.run("launchctl", "enable", m.legacyTarget())
	return true, nil
}

// ── systemd (Linux) ──────────────────────────────────────────────────────────

type systemdManager struct {
	label      string
	unitDir    string
	system     bool   // root: a system unit, no lingering needed
	user       string // for loginctl enable-linger
	appendLogs bool   // systemd >= 240 supports StandardOutput=append:
	run        runner
	notes      []string
}

func systemdUnitName(label string) string {
	if label == defaultServiceLabel {
		return "galaxia-daemon.service"
	}
	return label + ".service"
}

func (m *systemdManager) Kind() string { return "systemd" }
func (m *systemdManager) Describe() string {
	if m.system {
		return "systemd unit " + systemdUnitName(m.label)
	}
	return "systemd user unit " + systemdUnitName(m.label)
}
func (m *systemdManager) UnitPath() string { return filepath.Join(m.unitDir, systemdUnitName(m.label)) }

// LegacyUnitPath is the pre-rename (TON-187) unit: ton618-daemon.service.
func (m *systemdManager) LegacyUnitPath() string { return filepath.Join(m.unitDir, legacySystemdUnit) }

func (m *systemdManager) LegacyStatus() (serviceStatus, bool) {
	if m.label != defaultServiceLabel {
		return serviceStatus{}, false
	}
	var st serviceStatus
	if _, err := os.Stat(m.LegacyUnitPath()); err == nil {
		st.Installed = true
	}
	out, err := m.ctl("show", legacySystemdUnit, "--property=LoadState,ActiveState,SubState,MainPID,UnitFileState,ExecMainStatus")
	if err != nil {
		return st, st.Installed
	}
	p := parseSystemdShow(out)
	if p["LoadState"] == "not-found" && !st.Installed {
		return serviceStatus{}, false
	}
	st.Installed = true
	st.Enabled = p["UnitFileState"] == "enabled"
	st.Running = p["ActiveState"] == "active" || p["ActiveState"] == "activating" || p["ActiveState"] == "reloading"
	st.PID, _ = strconv.Atoi(p["MainPID"])
	if v := p["ExecMainStatus"]; v != "" && v != "0" {
		st.LastExit = v
	}
	return st, true
}

func (m *systemdManager) RemoveLegacy() (bool, error) {
	if m.label != defaultServiceLabel {
		return false, nil
	}
	if _, err := os.Stat(m.LegacyUnitPath()); err != nil {
		return false, nil
	}
	_, _ = m.ctl("disable", "--now", legacySystemdUnit)
	if err := os.Remove(m.LegacyUnitPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	_, _ = m.ctl("daemon-reload")
	_, _ = m.ctl("reset-failed", legacySystemdUnit)
	return true, nil
}
func (m *systemdManager) Notes() []string { return m.notes }

func (m *systemdManager) ctl(args ...string) (string, error) {
	if !m.system {
		args = append([]string{"--user"}, args...)
	}
	return m.run("systemctl", args...)
}

var systemdVersionRE = regexp.MustCompile(`systemd (\d+)`)

func systemdVersion(run runner) int {
	out, err := run("systemctl", "--version")
	if err != nil {
		return 0
	}
	if mm := systemdVersionRE.FindStringSubmatch(out); mm != nil {
		v, _ := strconv.Atoi(mm[1])
		return v
	}
	return 0
}

// systemdQuote quotes one ExecStart/Environment word: double quotes, C escapes, and the
// specifier (%) and variable ($) characters doubled.
func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$", "\n", `\n`)
	return `"` + r.Replace(s) + `"`
}

// systemdUnit renders the unit: restart always (never give up), started at login or boot,
// output appended to LogPath when systemd supports it (journal otherwise).
func systemdUnit(s serviceSpec, appendLogs, system bool) string {
	var b strings.Builder
	b.WriteString("# Installed by galaxia-daemon. Manage it with: galaxia-daemon status | stop | start | uninstall\n")
	b.WriteString("[Unit]\nDescription=Galaxia daemon (keeps this computer connected to Galaxia)\n")
	b.WriteString("StartLimitIntervalSec=0\n\n")
	b.WriteString("[Service]\nType=simple\n")
	words := make([]string, 0, len(s.args()))
	for _, a := range s.args() {
		words = append(words, systemdQuote(a))
	}
	b.WriteString("ExecStart=" + strings.Join(words, " ") + "\n")
	b.WriteString("Restart=always\nRestartSec=5\n")
	for _, k := range sortedKeys(s.Env) {
		b.WriteString("Environment=" + systemdQuote(k+"="+s.Env[k]) + "\n")
	}
	if s.Home != "" {
		b.WriteString("WorkingDirectory=-" + s.Home + "\n")
	}
	if appendLogs {
		b.WriteString("StandardOutput=append:" + s.LogPath + "\n")
		b.WriteString("StandardError=append:" + s.LogPath + "\n")
	}
	b.WriteString("\n[Install]\n")
	if system {
		b.WriteString("WantedBy=multi-user.target\n")
	} else {
		b.WriteString("WantedBy=default.target\n")
	}
	return b.String()
}

func parseSystemdShow(out string) map[string]string {
	props := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[k] = v
		}
	}
	return props
}

func (m *systemdManager) Status() (serviceStatus, error) {
	var st serviceStatus
	if _, err := os.Stat(m.UnitPath()); err == nil {
		st.Installed = true
	}
	out, err := m.ctl("show", systemdUnitName(m.label),
		"--property=LoadState,ActiveState,SubState,MainPID,UnitFileState,ExecMainStatus")
	if err != nil {
		return st, nil
	}
	p := parseSystemdShow(out)
	st.Enabled = st.Installed && p["UnitFileState"] == "enabled"
	st.Running = p["ActiveState"] == "active" || p["ActiveState"] == "activating" || p["ActiveState"] == "reloading"
	st.PID, _ = strconv.Atoi(p["MainPID"])
	if v := p["ExecMainStatus"]; v != "" && v != "0" {
		st.LastExit = v
	}
	return st, nil
}

func (m *systemdManager) Install(spec serviceSpec) (bool, error) {
	content := systemdUnit(spec, m.appendLogs, m.system)
	if existing, err := os.ReadFile(m.UnitPath()); err == nil && string(existing) == content {
		if st, err := m.Status(); err == nil && st.Running && st.Enabled {
			m.linger()
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(spec.LogPath), 0o700); err != nil {
		return false, fmt.Errorf("create log directory: %w", err)
	}
	if err := writeFileAtomic(m.UnitPath(), []byte(content), 0o644); err != nil {
		return false, fmt.Errorf("write %s: %w", m.UnitPath(), err)
	}
	unit := systemdUnitName(m.label)
	for _, args := range [][]string{{"daemon-reload"}, {"enable", unit}, {"restart", unit}} {
		if _, err := m.ctl(args...); err != nil {
			return false, err
		}
	}
	m.linger()
	return true, nil
}

// linger keeps a user unit running after logout and starts it at boot. It is attempted once;
// when not allowed, a note says how an admin can turn it on.
func (m *systemdManager) linger() {
	if m.system || m.user == "" {
		return
	}
	m.notes = nil
	if out, err := m.run("loginctl", "show-user", m.user, "--property=Linger", "--value"); err == nil && strings.TrimSpace(out) == "yes" {
		return
	}
	if _, err := m.run("loginctl", "enable-linger", m.user); err == nil {
		m.notes = append(m.notes, "Turned on lingering for "+m.user+", so it keeps running after you log out and starts at boot.")
		return
	}
	m.notes = append(m.notes,
		"It stops when you log out and starts again when you log in. To keep it running all the time, an admin can run:",
		"  sudo loginctl enable-linger "+m.user)
}

func (m *systemdManager) Start() error {
	if _, err := os.Stat(m.UnitPath()); err != nil {
		return errServiceNotInstalled
	}
	_, err := m.ctl("enable", "--now", systemdUnitName(m.label))
	return err
}

func (m *systemdManager) Stop() error {
	if _, err := os.Stat(m.UnitPath()); err != nil {
		return errServiceNotInstalled
	}
	_, err := m.ctl("disable", "--now", systemdUnitName(m.label))
	return err
}

func (m *systemdManager) Restart() error {
	if _, err := os.Stat(m.UnitPath()); err != nil {
		return errServiceNotInstalled
	}
	unit := systemdUnitName(m.label)
	if _, err := m.ctl("enable", unit); err != nil {
		return err
	}
	_, err := m.ctl("restart", unit)
	return err
}

func (m *systemdManager) Uninstall() error {
	unit := systemdUnitName(m.label)
	if _, err := os.Stat(m.UnitPath()); err == nil {
		_, _ = m.ctl("disable", "--now", unit)
		if err := os.Remove(m.UnitPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_, _ = m.ctl("daemon-reload")
	_, _ = m.ctl("reset-failed", unit)
	return nil
}
