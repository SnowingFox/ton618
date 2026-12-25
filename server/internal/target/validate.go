package target

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Input validation for values that reach git, ssh, docker and the target shell (TON-127).
//
// Every user-controlled value (repository URLs, branch names, paths, SSH and Docker target
// fields, env var names) is checked once at the API boundary and again right before it is used,
// so a value stored before these checks existed cannot run either. The rules are allowlists: a
// value must look like what it claims to be, so it can never be read as a flag, a git transport
// helper, an OpenSSH token, or a second shell word. Quoting (ShellQuote, ShellPathExpr) stays the
// primary defence wherever a shell is unavoidable; these checks are the second one.

// ErrInvalidInput wraps every validation failure, so callers can answer 400.
var ErrInvalidInput = errors.New("invalid input")

// ErrUnsafeFolderPath is returned when a project folder path targets a sensitive root, home,
// system, or credential directory (TON-262), so API callers can answer 422.
var ErrUnsafeFolderPath = errors.New("sensitive folder path is not allowed")

// MaxProjectFolderNameRunes is the maximum rune length of a project folder display name (TON-262).
const MaxProjectFolderNameRunes = 120

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

func unsafeFolderPathf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsafeFolderPath, fmt.Sprintf(format, args...))
}

// hasUnsafeRune reports invalid UTF-8, ASCII control characters (NUL, newline, tab, ...), DEL,
// and non-printable Unicode (bidi overrides, zero-width and other format characters, non-ASCII
// spaces). None of them belongs in a URL, ref name, host name or path we accept.
func hasUnsafeRune(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
		if r >= 0x80 && !unicode.IsPrint(r) {
			return true
		}
	}
	return false
}

