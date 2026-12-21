package target

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

var knownHarnessBinaries = map[string]string{
	"claude":   "Claude Code",
	"codex":    "Codex",
	"opencode": "OpenCode",
}

// IsKnownHarnessBinary reports whether name (or its basename) is one of the managed coding harness CLIs.
func IsKnownHarnessBinary(name string) bool {
	_, ok := knownHarnessBinaries[strings.ToLower(pathBaseAnyOS(name))]
	return ok
}

// SanitizeRemoteCommand ensures a host-specific absolute path for a known harness CLI
// (e.g. "/Users/alice/.local/bin/claude") is never forwarded verbatim to another machine or cloud
// sandbox, where it would fail with ENOENT. Non-harness paths and bare names are left unchanged.
func SanitizeRemoteCommand(command string) string {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" || !hasPathSeparator(trimmed) {
		return command
	}
	base := pathBaseAnyOS(trimmed)
	if _, ok := knownHarnessBinaries[strings.ToLower(base)]; ok {
		return base
	}
	return command
}

func hasPathSeparator(p string) bool {
	return strings.ContainsAny(p, `/\`)
}

// pathBaseAnyOS extracts the final path component across POSIX and Windows path styles.
func pathBaseAnyOS(p string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(p), `/\`)
	if trimmed == "" {
		return ""
	}
	idx := strings.LastIndexAny(trimmed, `/\`)
	if idx < 0 {
		return trimmed
	}
	return trimmed[idx+1:]
}

// isForeignOSPath reports whether p is unmistakably an absolute home/drive path from a different OS
// (e.g. macOS "/Users/..." on Linux, Linux "/home/..." on macOS, or Windows "C:\..." on Unix).
func isForeignOSPath(p, goos string) bool {
	s := strings.TrimSpace(p)
	if s == "" {
		return false
	}
	isWindowsDrive := len(s) >= 3 &&
		((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) &&
		s[1] == ':' && (s[2] == '\\' || s[2] == '/')
	switch goos {
	case "linux":
		return strings.HasPrefix(s, "/Users/") || isWindowsDrive
	case "darwin":
		return strings.HasPrefix(s, "/home/") || isWindowsDrive
	case "windows":
		return strings.HasPrefix(s, "/")
	default:
		return false
	}
}

// isRunnableBinary reports whether p exists on disk as a regular executable file and, when it is a
// script starting with a `#!` shebang, that its declared interpreter also exists and is executable.
// A broken symlink or a script pointing at a removed node/python interpreter fails execve with
// ENOENT even though os.Stat on the script succeeds.
func isRunnableBinary(p string) bool {
	return isRunnableBinaryWithGOOS(p, runtime.GOOS)
}

func isRunnableBinaryWithGOOS(p, goos string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if goos != "windows" && (st.Mode()&0o111) == 0 {
		return false
	}
	if goos == "windows" {
		return true
	}
	return shebangInterpreterOK(p)
}

// shebangInterpreterOK checks that if file p begins with "#!", the interpreter binary exists and is
// executable. Binary executables (ELF, Mach-O, etc.) pass immediately.
func shebangInterpreterOK(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		// Unreadable executable (e.g. --x only): let the kernel decide.
		return true
	}
	defer f.Close()

	var buf [256]byte
	n, _ := f.Read(buf[:])
	if n < 2 || buf[0] != '#' || buf[1] != '!' {
		return true
	}
	line := buf[2:n]
	if nl := bytes.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	line = bytes.TrimRight(line, "\r")
	fields := strings.Fields(string(line))
	if len(fields) == 0 {
		return false
	}
	interp := fields[0]
	st, err := os.Stat(interp)
	return err == nil && !st.IsDir() && (st.Mode()&0o111) != 0
}

// resolveCommandCandidates returns the ordered, deduplicated list of runnable executable paths on
// the current machine for command, searching effectivePath (built from the command's target Env,
// which includes AugmentedPath) rather than the process's stale os.Getenv("PATH").
//
// When command is a stale, broken, or foreign-OS absolute path (such as "/Users/alice/.local/bin/claude"
// on a Linux sandbox or a Mac where claude moved to /opt/homebrew/bin/claude), resolution falls back
// to locating filepath.Base(command) across effectivePath.
func resolveCommandCandidates(command, effectivePath string) []string {
	return resolveCommandCandidatesForGOOS(command, effectivePath, runtime.GOOS)
}

func resolveCommandCandidatesForGOOS(command, effectivePath, goos string) []string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return nil
	}

	seen := make(map[string]bool, 4)
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}

	searchPath := func(name string) {
		if name == "" || name == "." || name == ".." {
			return
		}
		for _, dir := range filepath.SplitList(effectivePath) {
			if dir == "" {
				continue
			}
			cand := filepath.Join(dir, name)
			if isRunnableBinaryWithGOOS(cand, goos) {
				add(cand)
			}
		}
	}

	if hasPathSeparator(cmd) {
		directOK := !isForeignOSPath(cmd, goos) && isRunnableBinaryWithGOOS(cmd, goos)
		if directOK {
			add(cmd)
		}
		base := pathBaseAnyOS(cmd)
		// If the explicit path is foreign, missing, or broken, resolve its basename dynamically on
		// this node's PATH. For managed harness CLIs, always include fallback candidates in PATH so
		// an ENOENT at execve time (e.g. an in-flight auto-update or missing dynamic loader) can
		// fall back to another installed copy seamlessly.
		if !directOK || IsKnownHarnessBinary(base) {
			searchPath(base)
		}
		return out
	}

	searchPath(cmd)
	return out
}

func extractEnvVar(env []string, key string) string {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return entry[len(prefix):]
		}
	}
	return ""
}

// formatMissingCommandError turns a raw ENOENT / ErrNotFound for a known harness binary into a
// clear actionable error while still wrapping startErr.
func formatMissingCommandError(reqCommand string, startErr error) error {
	if startErr == nil {
		return nil
	}
	base := strings.ToLower(pathBaseAnyOS(reqCommand))
	label, known := knownHarnessBinaries[base]
	if !known {
		return startErr
	}
	if errors.Is(startErr, os.ErrNotExist) || errors.Is(startErr, exec.ErrNotFound) {
		return fmt.Errorf("%s CLI (%s) not found on this machine — install it or ensure it is on PATH: %w", label, base, startErr)
	}
	return startErr
}
