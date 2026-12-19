package target

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	defaultDirListLimit = 25
	maxDirListLimit     = 100
)

// ShellPathExpr turns a target path into one safe POSIX sh word: a leading `~`, `~/`, `$HOME` or
// `$HOME/` becomes "$HOME" (expanded by the target's shell, never on the server) and everything
// else is single-quoted, so no other character is ever interpreted. A relative path that would
// start with "-" gets a "./" prefix so commands never read it as an option.
func ShellPathExpr(raw string) string {
	p := strings.TrimSpace(raw)
	switch {
	case p == "":
		return "''"
	case p == "~" || p == "~/" || p == "$HOME" || p == "$HOME/":
		return `"$HOME"`
	case strings.HasPrefix(p, "~/"):
		return `"$HOME/"` + ShellQuote(strings.TrimPrefix(p, "~/"))
	case strings.HasPrefix(p, "$HOME/"):
		return `"$HOME/"` + ShellQuote(strings.TrimPrefix(p, "$HOME/"))
	case strings.HasPrefix(p, "-"):
		return ShellQuote("./" + p)
	default:
		return ShellQuote(p)
	}
}

// shellExprForPath is ShellPathExpr (clone and branch scripts).
func shellExprForPath(raw string) string { return ShellPathExpr(raw) }

const emitDirShellFn = `emit_dir() {
  d="$1"
  [ -d "$d" ] || return
  case "$d" in
    //*) d="/${d#//}" ;;
  esac
  case "$d" in
    /) ;;
    */) d="${d%/}" ;;
  esac
  is_git=0
  branch=""
  if [ -f "$d/.git/HEAD" ]; then
    is_git=1
    IFS= read -r h < "$d/.git/HEAD" 2>/dev/null || h=""
    case "$h" in
      "ref: refs/heads/"*) branch="${h#ref: refs/heads/}" ;;
      *) branch=$(git -C "$d" rev-parse --abbrev-ref HEAD 2>/dev/null || true) ;;
    esac
  elif [ -e "$d/.git" ]; then
    is_git=1
    branch=$(git -C "$d" rev-parse --abbrev-ref HEAD 2>/dev/null || true)
  fi
  remote=""
  if [ -f "$d/.git/config" ]; then
    # origin's url from the repo config, read by the shell itself (no process per folder).
    in_origin=0
    while IFS= read -r line || [ -n "$line" ]; do
      l="${line#"${line%%[! 	]*}"}"
      case "$l" in
        "["*)
          case "$l" in '[remote "origin"]'*) in_origin=1 ;; *) in_origin=0 ;; esac ;;
        url*=*)
          if [ "$in_origin" = 1 ]; then
            remote="${l#*=}"
            remote="${remote#"${remote%%[! 	]*}"}"
            break
          fi ;;
      esac
    done < "$d/.git/config"
  elif [ "$is_git" = 1 ]; then
    remote=$(git -C "$d" config --get remote.origin.url 2>/dev/null || true)
  fi
  printf '%s\t%s\t%s\t%s\n' "$d" "$is_git" "$branch" "$remote"
}
`

