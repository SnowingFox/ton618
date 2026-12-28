package main

import (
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
)

// daemonTarget identifies one paired server's config file and background service label.
type daemonTarget struct {
	ConfigPath string
	Label      string
	Server     string // empty when not yet paired or unreadable
	Slug       string // empty for the legacy ~/.ton618/daemon.json slot
}

var plainHostRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,58}[a-z0-9])?$`)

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

func daemonsDir() string {
	return filepath.Join(filepath.Dir(defaultConfigPath()), "daemons")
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
	legacy := defaultConfigPath()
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
// serverURL. Existing single-server installations keep ~/.ton618/daemon.json + ai.ton618.daemon;
// pairing a second server isolates it under ~/.ton618/daemons/<slug>.json + ai.ton618.daemon.<slug>.
func resolveTargetForServer(fs *flag.FlagSet, configPath, flagLabel, serverURL string) (daemonTarget, error) {
	if isExplicitConfig(fs) {
		return daemonTarget{ConfigPath: configPath, Label: serviceLabel(flagLabel)}, nil
	}
	baseLabel := serviceLabel(flagLabel)
	explicitLabel := isExplicitLabel(fs)
	all := discoverDaemonTargets(baseLabel)
	for _, t := range all {
		if t.Server != "" && sameServer(t.Server, serverURL) {
			if explicitLabel {
				t.Label = strings.TrimSpace(flagLabel)
			}
			return t, nil
		}
	}
	if len(all) == 0 {
		return daemonTarget{ConfigPath: defaultConfigPath(), Label: baseLabel}, nil
	}
	slug, err := serverSlug(serverURL)
	if err != nil {
		return daemonTarget{}, err
	}
	label := perServerLabel(baseLabel, slug)
	if explicitLabel {
		label = strings.TrimSpace(flagLabel)
	}
	return daemonTarget{
		ConfigPath: perServerConfigPath(slug),
		Label:      label,
		Slug:       slug,
	}, nil
}

// resolveServiceTargets resolves which pairing(s) status|start|stop|restart|uninstall|logs act on.
// matched is false when --server was given and no pairing exists for it, or when no pairings exist.
func resolveServiceTargets(fs *flag.FlagSet, configPath, flagLabel, serverFlag string) ([]daemonTarget, bool, error) {
	if isExplicitConfig(fs) || isExplicitLabel(fs) {
		return []daemonTarget{{ConfigPath: configPath, Label: serviceLabel(flagLabel)}}, true, nil
	}
	baseLabel := serviceLabel(flagLabel)
	all := discoverDaemonTargets(baseLabel)
	if strings.TrimSpace(serverFlag) != "" {
		srv, err := normalizeServerArg(serverFlag)
		if err != nil {
			return nil, false, err
		}
		for _, t := range all {
			if t.Server != "" && sameServer(t.Server, srv) {
				return []daemonTarget{t}, true, nil
			}
		}
		if len(all) == 0 {
			return []daemonTarget{{ConfigPath: defaultConfigPath(), Label: baseLabel}}, false, nil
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
	return []daemonTarget{{ConfigPath: defaultConfigPath(), Label: baseLabel}}, false, nil
}
