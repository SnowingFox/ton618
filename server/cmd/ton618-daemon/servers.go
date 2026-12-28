package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// daemonTarget identifies one paired server's config file and background service label.
type daemonTarget struct {
	ConfigPath string
	Label      string
	Server     string // empty when not yet paired or unreadable
	Slug       string // empty for the legacy ~/.ton618/daemon.json slot
}

var (
	plainHostRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,58}[a-z0-9])?$`)
	registryMu  sync.Mutex
)

func legacyDefaultConfigPath() string {
	return config.ExpandHome("~/.ton618/daemon.json")
}

func daemonsDir() string {
	return config.ExpandHome("~/.ton618/daemons")
}

func registryLockPath() string {
	return config.ExpandHome("~/.ton618/daemons.lock")
}

// acquireRegistryLock serializes pairing/install/uninstall mutations both across goroutines in
// this process and across separate ton618-daemon processes (CLI + Desktop).
func acquireRegistryLock(ctx context.Context) (func(), error) {
	registryMu.Lock()
	lockPath := registryLockPath()
	deadline := time.Now().Add(10 * time.Second)
	for {
		lock, ok, err := tryLock(lockPath)
		if err != nil {
			registryMu.Unlock()
			return nil, fmt.Errorf("lock %s: %w", lockPath, err)
		}
		if ok {
			return func() {
				lock.release()
				registryMu.Unlock()
			}, nil
		}
		if time.Now().After(deadline) {
			registryMu.Unlock()
			return nil, fmt.Errorf("timed out waiting for %s", lockPath)
		}
		select {
		case <-ctx.Done():
			registryMu.Unlock()
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// normalizeServerArg accepts an http(s) or ws(s) server URL (with or without /ws/nodes) and
// returns its canonical http(s) base URL.
func normalizeServerArg(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("server URL is empty")
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid server URL %q (want http(s)://host[:port])", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	case "http", "https":
	default:
		return "", fmt.Errorf("invalid server URL %q (want http(s)://host[:port])", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.Path = strings.TrimSuffix(u.Path, "/ws/nodes")
	canonical, ok := canonicalServerURL(u.String())
	if !ok {
		return "", fmt.Errorf("invalid server URL %q (want http(s)://host[:port])", raw)
	}
	return canonical, nil
}

// serverSlug turns a server URL into a safe, deterministic, collision-free identifier usable in
// both filenames (~/.ton618/daemons/<slug>.json) and launchd/systemd labels
// (ai.ton618.daemon.<slug>). Standard https://<host> URLs keep their readable hostname; URLs with
// http, non-default ports, base paths, IPv6 or unusual characters get a short sha256 suffix.
func serverSlug(serverURL string) (string, error) {
	canonical, err := normalizeServerArg(serverURL)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(canonical)
	if err != nil {
		return "", err
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	path := strings.TrimRight(u.Path, "/")

	if u.Scheme == "https" && port == "" && path == "" &&
		plainHostRE.MatchString(host) && !strings.Contains(host, "..") && !strings.Contains(host, "--") {
		return host, nil
	}

	var b strings.Builder
	prevSep := false
	for _, r := range host {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		sep := r == '.' || r == '-'
		switch {
		case ok:
			b.WriteRune(r)
			prevSep = false
		case sep:
			if !prevSep && b.Len() > 0 {
				b.WriteRune(r)
				prevSep = true
			}
		default:
			if !prevSep && b.Len() > 0 {
				b.WriteByte('-')
				prevSep = true
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	prefix := strings.Trim(b.String(), ".-")
	if prefix == "" {
		prefix = "server"
	}
	if port != "" {
		prefix += "-" + port
	}
	sum := sha256.Sum256([]byte(canonical))
	return prefix + "--" + hex.EncodeToString(sum[:4]), nil
}

func perServerConfigPath(slug string) string {
	return filepath.Join(daemonsDir(), slug+".json")
}

func perServerLabel(baseLabel, slug string) string {
	base := strings.TrimSpace(baseLabel)
	if base == "" {
		base = defaultServiceLabel
	}
	cand := base + "." + slug
	if len(cand) <= 128 && validLabel(cand) == nil {
		return cand
	}
	sum := sha256.Sum256([]byte(cand))
	suffix := hex.EncodeToString(sum[:6])
	maxBase := 128 - 1 - len(suffix)
	if len(base) > maxBase {
		base = strings.TrimRight(base[:maxBase], ".-_")
	}
	return base + "." + suffix
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if ra, err := filepath.EvalSymlinks(aa); err == nil {
		aa = ra
	}
	if rb, err := filepath.EvalSymlinks(bb); err == nil {
		bb = rb
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}

func flagVisited(fs *flag.FlagSet, name string) bool {
	visited := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			visited = true
		}
	})
	return visited
}

func isExplicitConfig(fs *flag.FlagSet) bool {
	return flagVisited(fs, "config") || strings.TrimSpace(os.Getenv("TON618_DAEMON_CONFIG")) != ""
}

func isExplicitLabel(fs *flag.FlagSet) bool {
	return flagVisited(fs, "label")
}

func isCompanionConfigFile(name string) bool {
	if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
		return true
	}
	for _, suf := range []string{".state.json", ".previous.json", ".update.json"} {
		if strings.HasSuffix(name, suf) {
			return true
		}
	}
	return false
}

// discoverDaemonTargets returns every saved pairing under ~/.ton618: the legacy daemon.json first
// (if present), followed by sorted per-server pairings under ~/.ton618/daemons/<slug>.json.
func discoverDaemonTargets(baseLabel string) []daemonTarget {
	var targets []daemonTarget
	legacy := legacyDefaultConfigPath()
	if _, err := os.Stat(legacy); err == nil {
		t := daemonTarget{ConfigPath: legacy, Label: baseLabel}
		if saved, err := loadSavedConfig(legacy); err == nil {
			t.Server = saved.Server
		}
		targets = append(targets, t)
	}
	entries, err := os.ReadDir(daemonsDir())
	if err != nil {
		return targets
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || isCompanionConfigFile(e.Name()) {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		slug := strings.TrimSuffix(name, ".json")
		label := perServerLabel(baseLabel, slug)
		if validLabel(label) != nil {
			continue
		}
		path := filepath.Join(daemonsDir(), name)
		t := daemonTarget{ConfigPath: path, Label: label, Slug: slug}
		if saved, err := loadSavedConfig(path); err == nil {
			t.Server = saved.Server
		}
		targets = append(targets, t)
	}
	return targets
}

// resolveTargetForServer picks the config file and service label for `pair` or `install` against
// serverURL, keeping URL, config path and service label consistent and refusing conflicting
// overrides before any mutation.
func resolveTargetForServer(fs *flag.FlagSet, configPath, flagLabel, serverURL string) (daemonTarget, error) {
	srv, err := normalizeServerArg(serverURL)
	if err != nil {
		return daemonTarget{}, err
	}
	explicitConfig := isExplicitConfig(fs)
	explicitLabel := isExplicitLabel(fs)
	baseLabel := serviceLabel("")
	all := discoverDaemonTargets(baseLabel)

	if explicitConfig {
		resolvedLabel := serviceLabel(flagLabel)
		for _, d := range all {
			if samePath(d.ConfigPath, configPath) {
				if explicitLabel && strings.TrimSpace(flagLabel) != d.Label {
					return daemonTarget{}, fmt.Errorf("config %s belongs to service label %s, not %s", configPath, d.Label, strings.TrimSpace(flagLabel))
				}
				resolvedLabel = d.Label
				break
			}
		}
		return daemonTarget{ConfigPath: configPath, Label: resolvedLabel}, nil
	}

	if explicitLabel {
		wantLabel := strings.TrimSpace(flagLabel)
		if err := validLabel(wantLabel); err != nil {
			return daemonTarget{}, err
		}
		for _, t := range all {
			if t.Label == wantLabel {
				if t.Server != "" && !sameServer(t.Server, srv) {
					return daemonTarget{}, fmt.Errorf("service label %s is already paired with %s, not %s", wantLabel, t.Server, srv)
				}
				return t, nil
			}
			if t.Server != "" && sameServer(t.Server, srv) {
				return daemonTarget{}, fmt.Errorf("%s is already paired under service label %s, not %s", srv, t.Label, wantLabel)
			}
		}
		if len(all) == 0 && wantLabel == baseLabel {
			return daemonTarget{ConfigPath: legacyDefaultConfigPath(), Label: wantLabel}, nil
		}
		slug, err := serverSlug(srv)
		if err != nil {
			return daemonTarget{}, err
		}
		return daemonTarget{ConfigPath: perServerConfigPath(slug), Label: wantLabel, Slug: slug}, nil
	}

	for _, t := range all {
		if t.Server != "" && sameServer(t.Server, srv) {
			return t, nil
		}
	}
	if len(all) == 0 {
		return daemonTarget{ConfigPath: legacyDefaultConfigPath(), Label: baseLabel}, nil
	}
	slug, err := serverSlug(srv)
	if err != nil {
		return daemonTarget{}, err
	}
	return daemonTarget{
		ConfigPath: perServerConfigPath(slug),
		Label:      perServerLabel(baseLabel, slug),
		Slug:       slug,
	}, nil
}

// resolveServiceTargets resolves which pairing(s) status|start|stop|restart|uninstall|logs act on.
// URL, config path, and service label are resolved together and conflicting overrides are refused
// so a command for one server can never act on another server's config or service.
func resolveServiceTargets(fs *flag.FlagSet, configPath, flagLabel, serverFlag string) ([]daemonTarget, bool, error) {
	srv := ""
	if strings.TrimSpace(serverFlag) != "" {
		var err error
		srv, err = normalizeServerArg(serverFlag)
		if err != nil {
			return nil, false, err
		}
	}
	explicitConfig := isExplicitConfig(fs)
	explicitLabel := isExplicitLabel(fs)
	baseLabel := serviceLabel("")
	all := discoverDaemonTargets(baseLabel)

	if explicitConfig {
		resolvedLabel := serviceLabel(flagLabel)
		for _, d := range all {
			if samePath(d.ConfigPath, configPath) {
				if explicitLabel && strings.TrimSpace(flagLabel) != d.Label {
					return nil, false, fmt.Errorf("config %s belongs to service label %s, not %s", configPath, d.Label, strings.TrimSpace(flagLabel))
				}
				resolvedLabel = d.Label
				break
			}
		}
		saved, loadErr := loadSavedConfig(configPath)
		if srv != "" {
			if errors.Is(loadErr, os.ErrNotExist) {
				return []daemonTarget{{ConfigPath: configPath, Label: resolvedLabel}}, false, nil
			}
			if loadErr != nil {
				return nil, false, loadErr
			}
			if !sameServer(saved.Server, srv) {
				return nil, false, fmt.Errorf("config %s is paired with %s, not %s", configPath, saved.Server, srv)
			}
		}
		return []daemonTarget{{ConfigPath: configPath, Label: resolvedLabel, Server: saved.Server}}, loadErr == nil, nil
	}

	if explicitLabel {
		wantLabel := strings.TrimSpace(flagLabel)
		if err := validLabel(wantLabel); err != nil {
			return nil, false, err
		}
		for _, d := range all {
			if d.Label == wantLabel {
				if srv != "" && d.Server != "" && !sameServer(d.Server, srv) {
					return nil, false, fmt.Errorf("service label %s belongs to %s, not %s", wantLabel, d.Server, srv)
				}
				return []daemonTarget{d}, true, nil
			}
		}
		if srv != "" {
			return nil, false, fmt.Errorf("service label %s does not match any pairing for %s", wantLabel, srv)
		}
		if len(all) == 0 && wantLabel == baseLabel {
			return []daemonTarget{{ConfigPath: legacyDefaultConfigPath(), Label: wantLabel}}, false, nil
		}
		return nil, false, fmt.Errorf("service label %s does not match any paired server", wantLabel)
	}

	if srv != "" {
		for _, t := range all {
			if t.Server != "" && sameServer(t.Server, srv) {
				return []daemonTarget{t}, true, nil
			}
		}
		if len(all) == 0 {
			return []daemonTarget{{ConfigPath: legacyDefaultConfigPath(), Label: baseLabel}}, false, nil
		}
		slug, err := serverSlug(srv)
		if err != nil {
			return nil, false, err
		}
		return []daemonTarget{{ConfigPath: perServerConfigPath(slug), Label: perServerLabel(baseLabel, slug), Slug: slug}}, false, nil
	}

	if len(all) > 0 {
		return all, true, nil
	}
	return []daemonTarget{{ConfigPath: legacyDefaultConfigPath(), Label: baseLabel}}, false, nil
}

// verifyServiceOwnership checks that an existing OS service unit file (when readable on disk)
// does not point at a different server's config file before stopping, uninstalling, or replacing it.
func verifyServiceOwnership(mgr serviceManager, target daemonTarget) error {
	unitPath := mgr.UnitPath()
	if unitPath == "" {
		return nil
	}
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		return nil // not installed on disk (or fake manager)
	}
	cfg := extractUnitConfigPath(string(raw))
	if cfg == "" || samePath(cfg, target.ConfigPath) {
		return nil
	}
	if other, err := loadSavedConfig(cfg); err == nil {
		if target.Server == "" || !sameServer(other.Server, target.Server) {
			return fmt.Errorf("service %s currently runs %s (%s), not %s", mgr.Describe(), other.Server, cfg, target.ConfigPath)
		}
	}
	return nil
}

// extractUnitConfigPath reads the `--config <path>` argument from a launchd plist or systemd unit.
func extractUnitConfigPath(unit string) string {
	// launchd plist: <string>--config</string>\n\t\t<string>/path/to/daemon.json</string>
	const plistMarker = "<string>--config</string>"
	if idx := strings.Index(unit, plistMarker); idx >= 0 {
		rest := unit[idx+len(plistMarker):]
		if start := strings.Index(rest, "<string>"); start >= 0 {
			rest = rest[start+len("<string>"):]
			if end := strings.Index(rest, "</string>"); end >= 0 {
				return strings.TrimSpace(rest[:end])
			}
		}
	}
	// systemd ExecStart: "--config" "/path/to/daemon.json"
	const sdMarker = `"--config" "`
	if idx := strings.Index(unit, sdMarker); idx >= 0 {
		rest := unit[idx+len(sdMarker):]
		if end := strings.IndexByte(rest, '"'); end >= 0 {
			return strings.TrimSpace(rest[:end])
		}
	}
	return ""
}
