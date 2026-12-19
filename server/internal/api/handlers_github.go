package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/ghcli"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

var ghSlugRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// resolveHostLocalTarget returns a local target on the node a user request names (?nodeId=),
// for running the caller's own `gh`. TON-114: the node must be one the caller may use (their
// workspace; a personal device only its owner's). Without a node id: the server's default
// node in local mode, and no node at all in jwt mode, never another tenant's daemon.
func (s *Server) resolveHostLocalTarget(r *http.Request, nodeID string) (target.ExecutionTarget, error) {
	rt, ok := s.resolveCallerNode(r, nodeID)
	if !ok {
		return nil, fmt.Errorf("no device is online; connect GitHub in Settings → Integrations → GitHub instead")
	}
	return rt.Target(protocol.ExecutionTarget{
		ID:   rt.Info().ID,
		Kind: protocol.TargetKindLocal,
	})
}

// serverHostLocalTarget is the server's own host (the embedded local node) for a `gh`
// fallback that no request names a node for. Local mode only: in jwt mode the host is the
// operator's machine and any other node belongs to some tenant (TON-114 / TON-119).
func (s *Server) serverHostLocalTarget() (target.ExecutionTarget, error) {
	if s.cfg.AuthMode == "jwt" {
		return nil, fmt.Errorf("no host gh in multi-tenant mode")
	}
	rt, ok := s.resolveNodeRuntime("")
	if !ok {
		return nil, fmt.Errorf("no device is online")
	}
	return rt.Target(protocol.ExecutionTarget{ID: rt.Info().ID, Kind: protocol.TargetKindLocal})
}

func (s *Server) handleGitHubStatus(w http.ResponseWriter, r *http.Request) {
	// The GitHub App integration wins when the workspace linked an installation: repositories
	// come from installation tokens, not a node's gh login.
	if s.github != nil && s.db != nil && s.github.HasLiveInstallations(r.Context(), s.callerWorkspaceID(r)) {
		st := protocol.GitHubStatus{Available: true, Installed: true, Authenticated: true, Source: "app"}
		if conn, _ := s.github.UserConnectionStatus(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r)); conn != nil {
			st.Login, st.Username = conn.Login, conn.Login
		} else if rows, err := s.db.ListGitHubInstallations(r.Context(), s.callerWorkspaceID(r)); err == nil {
			if accts := sortedInstallationAccounts(rows); len(accts) > 0 {
				st.Login, st.Username = accts[0], accts[0]
			}
		}
		writeJSON(w, http.StatusOK, st)
		return
	}
	hostTarget, err := s.resolveHostLocalTarget(r, r.URL.Query().Get("nodeId"))
	if err != nil {
		// Cloud-first: with no device the answer is "connect the GitHub App", never a CLI.
		writeJSON(w, http.StatusOK, protocol.GitHubStatus{Available: false, Source: "app", Error: "GitHub isn't connected"})
		return
	}

	status := ghcli.ProbeStatus(r.Context(), hostTarget)
	writeJSON(w, http.StatusOK, status)
}

func firstLine(s string) string { return ghcli.FirstLine(s) }

func (s *Server) handleListGitHubRepos(w http.ResponseWriter, r *http.Request) {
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

	// Prefer the GitHub App integration (installation tokens, scoped to the caller's
	// workspace); fall back to the node's gh CLI when the workspace linked no installation.
	if repos, ok, err := s.integrationRepos(r); ok {
		if err != nil {
			writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
			return
		}
		list := filterIntegrationRepos(repos, q, limit)
		out := make([]protocol.GitHubRepo, 0, len(list))
		for _, repo := range list {
			out = append(out, repo.GitHubRepo)
		}
		writeJSON(w, http.StatusOK, out)
		return
	}

	hostTarget, err := s.resolveHostLocalTarget(r, r.URL.Query().Get("nodeId"))
	if err != nil {
		writeError(w, http.StatusConflict, "github_app_missing", "Connect GitHub to list your repositories.")
		return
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
	if !ghSlugRe.MatchString(owner) || !ghSlugRe.MatchString(repo) || strings.Trim(owner, ".") == "" || strings.Trim(repo, ".") == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid repository owner or name")
		return
	}

	// A repository a linked installation covers: list branches with an installation token.
	if s.github != nil && s.db != nil && s.github.HasLiveInstallations(r.Context(), s.callerWorkspaceID(r)) {
		def, branches, err := s.github.RepoBranches(r.Context(), s.callerWorkspaceID(r), owner+"/"+repo)
		if err == nil {
			writeJSON(w, http.StatusOK, protocol.BranchList{Current: def, DefaultBranch: def, Branches: branches})
			return
		}
		if !errors.Is(err, db.ErrNotFound) && !githubapp.IsStatus(err, http.StatusNotFound, http.StatusUnprocessableEntity) {
			writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
			return
		}
	}

	hostTarget, err := s.resolveHostLocalTarget(r, r.URL.Query().Get("nodeId"))
	if err != nil {
		writeError(w, http.StatusConflict, "github_app_missing", "Add "+owner+"/"+repo+" to the galaxia GitHub App to list its branches.")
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
