package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

var (
	ghAuthLoginRe = regexp.MustCompile(`(?i)Logged in to\s+\S+\s+(?:account|as)\s+([^\s()]+)`)
	ghSlugRe      = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func (s *Server) resolveHostLocalTarget(nodeID string) (target.ExecutionTarget, error) {
	rt, ok := s.resolveNodeRuntime(nodeID)
	if !ok {
		return nil, fmt.Errorf("host node is offline")
	}
	return rt.Target(protocol.ExecutionTarget{
		ID:   rt.Info().ID,
		Kind: protocol.TargetKindLocal,
	})
}

func (s *Server) handleGitHubStatus(w http.ResponseWriter, r *http.Request) {
	hostTarget, err := s.resolveHostLocalTarget(strings.TrimSpace(r.URL.Query().Get("nodeId")))
	if err != nil {
		writeJSON(w, http.StatusOK, protocol.GitHubStatus{
			Available: false,
			Error:     err.Error(),
		})
		return
	}

	status := probeGitHubStatus(r.Context(), hostTarget)
	writeJSON(w, http.StatusOK, status)
}

func probeGitHubStatus(ctx context.Context, hostTarget target.ExecutionTarget) protocol.GitHubStatus {
	res, err := hostTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "gh",
		Args:    []string{"auth", "status"},
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return protocol.GitHubStatus{
			Available:     false,
			Installed:     false,
			Authenticated: false,
			Error:         "gh CLI unavailable: " + err.Error(),
		}
	}
	combined := strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
	if res.ExitCode != 0 {
		errMsg := combined
		if errMsg == "" {
			errMsg = fmt.Sprintf("gh auth status exited with status %d", res.ExitCode)
		}
		return protocol.GitHubStatus{
			Available:     false,
			Installed:     true,
			Authenticated: false,
			Error:         firstLine(errMsg),
		}
	}

	login := parseGHAuthLogin(combined)
	if login == "" {
		if userRes, uerr := hostTarget.ExecOnce(ctx, target.ExecRequest{
			Command: "gh",
			Args:    []string{"api", "user", "--jq", ".login"},
			Timeout: 6 * time.Second,
		}); uerr == nil && userRes != nil && userRes.ExitCode == 0 {
			login = strings.TrimSpace(strings.Split(userRes.Stdout, "\n")[0])
		}
	}

	return protocol.GitHubStatus{
		Available:     true,
		Installed:     true,
		Authenticated: true,
		Login:         login,
		Username:      login,
	}
}