// asciiCaseInsensitiveGlob builds a POSIX `case` pattern matching needle as a case-insensitive substring.
// Returns ("", false) if needle contains non-ASCII runes so callers can fall back to Go filtering.
func asciiCaseInsensitiveGlob(needle string) (string, bool) {
	if needle == "" {
		return "*", true
	}
	var sb strings.Builder
	sb.WriteByte('*')
	for i := 0; i < len(needle); i++ {
		c := needle[i]
		if c >= 0x80 {
			return "", false
		}
		switch {
		case c >= 'a' && c <= 'z':
			sb.WriteByte('[')
			sb.WriteByte(c)
			sb.WriteByte(c - 'a' + 'A')
			sb.WriteByte(']')
		case c >= 'A' && c <= 'Z':
			sb.WriteByte('[')
			sb.WriteByte(c - 'A' + 'a')
			sb.WriteByte(c)
			sb.WriteByte(']')
		case (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.':
			sb.WriteByte(c)
		default:
			sb.WriteByte('\\')
			sb.WriteByte(c)
		}
	}
	sb.WriteByte('*')
	return sb.String(), true
}

// ListDirsViaExec discovers directories for target autocomplete using a single POSIX shell invocation.
// Supports empty queries (scanning common dev roots up to depth 2, git repos first),
// path queries (`~...` or `/...`), and bare keyword searches across `$HOME/dev` and `$HOME`.
func ListDirsViaExec(
	ctx context.Context,
	execFn func(context.Context, ExecRequest) (*ExecResult, error),
	query string,
	limit int,
) ([]protocol.DirEntry, error) {
	if limit <= 0 {
		limit = defaultDirListLimit
	}
	if limit > maxDirListLimit {
		limit = maxDirListLimit
	}

	q := strings.TrimSpace(query)
	var (
		script    string
		matchText string
		isPath    bool
	)

	switch {
	case q == "":
		script = buildDefaultDirsScript()

	case q == "~" || strings.HasPrefix(q, "~/") || strings.HasPrefix(q, "/"):
		isPath = true
		parentExpr, prefix := splitPathQuery(q)
		matchText = prefix
		script = buildPathDirsScript(parentExpr, prefix)

	default:
		matchText = q
		script = buildKeywordDirsScript(q)
	}

	res, err := execFn(ctx, ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 5 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("list dirs: %w", err)
	}
	if res == nil {
		return []protocol.DirEntry{}, nil
	}

	entries := parseDirEntries(res.Stdout, matchText, isPath)
	sortDirEntries(entries, matchText)
	if len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}

func splitPathQuery(q string) (parentExpr, prefix string) {
	if q == "~" || q == "~/" {
		return `"$HOME"`, ""
	}
	if strings.HasPrefix(q, "~/") {
		rest := q[2:]
		if strings.HasSuffix(q, "/") {
			relParent := strings.TrimRight(rest, "/")
			if relParent == "" {
				return `"$HOME"`, ""
			}
			return `"$HOME/"` + ShellQuote(relParent), ""
		}
		cleanRest := path.Clean(rest)
		if cleanRest == "." || cleanRest == "" {
			return `"$HOME"`, ""
		}
		dirPart := path.Dir(cleanRest)
		basePart := path.Base(cleanRest)
		if dirPart == "." {
			return `"$HOME"`, basePart
		}
		return `"$HOME/"` + ShellQuote(dirPart), basePart
	}

	// Absolute path starting with '/'.
	if strings.HasSuffix(q, "/") {
		cleanP := path.Clean(q)
		return ShellQuote(cleanP), ""
	}
	cleanP := path.Clean(q)
	if cleanP == "/" {
		return "'/'", ""
	}
	return ShellQuote(path.Dir(cleanP)), path.Base(cleanP)
}

func buildDefaultDirsScript() string {
	return emitDirShellFn + `
count=0
scan_root() {
  r="$1"
  descend="$2"
  [ -d "$r" ] || return
  for d in "$r"/*; do
    [ -d "$d" ] || continue
    base="${d##*/}"
    case "$base" in
      .*|node_modules|vendor|Library|Applications|Movies|Music|Pictures|Public) continue ;;
    esac
    emit_dir "$d"
    count=$((count + 1))
    [ "$count" -ge 200 ] && return
    if [ "$descend" = "1" ] && [ ! -e "$d/.git" ]; then
      for sub in "$d"/*; do
        [ -d "$sub" ] || continue
        sbase="${sub##*/}"
        case "$sbase" in
          .*|node_modules|vendor) continue ;;
        esac
        emit_dir "$sub"
        count=$((count + 1))
        [ "$count" -ge 200 ] && return
      done
    fi
  done
}
for root in "$HOME/dev" "$HOME/projects" "$HOME/workspace" "$HOME/code"; do
  scan_root "$root" 1
  [ "$count" -ge 200 ] && break
done
if [ "$count" -lt 200 ]; then
  scan_root "$HOME" 0
fi
`
}

func buildPathDirsScript(parentExpr, prefix string) string {
	showHidden := strings.HasPrefix(prefix, ".")
	globPat, useCaseFilter := asciiCaseInsensitiveGlob(prefix)

	var sb strings.Builder
	sb.WriteString(emitDirShellFn)
	sb.WriteString("parent=")
	sb.WriteString(parentExpr)
	sb.WriteString("\n[ -d \"$parent\" ] || exit 0\n")
	sb.WriteString("count=0\n")
	sb.WriteString("check_one() {\n")
	sb.WriteString("  d=\"$1\"\n")
	sb.WriteString("  [ -d \"$d\" ] || return\n")
	sb.WriteString("  base=\"${d##*/}\"\n")
	sb.WriteString("  case \"$base\" in .|..) return ;; esac\n")
	if prefix != "" && useCaseFilter {
		sb.WriteString("  case \"$base\" in ")
		sb.WriteString(globPat)
		sb.WriteString(") ;;\n    *) return ;;\n  esac\n")
	}
	sb.WriteString("  emit_dir \"$d\"\n")
	sb.WriteString("  count=$((count + 1))\n")
	sb.WriteString("}\n")

	// Handle parent == "/" cleanly without producing double slashes where avoidable.
	sb.WriteString("if [ \"$parent\" = \"/\" ]; then\n")
	sb.WriteString("  for d in /*; do check_one \"$d\"; [ \"$count\" -ge 200 ] && break; done\n")
	if showHidden {
		sb.WriteString("  for d in /.*; do check_one \"$d\"; [ \"$count\" -ge 200 ] && break; done\n")
	}
	sb.WriteString("else\n")
	sb.WriteString("  for d in \"$parent\"/*; do check_one \"$d\"; [ \"$count\" -ge 200 ] && break; done\n")
	if showHidden {
		sb.WriteString("  for d in \"$parent\"/.*; do check_one \"$d\"; [ \"$count\" -ge 200 ] && break; done\n")
	}
	sb.WriteString("fi\n")
	return sb.String()
}

func buildKeywordDirsScript(keyword string) string {
	globPat, useCaseFilter := asciiCaseInsensitiveGlob(keyword)
	showHidden := strings.HasPrefix(keyword, ".")

	var sb strings.Builder
	sb.WriteString(emitDirShellFn)
	sb.WriteString("count=0\n")
	sb.WriteString("maybe_emit() {\n")
	sb.WriteString("  d=\"$1\"\n")
	sb.WriteString("  base=\"${d##*/}\"\n")
	if useCaseFilter {
		sb.WriteString("  case \"$base\" in ")
		sb.WriteString(globPat)
		sb.WriteString(") emit_dir \"$d\"; count=$((count + 1)) ;;\n  esac\n")
	} else {
		sb.WriteString("  emit_dir \"$d\"; count=$((count + 1))\n")
	}
	sb.WriteString("}\n")
	sb.WriteString("scan_kw() {\n")
	sb.WriteString("  r=\"$1\"\n")
	sb.WriteString("  [ -d \"$r\" ] || return\n")
	sb.WriteString("  for d in \"$r\"/*")
	if showHidden {
		sb.WriteString(" \"$r\"/.*")
	}
	sb.WriteString("; do\n")
	sb.WriteString("    [ -d \"$d\" ] || continue\n")
	sb.WriteString("    base=\"${d##*/}\"\n")
	sb.WriteString("    case \"$base\" in .|..|node_modules|vendor|Library|Applications|Movies|Music|Pictures|Public) continue ;; esac\n")
	sb.WriteString("    maybe_emit \"$d\"\n")
	sb.WriteString("    [ \"$count\" -ge 200 ] && return\n")
	sb.WriteString("    if [ ! -e \"$d/.git\" ]; then\n")
	sb.WriteString("      for sub in \"$d\"/*; do\n")
	sb.WriteString("        [ -d \"$sub\" ] || continue\n")
	sb.WriteString("        sbase=\"${sub##*/}\"\n")
	sb.WriteString("        case \"$sbase\" in .*|node_modules|vendor) continue ;; esac\n")
	sb.WriteString("        maybe_emit \"$sub\"\n")
	sb.WriteString("        [ \"$count\" -ge 200 ] && return\n")
	sb.WriteString("      done\n")
	sb.WriteString("    fi\n")
	sb.WriteString("  done\n")
	sb.WriteString("}\n")
	sb.WriteString("for root in \"$HOME/dev\" \"$HOME/projects\" \"$HOME/workspace\" \"$HOME/code\" \"$HOME\"; do\n")
	sb.WriteString("  scan_kw \"$root\"\n")
	sb.WriteString("  [ \"$count\" -ge 200 ] && break\n")
	sb.WriteString("done\n")
	return sb.String()
}

func parseDirEntries(stdout, matchText string, isPath bool) []protocol.DirEntry {
	lowerMatch := strings.ToLower(strings.TrimSpace(matchText))
	seen := make(map[string]bool)
	entries := make([]protocol.DirEntry, 0, 32)

	for _, rawLine := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(rawLine) == "" {
			continue
		}
		parts := strings.SplitN(rawLine, "\t", 4)
		dirPath := path.Clean(strings.TrimSpace(parts[0]))
		if dirPath == "" || dirPath == "." || seen[dirPath] {
			continue
		}
		seen[dirPath] = true

		name := path.Base(dirPath)
		if dirPath == "/" {
			name = "/"
		}
		if lowerMatch != "" {
			if !strings.Contains(strings.ToLower(name), lowerMatch) {
				if isPath || !strings.Contains(strings.ToLower(dirPath), lowerMatch) {
					continue
				}
			}
		}

		isGit := len(parts) >= 2 && strings.TrimSpace(parts[1]) == "1"
		branch := ""
		if len(parts) >= 3 {
			branch = strings.TrimSpace(parts[2])
		}

		remote := ""
		if isGit && len(parts) >= 4 {
			remote = SanitizeRemoteURL(parts[3])
		}

		entries = append(entries, protocol.DirEntry{
			Path:          dirPath,
			Name:          name,
			IsGitRepo:     isGit,
			CurrentBranch: branch,
			Branch:        branch,
			RemoteURL:     remote,
		})
	}
	return entries
}

