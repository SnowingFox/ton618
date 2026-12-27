package api

import (
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// botPRLinkKeys returns the match keys of a PR/MR link: its normalized URL and, when known, the
// lowercased owner/repo#number (supporting both GitHub PR and GitLab MR URLs).
func botPRLinkKeys(link db.BotLinkedPR) []string {
	keys := make([]string, 0, 3)
	if u := normalizePRURLKey(link.PRURL); u != "" {
		keys = append(keys, u)
	}
	if repo := strings.TrimSpace(link.Repo); strings.Contains(repo, "/") && link.PRNumber > 0 {
		keys = append(keys, prRepoNumberKey(repo, link.PRNumber))
	}
	if m := ghPRURLRe.FindStringSubmatch(strings.TrimSpace(link.PRURL)); len(m) >= 4 {
		if n, err := strconv.Atoi(m[3]); err == nil && n > 0 {
			keys = append(keys, prRepoNumberKey(m[1]+"/"+m[2], n))
		}
	} else if ref, ok := githost.ParseChangeRequestURL(link.PRURL); ok {
		keys = append(keys, prRepoNumberKey(ref.RepoPath, ref.Number))
	}
	return keys
}

func normalizePRURLKey(u string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(u), "/"))
}

func prRepoNumberKey(fullRepo string, number int) string {
	return strings.ToLower(strings.TrimSpace(fullRepo)) + "#" + strconv.Itoa(number)
}

// prDedupKey identifies a PR/MR uniquely across hosts ("github.com/acme/api#1" vs "gitlab.com/acme/api#1").
func prDedupKey(pr protocol.PullRequestInfo) string {
	if strings.TrimSpace(pr.FullRepo) == "" {
		return strings.TrimSpace(pr.URL)
	}
	host := strings.ToLower(strings.TrimSpace(pr.Host))
	if host == "" {
		host = "github.com"
	}
	return host + "/" + strings.ToLower(strings.TrimSpace(pr.FullRepo)) + "#" + strconv.Itoa(pr.Number)
}

// repoPathFromRemoteURL extracts the repository path from either a GitHub or non-GitHub remote URL.
func repoPathFromRemoteURL(raw string) string {
	if repo, _ := parseGitHubRepoFromURL(raw); repo != "" {
		return repo
	}
	if ref, err := githost.ParseURL(raw); err == nil {
		return ref.RepoPath
	}
	return ""
}