func parseGHAuthLogin(output string) string {
	if m := ghAuthLoginRe.FindStringSubmatch(output); len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func firstLine(s string) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func (s *Server) handleListGitHubRepos(w http.ResponseWriter, r *http.Request) {
	hostTarget, err := s.resolveHostLocalTarget(strings.TrimSpace(r.URL.Query().Get("nodeId")))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", err.Error())
		return
	}

	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	limit := 40
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	fetchLimit := 60
	if limit > fetchLimit {
		fetchLimit = limit
	}

	res, err := hostTarget.ExecOnce(r.Context(), target.ExecRequest{
		Command: "gh",
		Args: []string{
			"repo", "list",
			"--limit", strconv.Itoa(fetchLimit),
			"--json", "nameWithOwner,name,owner,description,defaultBranchRef,isPrivate,url,sshUrl,updatedAt",
		},
		Timeout: 15 * time.Second,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "github_error", err.Error())
		return
	}
	if res == nil || res.ExitCode != 0 {
		msg := "gh repo list failed"
		if res != nil && strings.TrimSpace(res.Stderr) != "" {
			msg = firstLine(res.Stderr)
		}
		writeError(w, http.StatusBadGateway, "github_error", msg)
		return
	}

	var rawRepos []struct {
		NameWithOwner string `json:"nameWithOwner"`
		Name          string `json:"name"`
		Owner         struct {
			Login string `json:"login"`
		} `json:"owner"`
		Description      string `json:"description"`
		DefaultBranchRef *struct {
			Name string `json:"name"`
		} `json:"defaultBranchRef"`
		IsPrivate bool   `json:"isPrivate"`
		URL       string `json:"url"`
		SSHURL    string `json:"sshUrl"`
		UpdatedAt string `json:"updatedAt"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &rawRepos); err != nil {
		writeError(w, http.StatusBadGateway, "github_parse_error", err.Error())
		return
	}

	out := make([]protocol.GitHubRepo, 0, min(len(rawRepos), limit))
	for _, rr := range rawRepos {
		owner := strings.TrimSpace(rr.Owner.Login)
		if owner == "" && strings.Contains(rr.NameWithOwner, "/") {
			owner = strings.SplitN(rr.NameWithOwner, "/", 2)[0]
		}
		defaultBranch := ""
		if rr.DefaultBranchRef != nil {
			defaultBranch = strings.TrimSpace(rr.DefaultBranchRef.Name)
		}
		cloneURL := rr.URL
		if cloneURL != "" && !strings.HasSuffix(cloneURL, ".git") {
			cloneURL += ".git"
		}
		repo := protocol.GitHubRepo{
			NameWithOwner: rr.NameWithOwner,
			FullName:      rr.NameWithOwner,
			Name:          rr.Name,
			Owner:         owner,
			Description:   rr.Description,
			DefaultBranch: defaultBranch,
			IsPrivate:     rr.IsPrivate,
			Private:       rr.IsPrivate,
			URL:           rr.URL,
			CloneURL:      cloneURL,
			HTMLURL:       rr.URL,
			SSHURL:        rr.SSHURL,
			UpdatedAt:     rr.UpdatedAt,
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(repo.NameWithOwner), q) &&
				!strings.Contains(strings.ToLower(repo.Description), q) &&
				!strings.Contains(strings.ToLower(repo.Name), q) {
				continue
			}
		}
		out = append(out, repo)
		if len(out) >= limit {
			break
		}
	}

	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListGitHubRepoBranches(w http.ResponseWriter, r *http.Request) {
	owner := strings.TrimSpace(chi.URLParam(r, "owner"))
	repo := strings.TrimSpace(chi.URLParam(r, "repo"))
	if !ghSlugRe.MatchString(owner) || !ghSlugRe.MatchString(repo) {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid repository owner or name")
		return
	}

	hostTarget, err := s.resolveHostLocalTarget(strings.TrimSpace(r.URL.Query().Get("nodeId")))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", err.Error())
		return
	}

	repoEndpoint := fmt.Sprintf("repos/%s/%s", owner, repo)
	branchesEndpoint := fmt.Sprintf("repos/%s/%s/branches?per_page=100", owner, repo)

	script := fmt.Sprintf(
		`def=$(gh api %s --jq '.default_branch // ""' 2>/dev/null || true)
printf '__CUR__\t%%s\n' "$def"
gh api %s --jq '.[].name'`,
		target.ShellQuote(repoEndpoint),
		target.ShellQuote(branchesEndpoint),
	)

	res, err := hostTarget.ExecOnce(r.Context(), target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 15 * time.Second,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "github_error", err.Error())
		return
	}
	if res == nil || res.ExitCode != 0 {
		msg := "gh api branches failed"
		if res != nil && strings.TrimSpace(res.Stderr) != "" {
			msg = firstLine(res.Stderr)
		}
		writeError(w, http.StatusBadGateway, "github_error", msg)
		return
	}

	var current string
	seen := make(map[string]bool)
	branches := make([]string, 0, 16)
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "__CUR__\t") {
			current = strings.TrimSpace(strings.TrimPrefix(line, "__CUR__\t"))
			continue
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		branches = append(branches, line)
	}

	// Ensure default branch is listed first when present.
	if current != "" {
		if seen[current] {
			reordered := make([]string, 0, len(branches))
			reordered = append(reordered, current)
			for _, b := range branches {
				if b != current {
					reordered = append(reordered, b)
				}
			}
			branches = reordered
		} else {
			branches = append([]string{current}, branches...)
		}
	} else if len(branches) > 0 {
		current = branches[0]
	}

	writeJSON(w, http.StatusOK, protocol.BranchList{
		Current:       current,
		DefaultBranch: current,
		Branches:      branches,
	})
}
