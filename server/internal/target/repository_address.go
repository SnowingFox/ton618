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

// repositoryAddress is where git goes, as long as that is on the host of the plain address: a rule there changes the way, a port
// or the name of an organisation. On another host it is a server in between, and the plain address counts. But not when the
// plain one names no host, only a short form that a person made up ("gh:owner/name"), and not when the rule leads to GitHub,
// which is never a server in between. What a rule adds to sign in is no part of the address.
func repositoryAddress(plain, rewritten string) string {
	if plain == "" && !strings.ContainsAny(rewritten, "/:") { // git says "origin" for an origin without an address
		return ""
	}
	if host, to := addressHost(plain), addressHost(rewritten); rewritten == "" || host != "" && to != host && to != "github.com" {
		return plain
	}
	if rewritten != plain {
		return SanitizeRemoteURL(rewritten)
	}
	return plain
}

// addressHost is the host of an address, "" when it names none. "gh:owner/name" looks like one of ssh, but a real host has a dot.
func addressHost(address string) string {
	if scheme, _, ok := strings.Cut(address, "://"); ok {
		switch strings.ToLower(scheme) {
		case "https", "http", "ssh", "git", "git+ssh", "ssh+git":
			if u, err := url.Parse(address); err == nil {
				return strings.ToLower(u.Hostname())
			}
		}
		return ""
	}
	host, _, ok := strings.Cut(address, ":")
	host = host[strings.LastIndex(host, "@")+1:]
	if !ok || strings.Contains(host, "/") || !strings.Contains(host, ".") {
		return ""
	}
	return strings.ToLower(host)
}

// OriginAddress is the address of the repository that the checkout at dir belongs to, "" when it has none or tgt doesn't answer.
func OriginAddress(ctx context.Context, tgt ExecutionTarget, dir string) string {
	res, err := tgt.ExecOnce(ctx, ExecRequest{Command: RemoteAddressShellFn + "remote_address . origin", Shell: true, Cwd: dir, Timeout: 3 * time.Second})
	if err != nil || res == nil || res.ExitCode != 0 {
		return ""
	}
	return ParseRemoteAddress(res.Stdout)
}