// SanitizeRemoteURL trims a git remote and drops credentials from it: an http(s) URL loses its
// whole user part (https://user:token@host/x → https://host/x); any other scheme keeps the user
// name (ssh://git@host) but never a password. scp-like remotes (git@host:owner/repo) are kept.
func SanitizeRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\x00\n\r") {
		return ""
	}
	if !strings.Contains(s, "://") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		// Unparseable: cut anything between the scheme and an '@' before the first '/'.
		scheme, rest, _ := strings.Cut(s, "://")
		host := rest
		if i := strings.Index(rest, "/"); i >= 0 {
			host = rest[:i]
		}
		if at := strings.LastIndex(host, "@"); at >= 0 {
			rest = rest[at+1:]
		}
		return scheme + "://" + rest
	}
	if u.User != nil {
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			u.User = nil
		default:
			if _, hasPass := u.User.Password(); hasPass {
				u.User = url.User(u.User.Username())
			}
		}
	}
	return u.String()
}

func sortDirEntries(entries []protocol.DirEntry, matchText string) {
	lowerMatch := strings.ToLower(strings.TrimSpace(matchText))
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if lowerMatch != "" {
			aName := strings.ToLower(a.Name)
			bName := strings.ToLower(b.Name)
			aExact := aName == lowerMatch
			bExact := bName == lowerMatch
			if aExact != bExact {
				return aExact
			}
			aPrefix := strings.HasPrefix(aName, lowerMatch)
			bPrefix := strings.HasPrefix(bName, lowerMatch)
			if aPrefix != bPrefix {
				return aPrefix
			}
		}
		if a.IsGitRepo != b.IsGitRepo {
			return a.IsGitRepo
		}
		aDepth := strings.Count(a.Path, "/")
		bDepth := strings.Count(b.Path, "/")
		if aDepth != bDepth {
			return aDepth < bDepth
		}
		return strings.ToLower(a.Path) < strings.ToLower(b.Path)
	})
}