var (
	// transportHelperRe matches git's "<transport>::<address>" remote-helper syntax (ext::, fd::,
	// or any git-remote-<name> on PATH). ext:: runs an arbitrary command.
	transportHelperRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*::`)
	hostnameRe        = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9._-]{0,252})$`)
	ipv6Re            = regexp.MustCompile(`^[0-9A-Fa-f:.]{2,45}$`)
	// sshUserRe: login names, including dotted ones (first.last) and Kerberos-style user@REALM.
	sshUserRe = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.@-]{0,127}$`)
	// urlUserRe is the user part of an ssh/scp-like repository URL (git@, first.last@).
	urlUserRe = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]{0,63}$`)
	// gitUsernameRe allowlists HTTPS credential helper usernames (e.g. x-access-token, oauth2, alice@example.com).
	gitUsernameRe = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._@+-]{0,127}$`)
	dockerNameRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
	dockerUserRe    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,63})?$`)
	dockerImageRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@+-]{0,511}$`)
	maxPathLen      = 4096
	maxRepoURLLen   = 2048
	maxRefLen       = 255
	maxProxyJumpHop = 8
)

// validHost accepts a DNS name / plain host label or an IPv6 literal (with or without brackets).
// It never starts with "-" or ".", so it cannot be read as an option by ssh or git.
func validHost(h string) bool {
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		return ipv6Re.MatchString(h[1:len(h)-1]) && strings.Contains(h, ":")
	}
	if strings.Contains(h, ":") {
		return ipv6Re.MatchString(h)
	}
	return hostnameRe.MatchString(h) && !strings.HasPrefix(h, ".") && !strings.Contains(h, "..")
}

func validPort(p string) bool {
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == p
}

// ValidateRepoURL is the API-boundary check for a project's repository URL. It accepts only the
// forms ton618 clones from: https://host/path, ssh://[user@]host[:port]/path and scp-like
// [user@]host:path. It refuses other schemes (file://, http://, git://, ext::, fd::, ...), local
// paths, credentials in the URL, a leading "-", whitespace, control characters and a query or
// fragment.
func ValidateRepoURL(raw string) error {
	s := raw
	switch {
	case s == "":
		return invalidf("repository URL is required")
	case len(s) > maxRepoURLLen:
		return invalidf("repository URL is too long")
	case strings.HasPrefix(s, "-"):
		return invalidf("repository URL must not start with \"-\"")
	case hasUnsafeRune(s) || strings.ContainsAny(s, " \\"):
		return invalidf("repository URL contains whitespace or control characters")
	case transportHelperRe.MatchString(s):
		return invalidf("git transport helpers (%s) are not allowed", s[:strings.Index(s, "::")+2])
	}
	if i := strings.Index(s, "://"); i >= 0 {
		scheme := strings.ToLower(s[:i])
		if scheme != "https" && scheme != "ssh" {
			return invalidf("unsupported repository URL scheme %q: use https://, ssh:// or git@host:owner/repo", scheme)
		}
		u, err := url.Parse(s)
		if err != nil || u.Host == "" || u.Opaque != "" {
			return invalidf("repository URL is not a valid URL")
		}
		if u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(s, "?#") {
			return invalidf("repository URL must not have a query or fragment")
		}
		if u.User != nil {
			if _, hasPassword := u.User.Password(); hasPassword || scheme == "https" {
				return invalidf("repository URL must not contain credentials")
			}
			if !urlUserRe.MatchString(u.User.Username()) {
				return invalidf("repository URL has an invalid user")
			}
		}
		if !validHost(u.Hostname()) {
			return invalidf("repository URL has an invalid host")
		}
		if p := u.Port(); p != "" && !validPort(p) {
			return invalidf("repository URL has an invalid port")
		}
		if strings.Trim(u.Path, "/") == "" {
			return invalidf("repository URL has no repository path")
		}
		if strings.ContainsAny(u.Path, repoPathMeta) {
			return invalidf("repository URL path contains shell metacharacters")
		}
		return nil
	}
	// scp-like: [user@]host:path. A local path has no colon before its first slash.
	colon := strings.Index(s, ":")
	if colon <= 0 || strings.Contains(s[:colon], "/") {
		return invalidf("repository URL must be https://, ssh:// or git@host:owner/repo (local paths are not allowed)")
	}
	hostPart, path := s[:colon], s[colon+1:]
	host := hostPart
	if at := strings.LastIndex(hostPart, "@"); at >= 0 {
		if !urlUserRe.MatchString(hostPart[:at]) {
			return invalidf("repository URL has an invalid user")
		}
		host = hostPart[at+1:]
	}
	if !hostnameRe.MatchString(host) || strings.HasPrefix(host, ".") {
		return invalidf("repository URL has an invalid host")
	}
	if strings.Trim(path, "/") == "" || strings.HasPrefix(path, "-") || strings.ContainsAny(path, "?#"+repoPathMeta) {
		return invalidf("repository URL has an invalid repository path")
	}
	return nil
}

// repoPathMeta are characters no hosted repository path uses; they only matter to a shell.
const repoPathMeta = "`$;&|<>()'\"!*?[]{}^"

// cloneSchemes are the URL schemes the clone sink accepts. file:// and plain local paths are
// allowed here (local mirrors, tests); the API only lets https/ssh/scp-like URLs in
// (ValidateRepoURL).
var cloneSchemes = map[string]bool{
	"https": true, "http": true, "ssh": true, "git": true, "git+ssh": true, "ssh+git": true, "file": true,
}

// GitAllowProtocol pins the transports `git clone` may use on a target (GIT_ALLOW_PROTOCOL):
// remote helpers such as ext:: (runs a command) and fd:: are refused even if a URL got past
// ValidateCloneSource, and the same applies to submodules.
const GitAllowProtocol = "https:http:ssh:git:file"

// ValidateCloneSource is the last check before `git clone` runs on a target. It refuses
// everything that can change what git executes: a leading "-" (read as an option), control
// characters (a second line in the script), git remote-helper syntax (ext::, fd::, ...) and
// unknown URL schemes.
func ValidateCloneSource(raw string) error {
	s := strings.TrimSpace(raw)
	switch {
	case s == "":
		return invalidf("repository URL is required")
	case len(s) > maxRepoURLLen:
		return invalidf("repository URL is too long")
	case strings.HasPrefix(s, "-"):
		return invalidf("repository URL must not start with \"-\"")
	case hasUnsafeRune(s):
		return invalidf("repository URL contains control characters")
	case transportHelperRe.MatchString(s):
		return invalidf("git transport helpers (%s) are not allowed", s[:strings.Index(s, "::")+2])
	}
	if i := strings.Index(s, "://"); i >= 0 {
		if scheme := strings.ToLower(s[:i]); !cloneSchemes[scheme] {
			return invalidf("unsupported repository URL scheme %q", scheme)
		}
	}
	return nil
}

