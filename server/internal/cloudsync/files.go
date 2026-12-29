// Package cloudsync runs at both ends of a user-requested Cloud handoff:
// packing capped regular-file folder archives (never passing directories to tar),
// building isolated Git bundle overlays, streaming resumable 16 MB parts into
// the blob store, restoring sandboxes with a local baseline commit, and applying
// three-way change sets back to the user's device without clobbering local edits.
package cloudsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// DefaultMaxFiles is the default maximum file count per folder upload after ignores.
	DefaultMaxFiles = 20000
	// DefaultMaxBytes is the default maximum uncompressed total size per folder upload after ignores.
	DefaultMaxBytes = 250 << 20 // 250 MB
	// DefaultMaxFileBytes is the default maximum single-file size; larger files are skipped and listed.
	DefaultMaxFileBytes = 25 << 20 // 25 MB
	// DefaultGitUntrackedMaxBytes is the per-file cap for untracked files in git bundle overlays.
	DefaultGitUntrackedMaxBytes = 2 << 20 // 2 MB
)

// Limits holds the operator-configurable caps for folder and overlay transfers.
type Limits struct {
	Files     int   `json:"files"`
	Bytes     int64 `json:"bytes"`
	FileBytes int64 `json:"fileBytes"`
}

// Policy reads operator-configured folder upload caps from environment variables,
// falling back to the documented defaults (20,000 files / 250 MB / 25 MB per file).
func Policy() Limits {
	return PolicyFrom(os.Getenv)
}

// PolicyFrom reads folder upload caps using getenv (for deterministic tests).
func PolicyFrom(getenv func(string) string) Limits {
	get := func(k string, d int64) int64 {
		if n, err := strconv.ParseInt(strings.TrimSpace(getenv("TON618_CLOUD_FOLDER_MAX_"+k)), 10, 64); err == nil && n > 0 {
			return n
		}
		return d
	}
	return Limits{
		Files:     int(get("FILES", DefaultMaxFiles)),
		Bytes:     get("BYTES", DefaultMaxBytes),
		FileBytes: get("FILE_BYTES", DefaultMaxFileBytes),
	}
}

// Normalized fills any missing/non-positive cap fields from defaults.
func (l Limits) Normalized() Limits {
	if l.Files <= 0 {
		l.Files = DefaultMaxFiles
	}
	if l.Bytes <= 0 {
		l.Bytes = DefaultMaxBytes
	}
	if l.FileBytes <= 0 {
		l.FileBytes = DefaultMaxFileBytes
	}
	return l
}

// WireLimit bounds the compressed/tarred transfer bytes to guard against archive bombs.
func (l Limits) WireLimit() int64 {
	l = l.Normalized()
	return l.Bytes + int64(l.Files)*2048 + 16<<20
}

// Size formats byte counts concisely ("1.2 GB", "48 MB", "12 KB", "512 B").
func Size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1024:
		return fmt.Sprintf("%.0f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%d B", n)
}