// ListBranchesViaExec discovers the current branch and recently committed local/origin branches for cwd.
func ListBranchesViaExec(
	ctx context.Context,
	execFn func(context.Context, ExecRequest) (*ExecResult, error),
	cwd string,
) (*protocol.BranchList, error) {
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		return nil, errors.New("cwd is required")
	}

	dirExpr := shellExprForPath(dir)
	script := fmt.Sprintf(`dir=%s
[ -d "$dir" ] || exit 0
cur=$(git -C "$dir" rev-parse --abbrev-ref HEAD 2>/dev/null || git -C "$dir" symbolic-ref --short HEAD 2>/dev/null) || exit 0
printf '__CUR__\t%%s\n' "$cur"
git -C "$dir" for-each-ref --sort=-committerdate --format='%%(refname)' refs/heads refs/remotes/origin 2>/dev/null || true
`, dirExpr)

	res, err := execFn(ctx, ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("list branches: %w", err)
	}
	if res == nil || strings.TrimSpace(res.Stdout) == "" {
		return &protocol.BranchList{
			Current:  "",
			Branches: []string{},
		}, nil
	}

	return ParseBranchRefs(res.Stdout), nil
}

// ParseBranchRefs parses ListBranchesViaExec output: a `__CUR__\t<branch>` line, then full
// refnames (refs/heads/*, refs/remotes/origin/*) newest first. Remote branches that also
// exist locally are folded into the local entry.
func ParseBranchRefs(out string) *protocol.BranchList {
	var current string
	local := make([]string, 0, 16)
	localSeen := make(map[string]bool)
	var remote []string
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "__CUR__\t") {
			current = strings.TrimSpace(strings.TrimPrefix(line, "__CUR__\t"))
			continue
		}
		switch {
		case strings.HasPrefix(line, "refs/heads/"):
			b := strings.TrimPrefix(line, "refs/heads/")
			if b != "" && !localSeen[b] {
				localSeen[b] = true
				local = append(local, b)
			}
		case strings.HasPrefix(line, "refs/remotes/origin/"):
			b := strings.TrimPrefix(line, "refs/remotes/origin/")
			if b != "" && b != "HEAD" {
				remote = append(remote, b)
			}
		default:
			// Older output (short names): treat as local.
			b := strings.TrimPrefix(line, "origin/")
			if b != "" && b != "HEAD" && b != "origin" && !localSeen[b] {
				localSeen[b] = true
				local = append(local, b)
			}
		}
	}
	if current != "" && current != "HEAD" && !localSeen[current] {
		localSeen[current] = true
		local = append([]string{current}, local...)
	}
	remoteOnly := make([]string, 0, len(remote))
	remoteSeen := make(map[string]bool)
	for _, b := range remote {
		if localSeen[b] || remoteSeen[b] {
			continue
		}
		remoteSeen[b] = true
		remoteOnly = append(remoteOnly, b)
	}
	list := &protocol.BranchList{Current: current, Branches: local}
	if len(remoteOnly) > 0 {
		list.RemoteBranches = remoteOnly
	}
	return list
}

