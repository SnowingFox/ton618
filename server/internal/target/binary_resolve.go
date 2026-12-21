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

// canonicalHarnessName strips any directory path and Windows executable suffix (`.exe`, `.cmd`,
// `.bat`, `.com`) and returns the canonical lowercase harness binary name when recognized.
func canonicalHarnessName(name string) (string, string, bool) {
	base := strings.ToLower(pathBaseAnyOS(name))
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		base = strings.TrimSuffix(base, ext)
	}
	label, ok := knownHarnessBinaries[base]
	return base, label, ok
}

// IsKnownHarnessBinary reports whether name (or its basename, with or without OS extension) is
// one of the managed coding harness CLIs.
func IsKnownHarnessBinary(name string) bool {
	_, _, ok := canonicalHarnessName(name)
	return ok
}

// SanitizeRemoteCommand ensures a host-specific absolute path or OS-suffixed name for a managed
// harness CLI (e.g. "/Users/alice/.local/bin/claude", "/opt/homebrew/bin/codex",
// `C:\Users\alice\claude.exe`) is normalized to its bare canonical binary name ("claude", "codex",
// "opencode") before crossing any remote execution boundary (daemon RPC, SSH, Docker). Non-harness
// paths and bare names are left unchanged (L2).
func SanitizeRemoteCommand(command string) string {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return command
	}
	if canon, _, ok := canonicalHarnessName(trimmed); ok {
		if hasPathSeparator(trimmed) || strings.ToLower(trimmed) != canon {
			return canon
		}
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

// isForeignOSPath reports whether p is unmistakably an absolute host/drive path from a different OS
// (e.g. macOS "/Users/..." or "/opt/homebrew/..." on Linux, Linux "/home/..." on macOS, or Windows
// "C:\..." / "\\server\..." on Unix) (L2).
func isForeignOSPath(p, goos string) bool {
	s := strings.TrimSpace(p)
	if s == "" {
		return false
	}
	isWindowsDrive := len(s) >= 3 &&
		((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) &&
		s[1] == ':' && (s[2] == '\\' || s[2] == '/')
	isUNC := strings.HasPrefix(s, `\\`)
	switch goos {
	case "linux":
		return strings.HasPrefix(s, "/Users/") || strings.HasPrefix(s, "/opt/homebrew/") || isWindowsDrive || isUNC
	case "darwin":
		return strings.HasPrefix(s, "/home/") || isWindowsDrive || isUNC
	case "windows":
		return strings.HasPrefix(s, "/")
	default:
		return false
	}
}

// isTrustedPathDir requires absolute directories when searching PATH so relative entries (`.` or
// `./bin`) can never hijack execution relative to the daemon's cwd (M8).
func isTrustedPathDir(dir, goos string) bool {
	if dir == "" {
		return false
	}
	if goos == "windows" {
		return len(dir) >= 3 && dir[1] == ':' && (dir[2] == '\\' || dir[2] == '/')
	}
	return strings.HasPrefix(dir, "/")
}

// isRegularExecutableFile checks without blocking on FIFOs that p is an executable regular file
// (and when it is a `#!` script, that its interpreter — including `/usr/bin/env <runtime>` — is
// also a runnable regular file) (M9, L2).
func isRegularExecutableFile(p, effectivePath, goos string) bool {
	if goos == "windows" {
		st, err := os.Stat(p)
		return err == nil && st.Mode().IsRegular()
	}
	f, _, err := openRegularExecutableNonBlock(p)
	if err != nil {
		return false
	}
	if f == nil {
		// Unreadable executable regular file (e.g. 0111): kernel can execute it.
		return true
	}
	defer f.Close()
	return shebangInterpreterOK(f, effectivePath, goos)
}

// filterTrustedAbsolutePath removes empty and relative directories from rawPath so child processes
// (including `/usr/bin/env <runtime>` shebangs) search the exact same trusted absolute directories
// that binary validation inspected (M8a).
func filterTrustedAbsolutePath(rawPath, goos string) string {
	seen := make(map[string]bool, 16)
	var out []string
	for _, dir := range filepath.SplitList(rawPath) {
		if !isTrustedPathDir(dir, goos) {
			continue
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return strings.Join(out, string(os.PathListSeparator))
}

func withTrustedAbsolutePathEnv(env []string, goos string) []string {
	out := make([]string, len(env))
	copy(out, env)
	for i, entry := range out {
		if strings.HasPrefix(entry, "PATH=") {
			out[i] = "PATH=" + filterTrustedAbsolutePath(entry[len("PATH="):], goos)
			return out
		}
	}
	return out
}

// shebangInterpreterOK inspects an open regular file for `#!`. It rejects `\r` BEFORE trimming
// (so CRLF scripts like `#!/usr/bin/env node\r\n` fail validation and trigger fallback instead of
// exiting 127, L2) and when the interpreter is `env`, checks that the declared target runtime
// exists on trusted absolute PATH directories.
func shebangInterpreterOK(f *os.File, effectivePath, goos string) bool {
	var buf [256]byte
	n, _ := f.Read(buf[:])
	if n < 2 || buf[0] != '#' || buf[1] != '!' {
		return true
	}
	line := buf[2:n]
	if nl := bytes.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	// Reject CRLF BEFORE trimming: Unix kernels pass '\r' as part of the interpreter or env arg,
	// causing ENOENT or `env: 'node\r': No such file or directory` (exit 127) (L2).
	if bytes.IndexByte(line, '\r') >= 0 {
		return false
	}
	s := strings.TrimLeft(string(line), " \t")
	if s == "" {
		return false
	}
	interpEnd := strings.IndexAny(s, " \t")
	interp := s
	rest := ""
	if interpEnd >= 0 {
		interp = s[:interpEnd]
		rest = strings.TrimSpace(s[interpEnd+1:])
	}
	st, err := os.Stat(interp)
	if err != nil || !st.Mode().IsRegular() || (st.Mode()&0o111) == 0 {
		return false
	}

	// If shebang uses `/usr/bin/env <runtime>`, verify the runtime itself exists in effectivePath.
	if filepath.Base(interp) == "env" && rest != "" {
		runtimeName := parseEnvShebangRuntime(rest)
		if runtimeName == "" {
			return true
		}
		if hasPathSeparator(runtimeName) {
			rst, rerr := os.Stat(runtimeName)
			return rerr == nil && rst.Mode().IsRegular() && (rst.Mode()&0o111) != 0
		}
		return findFirstTrustedRegularExec(runtimeName, effectivePath, goos) != ""
	}
	return true
}

func parseEnvShebangRuntime(rest string) string {
	fields := strings.Fields(rest)
	for _, tok := range fields {
		if tok == "--" || strings.HasPrefix(tok, "-") {
			continue
		}
		if strings.ContainsRune(tok, '=') {
			continue
		}
		return tok
	}
	return ""
}

func findFirstTrustedRegularExec(name, effectivePath, goos string) string {
	for _, dir := range filepath.SplitList(effectivePath) {
		if !isTrustedPathDir(dir, goos) {
			continue
		}
		cand := filepath.Join(dir, name)
		st, err := os.Stat(cand)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if goos != "windows" && (st.Mode()&0o111) == 0 {
			continue
		}
		return cand
	}
	return ""
}

// visitCommandCandidatesWithDir lazily yields runnable executable candidates for command on the
// current target using effectivePath (cmd.Env["PATH"], NEVER process os.Getenv("PATH")) and
// resolving explicit relative paths (e.g. `./scripts/tool`) against cmdDir (M8b).
//
// Security invariants (M8a, M8b, M9, L2):
//   - Lazy: stops immediately as soon as visit returns true (a later FIFO or broken file is never touched).
//   - Managed harness CLIs (`claude`, `codex`, `opencode`): stale, broken, or foreign-OS absolute
//     paths fall back across trusted absolute directories in effectivePath.
//   - Non-harness explicit paths: NEVER substituted by basename from PATH; explicit relative paths
//     resolve once against cmdDir (not daemon cwd) and use that exact absolute path for validation & launch.
//   - Relative PATH entries are ignored.
//   - Exhausted search fails closed (returns sawAny=false; callers never fall back to os.Getenv("PATH")).
func visitCommandCandidatesWithDir(command, effectivePath, cmdDir string, visit func(path string) (done bool)) (sawAny bool) {
	return visitCommandCandidatesForGOOS(command, effectivePath, cmdDir, runtime.GOOS, visit)
}

func visitCommandCandidatesForGOOS(command, effectivePath, cmdDir, goos string, visit func(path string) (done bool)) (sawAny bool) {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return false
	}

	seen := make(map[string]bool, 4)
	tryCandidate := func(p string) (stop bool) {
		clean := filepath.Clean(p)
		if seen[clean] {
			return false
		}
		seen[clean] = true
		if !isRegularExecutableFile(clean, effectivePath, goos) {
			return false
		}
		sawAny = true
		return visit(clean)
	}

	searchTrustedPath := func(name string) bool {
		if name == "" || name == "." || name == ".." {
			return false
		}
		for _, dir := range filepath.SplitList(effectivePath) {
			if !isTrustedPathDir(dir, goos) {
				continue
			}
			if tryCandidate(filepath.Join(dir, name)) {
				return true
			}
		}
		return false
	}

	if hasPathSeparator(cmd) {
		canonHarness, _, isHarness := canonicalHarnessName(cmd)
		if !isForeignOSPath(cmd, goos) {
			targetPath := cmd
			// M8b: resolve explicit relative paths (`./scripts/tool`) against an absolute cmdDir
			// once so cmd.Dir is never applied twice at launch time.
			if !filepath.IsAbs(targetPath) {
				baseDir := strings.TrimSpace(cmdDir)
				if baseDir != "" && !filepath.IsAbs(baseDir) {
					if absDir, err := filepath.Abs(baseDir); err == nil {
						baseDir = absDir
					}
				}
				if baseDir != "" {
					targetPath = filepath.Join(baseDir, targetPath)
				} else if abs, err := filepath.Abs(targetPath); err == nil {
					targetPath = abs
				}
			}
			if tryCandidate(targetPath) {
				return sawAny
			}
		}
		// Only managed harness CLIs fall back by basename across effectivePath (M8).
		if isHarness {
			searchTrustedPath(canonHarness)
		}
		return sawAny
	}

	if canonHarness, _, isHarness := canonicalHarnessName(cmd); isHarness && canonHarness != cmd {
		if searchTrustedPath(cmd) {
			return sawAny
		}
		searchTrustedPath(canonHarness)
		return sawAny
	}
	searchTrustedPath(cmd)
	return sawAny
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

// formatMissingCommandError turns ENOENT / ErrNotFound for a managed harness CLI into a clean,
// actionable message using only the canonical harness name (never repeating foreign source paths) (L2).
func formatMissingCommandError(reqCommand string, startErr error) error {
	if startErr == nil {
		return nil
	}
	if base, label, known := canonicalHarnessName(reqCommand); known {
		if errors.Is(startErr, os.ErrNotExist) || errors.Is(startErr, exec.ErrNotFound) {
			return fmt.Errorf("%s CLI (%s) not found on this machine — install it or ensure it is on PATH: %w", label, base, exec.ErrNotFound)
		}
	}
	return startErr
}

// safeCommandDisplayLabel returns the canonical basename for managed harness CLIs (so foreign
// source paths are not repeated in error messages) or the original command for other binaries (L2).
func safeCommandDisplayLabel(reqCommand string) string {
	if base, _, known := canonicalHarnessName(reqCommand); known {
		return base
	}
	return reqCommand
}