// FormatInt formats an integer with comma thousands separators ("1,234", "20,000").
func FormatInt(n int) string {
	neg := n < 0
	s := strconv.Itoa(n)
	if neg {
		s = s[1:]
	}
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// Summary describes what a pack operation included, skipped, or refused.
type Summary struct {
	Files        int      `json:"files"`
	Commits      int      `json:"commits,omitempty"`
	Secrets      int      `json:"secrets,omitempty"`
	Bytes        int64    `json:"bytes"`
	Skipped      []string `json:"skipped,omitempty"`
	Base         string   `json:"base,omitempty"` // git bundle prerequisite commit SHA
	ManifestHash string   `json:"manifestHash,omitempty"`
	Over         string   `json:"over,omitempty"`
	Empty        bool     `json:"empty,omitempty"`
	ScanCapped   bool     `json:"scanCapped,omitempty"`
	// What a copy out of a sandbox left out besides Skipped (left_out.go). Older agents don't say it.
	LeftOut      []string `json:"leftOut,omitempty"`      // the first maxLeftOutNames names
	LeftOutCount int      `json:"leftOutCount,omitempty"` // all of them
	names        bool
	// Deleted are the files that came into this sandbox and aren't on its disk any more, in its own words. A file that is only
	// missing from a bundle isn't one: it may be left out. Older agents don't say it.
	Deleted []string `json:"deleted,omitempty"`
	// Branch is the server's own note: what was checked out on the device when this left it, or the thread's branch in the sandbox
	// that this was packed in.
	Branch string `json:"branch,omitempty"`
	// CloudBranch is the server's own note on what left the device: the branch it got in the sandbox. Elsewhere, on what was packed
	// there: something else was checked out.
	CloudBranch string `json:"cloudBranch,omitempty"`
	Elsewhere   bool   `json:"elsewhere,omitempty"`
	// NotNewest is the server's own note on a stored copy: why the work that came after it isn't in it.
	NotNewest string `json:"notNewest,omitempty"`
}

// AllUndone is NotNewest when the sandbox has nothing of its own any more. That is a result, not a failure.
const AllUndone = "everything was undone there"

// NotFinished is NotNewest while a save runs, and after one that never came to its end.
const NotFinished = "the last save didn't finish"

func (s *Summary) check(l Limits) error {
	l = l.Normalized()
	switch {
	case s.Files > l.Files:
		if s.ScanCapped {
			s.Over = fmt.Sprintf("Folder has over %s files after ignores (cap %s)", FormatInt(s.Files), FormatInt(l.Files))
		} else {
			s.Over = fmt.Sprintf("Folder has %s files after ignores (cap %s)", FormatInt(s.Files), FormatInt(l.Files))
		}
	case s.Bytes > l.Bytes:
		s.Over = fmt.Sprintf("Folder is %s after ignores (cap %s)", Size(s.Bytes), Size(l.Bytes))
	default:
		return nil
	}
	s.Over += " · add a .gitignore or move big files"
	return errors.New(s.Over)
}

// IsSecretPath reports whether path p matches the secret deny list and must never be uploaded.
func IsSecretPath(p string) bool { return secret(p) }

// secret denies credential files, key material, secret directories, and .env files
// (except documented templates: .env.example, .env.sample, .env.template).
func secret(p string) bool {
	parts := strings.Split(strings.ToLower(p), "/")
	for i, part := range parts {
		if part == "" {
			continue
		}
		isLast := i == len(parts)-1
		// Secret directories and exact config/credential files anywhere in the path.
		switch part {
		case ".npmrc", ".netrc", ".pypirc", ".git-credentials",
			".ssh", ".aws", ".gnupg", ".kube", ".docker", ".ton618", ".claude", ".codex",
			"auth.json", "secrets.json", "credentials", ".credentials",
			"credentials.json", ".credentials.json",
			"service-account.json", "application_default_credentials.json":
			return true
		}
		// .env and .env.* (allowing template/example files only).
		if (part == ".env" || part == ".envrc" || strings.HasPrefix(part, ".env.")) && !envTemplate(part) {
			return true
		}
		// Terraform state files often embed plaintext credentials.
		if strings.HasPrefix(part, "terraform.tfstate") {
			return true
		}
		// SSH private keys and id_* key files (avoid flagging code like id_helper.go).
		if strings.HasPrefix(part, "id_rsa") || strings.HasPrefix(part, "id_ecdsa") ||
			strings.HasPrefix(part, "id_ed25519") || strings.HasPrefix(part, "id_dsa") ||
			strings.HasPrefix(part, "id_xmss") {
			return true
		}
		if isLast && strings.HasPrefix(part, "id_") {
			switch filepath.Ext(part) {
			case "", ".pub", ".priv", ".ppk", ".pem", ".key":
				return true
			}
		}
		// Key and keystore extensions.
		switch filepath.Ext(part) {
		case ".pem", ".key", ".pfx", ".p12", ".jks", ".keystore", ".ppk":
			return true
		}
		// Credential data files (e.g. credentials.yml, gcp-credentials.json, .credentials.ini),
		// without false-positiving source files like credential.go or credentials_test.ts.
		if isLast && (strings.Contains(part, "credential") || strings.HasPrefix(part, ".credentials")) {
			switch filepath.Ext(part) {
			case "", ".json", ".yml", ".yaml", ".toml", ".ini", ".cfg", ".conf",
				".txt", ".xml", ".properties", ".env", ".csv", ".db", ".sqlite", ".credentials":
				return true
			}
		}
	}
	return false
}

// envTemplate reports whether a file name is one of the documented .env templates.
func envTemplate(name string) bool {
	switch strings.ToLower(name) {
	case ".env.example", ".env.sample", ".env.template":
		return true
	}
	return false
}

// defaultIgnorePatterns are the built-in non-git folder ignore patterns passed to git ls-files.
var defaultIgnorePatterns = []string{
	"node_modules/", ".venv/", "venv/", "dist/", "build/", ".next/",
	"target/", ".cache/", "__pycache__/", "*.pyc", ".DS_Store",
	".hg/", ".svn/", ".pytest_cache/", ".mypy_cache/", ".ruff_cache/",
	".nuxt/", ".svelte-kit/", ".turbo/", "Thumbs.db", "*.swp",
}

// IsIgnoredPath reports whether p falls under the built-in default ignore list.
func IsIgnoredPath(p string) bool { return ignored(p) }

func ignored(p string) bool {
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "node_modules", ".venv", "venv", "dist", "build", ".next", "target", ".cache",
			".DS_Store", "__pycache__", ".hg", ".svn", ".pytest_cache", ".mypy_cache",
			".ruff_cache", ".nuxt", ".svelte-kit", ".turbo", "Thumbs.db":
			return true
		}
		if strings.HasSuffix(part, ".pyc") || strings.HasSuffix(part, ".swp") {
			return true
		}
	}
	return false
}

