package target

import (
	"context"
	"net/url"
	"strings"
	"time"
)

// Which repository a checkout belongs to is what its config says. "git remote get-url" answers another question: where git goes,
// after the insteadOf rules of that computer. A rule can lead through another server, which has no such repository (TON-572).

// RemoteAddressShellFn defines remote_address <dir> <remote>: one line for ParseRemoteAddress. A remote can have several
// addresses, and git fetches from the first.
const RemoteAddressShellFn = `remote_address() {
  printf '%s\t%s\n' "$(git -C "$1" config --get-all "remote.$2.url" 2>/dev/null | head -n 1)" "$(git -C "$1" remote get-url "$2" 2>/dev/null | head -n 1)"
}
`

// ParseRemoteAddress reads a line of remote_address: the address of the repository, "" when there is none. It can contain
// credentials (SanitizeRemoteURL).
func ParseRemoteAddress(line string) string {
	plain, rewritten, _ := strings.Cut(strings.Trim(line, "\r\n"), "\t")
	return repositoryAddress(strings.TrimSpace(plain), strings.TrimSpace(rewritten))
}

// repositoryAddress is the plain address, unless only the rewritten one names the repository: the plain one is a short form that
// a person made up ("gh:owner/name"), or the rule leads to GitHub, which is never a server in between, or to another path on the
// same host (an organisation with a new name). A rule that adds a token or goes through ssh changes nothing about which
// repository it is.
func repositoryAddress(plain, rewritten string) string {
	if rewritten == "" || plain == "" && !strings.ContainsAny(rewritten, "/:") { // git says "origin" for an origin without an address
		return plain
	}
	host, path := hostAndPath(plain)
	toHost, toPath := hostAndPath(rewritten)
	if host == "" || host != toHost && toHost == "github.com" || host == toHost && !strings.EqualFold(path, toPath) {
		return rewritten
	}
	return plain
}

// hostAndPath splits an address, host is "" when it names none. "gh:owner/name" looks like one of ssh, but a real host has a dot.
func hostAndPath(address string) (host, path string) {
	if scheme, _, ok := strings.Cut(address, "://"); ok {
		switch strings.ToLower(scheme) {
		case "https", "http", "ssh", "git", "git+ssh", "ssh+git":
			if u, err := url.Parse(address); err == nil {
				host, path = u.Hostname(), u.Path
			}
		}
	} else if before, after, ok := strings.Cut(address, ":"); ok && !strings.Contains(before, "/") {
		if before = before[strings.LastIndex(before, "@")+1:]; strings.Contains(before, ".") {
			host, path = before, after
		}
	}
	return strings.ToLower(host), strings.TrimSuffix(strings.Trim(path, "/"), ".git")
}

// OriginAddress is the address of the repository that the checkout at dir belongs to, "" when it has none or tgt doesn't answer.
func OriginAddress(ctx context.Context, tgt ExecutionTarget, dir string) string {
	res, err := tgt.ExecOnce(ctx, ExecRequest{Command: RemoteAddressShellFn + "remote_address . origin", Shell: true, Cwd: dir, Timeout: 3 * time.Second})
	if err != nil || res == nil || res.ExitCode != 0 {
		return ""
	}
	return ParseRemoteAddress(res.Stdout)
}
