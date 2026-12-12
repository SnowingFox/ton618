package protocol

import (
	"regexp"
	"strings"
)

// MachineWorkspaceRoot is where cloud machines keep project checkouts.
const MachineWorkspaceRoot = "/workspace"

var checkoutSlugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// checkoutSlug turns raw into a directory name: kept as is when already a valid slug,
// otherwise lowercased with spaces and slashes as dashes ("" when nothing usable is left).
func checkoutSlug(raw string) string {
	s := strings.TrimSpace(raw)
	if checkoutSlugRe.MatchString(s) {
		return s
	}
	var out strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			out.WriteRune(r)
		} else if r == ' ' || r == '/' {
			out.WriteByte('-')
		}
		if out.Len() >= 64 {
			break
		}
	}
	res := strings.Trim(out.String(), "-._")
	if !checkoutSlugRe.MatchString(res) {
		return ""
	}
	return res
}

// repoNameFromURL is the last path segment of a git URL without ".git".
func repoNameFromURL(repoURL string) string {
	s := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(repoURL), "/"), ".git")
	if i := strings.LastIndexAny(s, "/:"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// MachineCheckoutName is the directory a project is checked out to on a cloud machine
// (under MachineWorkspaceRoot): the project name, else its repo name, else its id.
func MachineCheckoutName(p Project) string {
	if n := checkoutSlug(p.Name); n != "" {
		return n
	}
	if repo := strings.TrimSpace(p.RepoURL); repo != "" {
		if n := checkoutSlug(repoNameFromURL(repo)); n != "" {
			return n
		}
	}
	if n := checkoutSlug(p.ID); n != "" {
		return n
	}
	return "project"
}

// MachineCheckoutPathFor is the absolute checkout path of p on a cloud machine.
func MachineCheckoutPathFor(p Project) string {
	return MachineWorkspaceRoot + "/" + MachineCheckoutName(p)
}