// SafePath reports whether p is a valid relative POSIX path free of traversal, .git, and secrets.
func SafePath(p string) bool { return safe(p) }

func safe(p string) bool {
	if !fs.ValidPath(p) || p == "." || !utf8.ValidString(p) || strings.ContainsAny(p, "\\:\x00\r\n") || len(p) > 4096 {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.EqualFold(part, ".git") || strings.TrimRight(part, ". ") != part {
			return false
		}
	}
	return !secret(p)
}

// git invokes git with hooks, fsmonitor, replace objects, and external config disabled.
type git struct {
	ctx context.Context
	dir string
	env []string
}

func (g git) command(args ...string) *exec.Cmd {
	cmd := exec.CommandContext(g.ctx, "git", append([]string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.fsmonitor=false",
		"-c", "core.autocrlf=false",
		"-c", "pack.threads=1",
		"-c", "safe.directory=*",
	}, args...)...)
	cmd.Dir = g.dir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=ton618",
		"GIT_AUTHOR_EMAIL=noreply@ton618.dev",
		"GIT_COMMITTER_NAME=ton618",
		"GIT_COMMITTER_EMAIL=noreply@ton618.dev",
	}, g.env...)
	return cmd
}

func (g git) run(input []byte, args ...string) (string, error) {
	cmd := g.command(args...)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s failed: %w", args[0], err)
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func (g git) cmd(args ...string) (string, error) { return g.run(nil, args...) }

func (g git) names(args ...string) ([]string, error) {
	out, err := g.cmd(args...)
	if out == "" || err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

var errNotRegular = errors.New("not a regular file")

// regular verifies p is a safe regular file inside r without traversing any symlink parent.
func regular(r *os.Root, p string) (fs.FileInfo, error) {
	if !safe(p) {
		return nil, fmt.Errorf("unsafe file name %q", p)
	}
	for d := filepath.Dir(p); d != "."; d = filepath.Dir(d) {
		st, err := r.Lstat(d)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if !st.IsDir() {
			return nil, fmt.Errorf("unsafe parent of %q", p)
		}
	}
	st, err := r.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q", errNotRegular, p)
	}
	return st, nil
}

type fingerprint struct {
	Hash string `json:"hash"`
	Exec bool   `json:"exec,omitempty"`
}

type entry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	fingerprint
	// Before is set for change-set entries whose path existed in the baseline.
	// A deletion has Before != nil and Hash == "".
	Before *fingerprint `json:"before,omitempty"`
}

type manifest []entry