// ValidateBranchName rejects names `git check-ref-format --branch` would refuse, names that could
// be read as options, and non-printable Unicode (bidi overrides, zero-width characters).
func ValidateBranchName(name string) error {
	n := strings.TrimSpace(name)
	if n == "" || n != name || len(n) > maxRefLen {
		return ErrInvalidBranch
	}
	if strings.HasPrefix(n, "-") || strings.HasPrefix(n, "/") || strings.HasSuffix(n, "/") ||
		strings.HasSuffix(n, ".") || strings.Contains(n, "..") ||
		strings.Contains(n, "@{") || strings.Contains(n, "//") || n == "@" || n == "HEAD" {
		return ErrInvalidBranch
	}
	if hasUnsafeRune(n) {
		return ErrInvalidBranch
	}
	for _, r := range n {
		if strings.ContainsRune(" ~^:?*[\\", r) {
			return ErrInvalidBranch
		}
	}
	// Per component: no leading "." and no ".lock" suffix (git refuses both).
	for _, c := range strings.Split(n, "/") {
		if strings.HasPrefix(c, ".") || strings.HasSuffix(c, ".lock") {
			return ErrInvalidBranch
		}
	}
	return nil
}

// validateRef checks a start point / base (branch, tag, sha, origin/x, HEAD~1): it must not be
// read as an option and must be one shell-free word.
func validateRef(ref string) error {
	r := strings.TrimSpace(ref)
	if r == "" {
		return nil
	}
	if strings.HasPrefix(r, "-") || len(r) > maxRefLen || hasUnsafeRune(r) || strings.ContainsAny(r, " \\") {
		return fmt.Errorf("%w: invalid ref %q", ErrInvalidInput, ref)
	}
	return nil
}

// ValidateTargetPath checks a path on a target (project cwd, target default cwd, SSH identity
// file, clone destination): absolute, or relative to the home directory ("~", "~/x", "$HOME/x"),
// never starting with "-", without control characters. An empty path is valid (callers decide
// whether one is required).
func ValidateTargetPath(p string) error {
	if p == "" {
		return nil
	}
	switch {
	case len(p) > maxPathLen:
		return invalidf("path is too long")
	case hasUnsafeRune(p):
		return invalidf("path contains control characters")
	case strings.HasPrefix(p, "-"):
		return invalidf("path must not start with \"-\"")
	case p == "~" || p == "$HOME" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "$HOME/"):
		return nil
	}
	return invalidf("path %q must be absolute or start with ~/", p)
}

var (
	// sensitiveTopDirs are OS/system roots that must never be registered as project folders
	// (granting --add-dir / writableRoots to agent harnesses, TON-262).
	sensitiveTopDirs = map[string]bool{
		"etc": true, "proc": true, "sys": true, "root": true,
		"var": true, "usr": true, "system": true, "library": true,
	}
	// sensitiveHomeDotDirs are credential/config directories that must never be exposed as project folders.
	sensitiveHomeDotDirs = map[string]bool{
		".ssh": true, ".ton618": true, ".aws": true, ".gnupg": true, ".kube": true,
	}
)

// ValidateProjectFolderName rejects folder display names containing newlines, control characters,
// non-printable Unicode, backticks, or exceeding MaxProjectFolderNameRunes (TON-262).
func ValidateProjectFolderName(raw string) error {
	if hasUnsafeRune(raw) {
		return invalidf("folder name must be single-line printable text without control characters")
	}
	if strings.ContainsRune(raw, '`') {
		return invalidf("folder name must not contain backticks")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return invalidf("folder name must not be empty")
	}
	if utf8.RuneCountInString(trimmed) > MaxProjectFolderNameRunes {
		return invalidf("folder name must be at most %d characters", MaxProjectFolderNameRunes)
	}
	return nil
}