// RepoNameFromURL derives a filesystem-friendly repository name from an HTTPS or SSH git URL.
func RepoNameFromURL(repoURL string) string {
	u := strings.TrimSpace(repoURL)
	u = strings.TrimRight(u, "/")
	u = strings.TrimSuffix(u, ".git")
	if idx := strings.LastIndexAny(u, "/:"); idx >= 0 && idx+1 < len(u) {
		u = u[idx+1:]
	}
	u = strings.TrimSpace(u)
	if u == "" || u == "." || u == ".." {
		return "repo"
	}
	return u
}

// CloneRepo clones repoURL into destDir on execTarget (or reuses destDir cleanly if destDir/.git already exists).
func CloneRepo(ctx context.Context, execTarget ExecutionTarget, repoURL, destDir, branch string) (string, error) {
	if execTarget == nil {
		return "", errors.New("execution target is required")
	}
	return CloneRepoViaExec(ctx, execTarget.ExecOnce, repoURL, destDir, branch)
}

// CloneRepoViaExec clones repoURL into destDir via execFn, reusing destDir if destDir/.git already exists.
func CloneRepoViaExec(
	ctx context.Context,
	execFn func(context.Context, ExecRequest) (*ExecResult, error),
	repoURL, destDir, branch string,
) (string, error) {
	repoURL, branch, destDir, err := validateCloneArgs(repoURL, branch, destDir)
	if err != nil {
		return "", err
	}

	destExpr := shellExprForPath(destDir)
	branchFlag := ""
	if branch != "" {
		branchFlag = " --branch " + ShellQuote(branch)
	}

	script := fmt.Sprintf(`dest=%s
if [ -e "$dest/.git" ]; then
  cd -- "$dest" && pwd -P
  exit 0
fi
if [ -e "$dest" ]; then
  echo "destination exists and is not a git repository: $dest" >&2
  exit 2
fi
mkdir -p -- "$(dirname -- "$dest")"
GIT_ALLOW_PROTOCOL=%s git clone%s -- %s "$dest" >/dev/null && cd -- "$dest" && pwd -P
`, destExpr, GitAllowProtocol, branchFlag, ShellQuote(repoURL))

	res, err := execFn(ctx, ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 120 * time.Second,
	})
	if err != nil {
		return "", fmt.Errorf("git clone: %w", err)
	}
	if res == nil {
		return "", errors.New("git clone returned empty result")
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("git clone failed with exit code %d", res.ExitCode)
		}
		return "", errors.New(msg)
	}

	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	if len(lines) > 0 {
		if resolved := strings.TrimSpace(lines[len(lines)-1]); resolved != "" {
			return resolved, nil
		}
	}
	return destDir, nil
}

// CloneRepoWithToken clones repoURL like CloneRepo, authenticating with a short-lived GitHub token
// (username "x-access-token") for this one clone.
func CloneRepoWithToken(ctx context.Context, execTarget ExecutionTarget, repoURL, destDir, branch, token string) (string, error) {
	return CloneRepoWithCredential(ctx, execTarget, repoURL, destDir, branch, "x-access-token", token)
}