func copyFile(r *os.Root, p string, st fs.FileInfo, w io.Writer) (fingerprint, error) {
	f, err := r.Open(p)
	if err != nil {
		return fingerprint{}, err
	}
	defer f.Close()
	now, err := f.Stat()
	if err != nil || !os.SameFile(st, now) || now.Size() != st.Size() {
		return fingerprint{}, errors.New("file changed during copy")
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, w), io.LimitReader(f, st.Size()+1))
	if err != nil {
		return fingerprint{}, err
	}
	if n != st.Size() {
		return fingerprint{}, errors.New("file size changed during copy")
	}
	return fingerprint{Hash: hex.EncodeToString(h.Sum(nil)), Exec: st.Mode()&0100 != 0}, nil
}

func walk(ctx context.Context, dir string, base manifest, l Limits, s *Summary) (manifest, error) {
	l = l.Normalized()
	tmp, err := os.MkdirTemp("", "cloud-ignore-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	g := git{ctx: ctx, dir: dir}
	if _, err = g.cmd("init", "-q", "--bare", "--template=", tmp); err != nil {
		return nil, err
	}
	g.env = []string{"GIT_DIR=" + tmp, "GIT_WORK_TREE=" + dir}
	args := []string{"ls-files", "--others", "--exclude-standard", "-z"}
	// Optional root .ton618ignore (applied before defaults; secrets are still unconditionally denied below).
	if st, err := os.Lstat(filepath.Join(dir, ".ton618ignore")); err == nil && st.Mode().IsRegular() {
		args = append(args, "--exclude-from="+filepath.Join(dir, ".ton618ignore"))
	}
	for _, pat := range defaultIgnorePatterns {
		args = append(args, "--exclude="+pat)
	}
	paths, err := g.names(args...)
	if err != nil {
		return nil, err
	}
	listed := paths
	before := make(map[string]fingerprint, len(base))
	for _, e := range base {
		before[e.Path] = e.fingerprint
		paths = append(paths, e.Path)
	}
	slices.Sort(paths)
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	scanLimit := max(l.Files*5, 100000)
	var m manifest
	for _, p := range slices.Compact(paths) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Never pass directories (e.g. nested git repositories listed as "sub/") to the archiver.
		if ignored(p) {
			continue
		}
		if strings.HasSuffix(p, "/") {
			s.leaveOut(p)
			continue
		}
		if secret(p) {
			s.Secrets++
			s.leaveOut(p)
			continue
		}
		if !safe(p) {
			s.leaveOut(p)
			continue
		}
		old, exists := before[p]
		e := entry{Path: p}
		if exists {
			oldCopy := old
			e.Before = &oldCopy
		}
		st, err := regular(r, p)
		switch {
		case errors.Is(err, fs.ErrNotExist) && exists:
			// Baseline file deleted in sandbox.
		case errors.Is(err, fs.ErrNotExist) && !exists:
			// File vanished between ls-files and lstat; skip cleanly.
			continue
		case err != nil:
			// Skip symlinks, sockets, FIFOs, devices cleanly rather than failing or following them.
			if i, x := r.Lstat(p); x == nil && !i.Mode().IsRegular() {
				s.leaveOut(p)
				continue
			}
			if !exists {
				s.leaveOut(p)
				continue
			}
			return nil, err
		case st.Size() > l.FileBytes:
			s.Skipped = append(s.Skipped, p)
			continue
		default:
			e.Size = st.Size()
			// Only hash files while we are still within caps (or computing a diff against base);
			// once clearly over the file or byte cap, tally counts/bytes without reading every file.
			if exists || (s.Files < l.Files && s.Bytes+e.Size <= l.Bytes) {
				e.fingerprint, err = copyFile(r, p, st, io.Discard)
				if err != nil {
					return nil, err
				}
				if exists && old == e.fingerprint {
					continue
				}
			}
		}
		if s.Files < l.Files {
			m = append(m, e)
		}
		s.Files++
		s.Bytes += e.Size
		if s.Files > scanLimit {
			s.ScanCapped = true
			break
		}
	}
	slices.Sort(s.Skipped)
	if err := s.nameUnlisted(ctx, dir, listed); err != nil {
		return nil, err
	}
	return m, s.check(l)
}