// SanitizeProjectFolderName coerces an arbitrary string (such as a directory basename or legacy DB
// row) into safe single-line printable text bounded to MaxProjectFolderNameRunes without backticks
// or control characters, falling back to fallback (or "folder") if empty (TON-262).
func SanitizeProjectFolderName(raw, fallback string) string {
	clean := sanitizeSingleLineName(raw)
	if clean != "" {
		return clean
	}
	if clean = sanitizeSingleLineName(fallback); clean != "" {
		return clean
	}
	return "folder"
}

func sanitizeSingleLineName(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.ToValidUTF8(raw, "") {
		switch {
		case r == '`':
			continue
		case r < 0x20 || r == 0x7f || unicode.IsSpace(r):
			b.WriteByte(' ')
		case r >= 0x80 && !unicode.IsPrint(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	joined := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(joined) <= MaxProjectFolderNameRunes {
		return joined
	}
	runes := []rune(joined)
	return strings.TrimSpace(string(runes[:MaxProjectFolderNameRunes]))
}

// ValidateProjectFolderPath checks a path being registered or mounted as a project folder (TON-262):
// syntax must pass ValidateTargetPath (ErrInvalidInput -> 400), and normalized paths must not
// target sensitive root, bare home, system, or credential directories (ErrUnsafeFolderPath -> 422).
func ValidateProjectFolderPath(raw string) error {
	p := strings.TrimSpace(raw)
	if p == "" {
		return invalidf("path is required")
	}
	if err := ValidateTargetPath(p); err != nil {
		return err
	}
	if p == "~" || p == "$HOME" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "$HOME/") {
		var rem string
		switch {
		case strings.HasPrefix(p, "~/"):
			rem = p[2:]
		case strings.HasPrefix(p, "$HOME/"):
			rem = p[6:]
		}
		rem = strings.TrimLeft(rem, "/")
		if rem == "" {
			return unsafeFolderPathf("bare home directory is not allowed as a project folder")
		}
		cleaned := path.Clean(rem)
		if cleaned == "." {
			return unsafeFolderPathf("bare home directory is not allowed as a project folder")
		}
		if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return unsafeFolderPathf("project folder path must not escape the home directory")
		}
		for _, seg := range strings.Split(cleaned, "/") {
			if sensitiveHomeDotDirs[strings.ToLower(seg)] {
				return unsafeFolderPathf("sensitive directory %q is not allowed as a project folder", seg)
			}
		}
		return nil
	}
	cleaned := path.Clean(p)
	if cleaned == "/" {
		return unsafeFolderPathf("root directory \"/\" is not allowed as a project folder")
	}
	segs := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
	top := strings.ToLower(segs[0])
	if sensitiveTopDirs[top] {
		return unsafeFolderPathf("system directory \"/%s\" is not allowed as a project folder", segs[0])
	}
	// macOS resolves /etc -> /private/etc and /var -> /private/var (keep /private/tmp allowed).
	if top == "private" {
		if len(segs) == 1 {
			return unsafeFolderPathf("system directory \"/private\" is not allowed as a project folder")
		}
		if sub := strings.ToLower(segs[1]); sub == "etc" || sub == "var" {
			return unsafeFolderPathf("system directory \"/private/%s\" is not allowed as a project folder", segs[1])
		}
	}
	if (top == "home" || top == "users") && len(segs) <= 2 {
		return unsafeFolderPathf("home directory %q is not allowed as a project folder", cleaned)
	}
	for _, seg := range segs {
		if sensitiveHomeDotDirs[strings.ToLower(seg)] {
			return unsafeFolderPathf("sensitive directory %q is not allowed as a project folder", seg)
		}
	}
	return nil
}

// ValidateProjectFolderPathWithHome applies ValidateProjectFolderPath and also refuses a path
// that resolves to the target's own $HOME directory (even when $HOME is not under /home or /Users).
func ValidateProjectFolderPathWithHome(raw, targetHome string) error {
	if err := ValidateProjectFolderPath(raw); err != nil {
		return err
	}
	cleanHome := path.Clean(strings.TrimSpace(targetHome))
	if cleanHome != "" && cleanHome != "." && cleanHome != "/" {
		if path.Clean(strings.TrimSpace(raw)) == cleanHome {
			return unsafeFolderPathf("home directory %q is not allowed as a project folder", cleanHome)
		}
	}
	return ValidateNotPrivate(raw, targetHome)
}

// ValidateNotPrivate refuses a real path in one of the places that no request reads (TON-504).
func ValidateNotPrivate(real, targetHome string) error {
	if strings.HasPrefix(real, "/") && privatePlace(real, strings.TrimSpace(targetHome)) {
		return unsafeFolderPathf("%q holds sign-ins or keys", real)
	}
	return nil
}

// ValidateGitUsername allowlists an HTTPS git credential username (never leading "-", no shell
// metacharacters, no whitespace or control characters). Empty is invalid; callers supply a default first.
func ValidateGitUsername(u string) error {
	if u == "" || hasUnsafeRune(u) || !gitUsernameRe.MatchString(u) {
		return invalidf("invalid git username %q", u)
	}
	return nil
}

// ValidateEnvKey accepts POSIX environment variable names ([A-Za-z_][A-Za-z0-9_]*).
func ValidateEnvKey(k string) error {
	if !isValidEnvKey(k) || len(k) > 256 {
		return invalidf("invalid environment variable name %q", k)
	}
	return nil
}

// ValidateEnv checks every name (ValidateEnvKey) and refuses NUL in values.
func ValidateEnv(env map[string]string) error {
	for k, v := range env {
		if err := ValidateEnvKey(k); err != nil {
			return err
		}
		if strings.ContainsRune(v, 0) {
			return invalidf("environment variable %s contains a NUL byte", k)
		}
	}
	return nil
}

// validSSHDestination accepts "host" or "user@host" (an ssh_config alias is a host name).
func validSSHDestination(d string) bool {
	if hasUnsafeRune(d) || strings.HasPrefix(d, "-") {
		return false
	}
	if at := strings.LastIndex(d, "@"); at >= 0 {
		if !urlUserRe.MatchString(d[:at]) {
			return false
		}
		d = d[at+1:]
	}
	return validHost(d)
}

// validJumpHop accepts one ProxyJump hop: [user@]host[:port] or ssh://[user@]host[:port].
func validJumpHop(h string) bool {
	if strings.HasPrefix(h, "ssh://") {
		u, err := url.Parse(h)
		if err != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
		if u.User != nil {
			if _, pw := u.User.Password(); pw || !urlUserRe.MatchString(u.User.Username()) {
				return false
			}
		}
		if p := u.Port(); p != "" && !validPort(p) {
			return false
		}
		return validHost(u.Hostname())
	}
	if at := strings.LastIndex(h, "@"); at >= 0 {
		if !urlUserRe.MatchString(h[:at]) {
			return false
		}
		h = h[at+1:]
	}
	host := h
	if strings.HasPrefix(h, "[") {
		end := strings.Index(h, "]")
		if end < 0 {
			return false
		}
		host = h[:end+1]
		if rest := h[end+1:]; rest != "" {
			if !strings.HasPrefix(rest, ":") || !validPort(rest[1:]) {
				return false
			}
		}
		return validHost(host)
	}
	if i := strings.LastIndex(h, ":"); i >= 0 {
		host = h[:i]
		if !validPort(h[i+1:]) {
			return false
		}
	}
	return hostnameRe.MatchString(host) && !strings.HasPrefix(host, ".")
}

// ValidateSSHTargetConfig allowlists every SSH target field before it reaches ssh's argv.
//
// Host and HostAlias end up after "--" and also in %h of the user's own ssh_config
// (ProxyCommand, Match exec), so shell metacharacters are refused there; ProxyJump is turned by
// OpenSSH into a ProxyCommand run by /bin/sh, so each hop must be a plain [user@]host[:port].
func ValidateSSHTargetConfig(cfg *protocol.SSHTargetConfig) error {
	if cfg == nil {
		return invalidf("ssh target requires ssh configuration")
	}
	host, alias := strings.TrimSpace(cfg.Host), strings.TrimSpace(cfg.HostAlias)
	if host == "" && alias == "" {
		return invalidf("ssh target requires host or hostAlias")
	}
	if host != "" && !validSSHDestination(host) {
		return invalidf("invalid ssh host %q", cfg.Host)
	}
	if alias != "" && !validSSHDestination(alias) {
		return invalidf("invalid ssh hostAlias %q", cfg.HostAlias)
	}
	if u := strings.TrimSpace(cfg.User); u != "" && !sshUserRe.MatchString(u) {
		return invalidf("invalid ssh user %q", cfg.User)
	}
	if cfg.Port < 0 || cfg.Port > 65535 {
		return invalidf("invalid ssh port %d", cfg.Port)
	}
	if id := strings.TrimSpace(cfg.IdentityFile); id != "" {
		if err := ValidateTargetPath(id); err != nil {
			return invalidf("invalid ssh identityFile: %v", errors.Unwrap(err))
		}
	}
	if pj := strings.TrimSpace(cfg.ProxyJump); pj != "" && !strings.EqualFold(pj, "none") {
		hops := strings.Split(pj, ",")
		if len(hops) > maxProxyJumpHop {
			return invalidf("ssh proxyJump has too many hops")
		}
		for _, h := range hops {
			if !validJumpHop(h) {
				return invalidf("invalid ssh proxyJump %q", cfg.ProxyJump)
			}
		}
	}
	if err := ValidateTargetPath(strings.TrimSpace(cfg.DefaultCwd)); err != nil {
		return err
	}
	return nil
}

// ValidateDockerTargetConfig allowlists the Docker target fields that reach `docker exec` argv.
func ValidateDockerTargetConfig(cfg *protocol.DockerTargetConfig) error {
	if cfg == nil {
		return invalidf("docker target requires docker configuration")
	}
	id, name := strings.TrimSpace(cfg.ContainerID), strings.TrimSpace(cfg.ContainerName)
	if id == "" && name == "" {
		return invalidf("docker target requires containerId or containerName")
	}
	for _, c := range []string{id, name} {
		if c != "" && !dockerNameRe.MatchString(c) {
			return invalidf("invalid docker container %q", c)
		}
	}
	if u := strings.TrimSpace(cfg.User); u != "" && !dockerUserRe.MatchString(u) {
		return invalidf("invalid docker user %q", cfg.User)
	}
	if wd := strings.TrimSpace(cfg.Workdir); wd != "" {
		if err := ValidateTargetPath(wd); err != nil || !strings.HasPrefix(wd, "/") {
			return invalidf("docker workdir %q must be an absolute path", cfg.Workdir)
		}
	}
	if img := strings.TrimSpace(cfg.Image); img != "" && !dockerImageRe.MatchString(img) {
		return invalidf("invalid docker image %q", cfg.Image)
	}
	if svc := strings.TrimSpace(cfg.Service); svc != "" && !dockerNameRe.MatchString(svc) {
		return invalidf("invalid compose service %q", cfg.Service)
	}
	if err := ValidateTargetPath(strings.TrimSpace(cfg.ComposeFile)); err != nil {
		return err
	}
	return nil
}

// ValidateTargetInput checks a target as created or updated through the API.
func ValidateTargetInput(kind protocol.TargetKind, defaultCwd string, ssh *protocol.SSHTargetConfig, docker *protocol.DockerTargetConfig, env map[string]string) error {
	if err := ValidateTargetPath(strings.TrimSpace(defaultCwd)); err != nil {
		return err
	}
	if err := ValidateEnv(env); err != nil {
		return err
	}
	switch kind {
	case protocol.TargetKindSSH:
		return ValidateSSHTargetConfig(ssh)
	case protocol.TargetKindDocker:
		return ValidateDockerTargetConfig(docker)
	case protocol.TargetKindLocal, "":
		return nil
	default:
		return invalidf("unsupported target kind %q", kind)
	}
}
