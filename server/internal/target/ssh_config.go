package target

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ParseSSHConfig parses an OpenSSH config file (default ~/.ssh/config), expanding
// Include directives & globs, skipping wildcard/negated Host patterns, and resolving
// effective settings via `ssh -G <alias>`.
func ParseSSHConfig(ctx context.Context, configPath string) ([]protocol.SSHConfigHost, error) {
	return ParseSSHConfigWithOptions(ctx, configPath, true)
}

// ParseSSHConfigWithOptions parses configPath and optionally invokes `ssh -G <alias>`
// to resolve effective OpenSSH settings for each discovered alias.
func ParseSSHConfigWithOptions(ctx context.Context, configPath string, resolveEffective bool) ([]protocol.SSHConfigHost, error) {
	if strings.TrimSpace(configPath) == "" {
		configPath = config.ExpandHome("~/.ssh/config")
	} else {
		configPath = config.ExpandHome(configPath)
	}

	baseDir := filepath.Dir(configPath)
	visited := make(map[string]bool)
	hosts := make([]protocol.SSHConfigHost, 0)
	byAlias := make(map[string]int)

	if err := parseSSHConfigFile(configPath, baseDir, visited, &hosts, byAlias); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []protocol.SSHConfigHost{}, nil
		}
		return nil, err
	}

	if !resolveEffective {
		return hosts, nil
	}

	for i := range hosts {
		resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		resolved, err := ResolveSSHHost(resolveCtx, configPath, hosts[i].Alias)
		cancel()
		if err != nil {
			continue
		}
		src := hosts[i].SourceFile
		hosts[i] = resolved
		hosts[i].SourceFile = src
	}

	return hosts, nil
}

func parseSSHConfigFile(path, sshDir string, visited map[string]bool, hosts *[]protocol.SSHConfigHost, byAlias map[string]int) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}
	if visited[absPath] {
		return nil
	}
	visited[absPath] = true

	data, err := os.ReadFile(absPath)
	if err != nil {
		return err
	}

	var currentIndices []int
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := stripSSHComment(scanner.Text())
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		key, val := splitSSHDirective(line)
		if key == "" {
			continue
		}
		keyLower := strings.ToLower(key)

		switch keyLower {
		case "include":
			for _, pattern := range splitSSHArgs(val) {
				expanded := expandSSHIncludePattern(pattern, sshDir)
				matches, err := filepath.Glob(expanded)
				if err != nil {
					continue
				}
				sort.Strings(matches)
				for _, match := range matches {
					info, statErr := os.Stat(match)
					if statErr != nil || info.IsDir() {
						continue
					}
					_ = parseSSHConfigFile(match, sshDir, visited, hosts, byAlias)
				}
			}

		case "host":
			currentIndices = currentIndices[:0]
			for _, pattern := range splitSSHArgs(val) {
				if isWildcardOrNegatedHost(pattern) {
					continue
				}
				if idx, exists := byAlias[pattern]; exists {
					currentIndices = append(currentIndices, idx)
					continue
				}
				idx := len(*hosts)
				*hosts = append(*hosts, protocol.SSHConfigHost{
					Alias:      pattern,
					HostName:   pattern,
					Port:       22,
					SourceFile: absPath,
				})
				byAlias[pattern] = idx
				currentIndices = append(currentIndices, idx)
			}

		case "match":
			currentIndices = currentIndices[:0]

		default:
			if len(currentIndices) == 0 {
				continue
			}
			for _, idx := range currentIndices {
				applySSHDirective(&(*hosts)[idx], keyLower, val)
			}
		}
	}

	return scanner.Err()
}

func expandSSHIncludePattern(pattern, sshDir string) string {
	p := config.ExpandHome(strings.Trim(pattern, `"`))
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(sshDir, p)
}

func isWildcardOrNegatedHost(pattern string) bool {
	if pattern == "" || strings.HasPrefix(pattern, "!") {
		return true
	}
	return strings.ContainsAny(pattern, "*?")
}

func stripSSHComment(line string) string {
	inQuotes := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuotes = !inQuotes
		case '#':
			if !inQuotes {
				return line[:i]
			}
		}
	}
	return line
}

func splitSSHDirective(line string) (string, string) {
	idx := strings.IndexAny(line, " \t=")
	if idx < 0 {
		return line, ""
	}
	key := strings.TrimSpace(line[:idx])
	rest := strings.TrimSpace(line[idx:])
	rest = strings.TrimPrefix(rest, "=")
	rest = strings.TrimSpace(rest)
	return key, rest
}

func splitSSHArgs(val string) []string {
	var args []string
	var cur strings.Builder
	inQuotes := false
	for i := 0; i < len(val); i++ {
		c := val[i]
		switch {
		case c == '"':
			inQuotes = !inQuotes
		case (c == ' ' || c == '\t') && !inQuotes:
			if cur.Len() > 0 {
				args = append(args, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 {
		args = append(args, cur.String())
	}
	return args
}

func applySSHDirective(h *protocol.SSHConfigHost, keyLower, val string) {
	v := strings.Trim(strings.TrimSpace(val), `"`)
	switch keyLower {
	case "hostname":
		if h.HostName == "" || h.HostName == h.Alias {
			h.HostName = v
		}
	case "user":
		if h.User == "" {
			h.User = v
		}
	case "port":
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			h.Port = p
		}
	case "identityfile":
		if h.IdentityFile == "" {
			h.IdentityFile = config.ExpandHome(v)
		}
	case "proxyjump":
		if h.ProxyJump == "" && !strings.EqualFold(v, "none") {
			h.ProxyJump = v
		}
	}
}

// ResolveSSHHost runs `ssh -G` to get OpenSSH's exact effective configuration for alias.
func ResolveSSHHost(ctx context.Context, configPath, alias string) (protocol.SSHConfigHost, error) {
	args := []string{"-G"}
	if strings.TrimSpace(configPath) != "" {
		args = append(args, "-F", configPath)
	}
	args = append(args, "--", alias)

	cmd := exec.CommandContext(ctx, "ssh", args...)
	out, err := cmd.Output()
	if err != nil {
		return protocol.SSHConfigHost{}, fmt.Errorf("ssh -G %s: %w", alias, err)
	}
	return ParseSSHMinusGOutput(alias, string(out)), nil
}

// ParseSSHMinusGOutput parses `ssh -G <alias>` output into a protocol.SSHConfigHost.
func ParseSSHMinusGOutput(alias, output string) protocol.SSHConfigHost {
	h := protocol.SSHConfigHost{
		Alias:    alias,
		HostName: alias,
		Port:     22,
	}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)

		switch key {
		case "hostname":
			if val != "" {
				h.HostName = val
			}
		case "user":
			h.User = val
		case "port":
			if p, err := strconv.Atoi(val); err == nil && p > 0 {
				h.Port = p
			}
		case "identityfile":
			if h.IdentityFile == "" && val != "" && !strings.EqualFold(val, "none") {
				h.IdentityFile = config.ExpandHome(val)
			}
		case "proxyjump":
			if val != "" && !strings.EqualFold(val, "none") {
				h.ProxyJump = val
			}
		}
	}
	return h
}