// CloneRepoWithCredential clones repoURL like CloneRepo, authenticating with username + token
// for this one clone (e.g. "x-access-token" for GitHub, "oauth2" for GitLab). The token travels
// on stdin (never argv, the environment of `docker exec`, the remote URL or a git config file):
// the script reads it into a shell variable that only a one-shot credential helper reads, and
// the helper chain is reset (`-c credential.helper=`) so the target's own helpers (osxkeychain,
// store) neither see nor persist it. origin stays the plain URL; later fetches use whatever
// credentials the target has.
func CloneRepoWithCredential(ctx context.Context, execTarget ExecutionTarget, repoURL, destDir, branch, username, token string) (string, error) {
	if execTarget == nil {
		return "", errors.New("execution target is required")
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, "\n\r") {
		return "", errors.New("invalid clone token")
	}
	user := strings.TrimSpace(username)
	if user == "" {
		user = "x-access-token"
	}
	if err := ValidateGitUsername(user); err != nil {
		return "", err
	}
	return cloneRepoScript(ctx, execTarget.ExecOnce, repoURL, destDir, branch, user, []byte(token+"\n"))
}

func cloneRepoScript(
	ctx context.Context,
	execFn func(context.Context, ExecRequest) (*ExecResult, error),
	repoURL, destDir, branch, username string,
	tokenStdin []byte,
) (string, error) {
	repoURL, branch, destDir, err := validateCloneArgs(repoURL, branch, destDir)
	if err != nil {
		return "", err
	}
	branchFlag := ""
	if branch != "" {
		branchFlag = " --branch " + ShellQuote(branch)
	}
	user := strings.TrimSpace(username)
	if user == "" {
		user = "x-access-token"
	}
	if err := ValidateGitUsername(user); err != nil {
		return "", err
	}
	// The helper answers only `get`; the token never leaves this shell process tree.
	helper := fmt.Sprintf(`!f() { test "$1" = get || exit 0; printf 'username=%%s\n' %s; printf 'password=%%s\n' "$TON618_CLONE_TOKEN"; }; f`, ShellQuote(user))
	script := fmt.Sprintf(`IFS= read -r TON618_CLONE_TOKEN || exit 3
export TON618_CLONE_TOKEN
dest=%s
if [ -e "$dest/.git" ]; then
  cd -- "$dest" && pwd -P
  exit 0
fi
if [ -e "$dest" ]; then
  echo "destination exists and is not a git repository: $dest" >&2
  exit 2
fi
mkdir -p -- "$(dirname -- "$dest")"
GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=%s git -c credential.helper= -c credential.helper=%s clone%s -- %s "$dest" >/dev/null && cd -- "$dest" && pwd -P
`, shellExprForPath(destDir), GitAllowProtocol, ShellQuote(helper), branchFlag, ShellQuote(repoURL))

	res, err := execFn(ctx, ExecRequest{Command: script, Shell: true, Stdin: tokenStdin, Timeout: 120 * time.Second})
	if err != nil {
		return "", fmt.Errorf("git clone: %w", err)
	}
	if res == nil {
		return "", errors.New("git clone returned empty result")
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("git clone failed with exit code %d", res.ExitCode)
		}
		return "", errors.New(msg)
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	if resolved := strings.TrimSpace(lines[len(lines)-1]); resolved != "" {
		return resolved, nil
	}
	return destDir, nil
}

// validateCloneArgs is the shared last check before any `git clone` script is built: the source
// (ValidateCloneSource), the branch (ValidateBranchName) and the destination (ValidateTargetPath;
// the workbench default when empty).
func validateCloneArgs(repoURL, branch, destDir string) (string, string, string, error) {
	repoURL = strings.TrimSpace(repoURL)
	if err := ValidateCloneSource(repoURL); err != nil {
		return "", "", "", err
	}
	branch = strings.TrimSpace(branch)
	if branch != "" && ValidateBranchName(branch) != nil {
		return "", "", "", fmt.Errorf("%w: invalid branch %q", ErrInvalidInput, branch)
	}
	destDir = strings.TrimSpace(destDir)
	if destDir == "" {
		destDir = protocol.WorkbenchPathForRepo(repoURL, "")
	}
	if err := ValidateTargetPath(destDir); err != nil {
		return "", "", "", fmt.Errorf("clone destination: %w", err)
	}
	return repoURL, branch, destDir, nil
}
