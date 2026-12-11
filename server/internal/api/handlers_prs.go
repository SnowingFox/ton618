package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	prCacheTTL         = 60 * time.Second
	prCacheNegativeTTL = 120 * time.Second
)

type prCacheEntry struct {
	repo      string
	prs       []protocol.PullRequestInfo
	expiresAt time.Time
}

var (
	ghPRURLRe        = regexp.MustCompile(`(?i)^https?://github\.com/([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)/pull/(\d+)`)
	ghRemoteHTTPSRe  = regexp.MustCompile(`(?i)github\.com[:/]([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)
)

// parseGitHubRepoFromURL extracts "owner/repo" and "repo" from a GitHub PR or git remote URL.
func parseGitHubRepoFromURL(raw string) (fullRepo, shortRepo string) {
	trimmed := strings.TrimSpace(raw)
	if m := ghPRURLRe.FindStringSubmatch(trimmed); len(m) >= 3 {
		return m[1] + "/" + m[2], m[2]
	}
	if m := ghRemoteHTTPSRe.FindStringSubmatch(trimmed); len(m) >= 3 {
		return m[1] + "/" + m[2], m[2]
	}
	return "", ""
}

type rawGHPR struct {
	Number         int    `json:"number"`
	Title          string `json:"title"`
	URL            string `json:"url"`
	State          string `json:"state"`
	IsDraft        bool   `json:"isDraft"`
	HeadRefName    string `json:"headRefName"`
	BaseRefName    string `json:"baseRefName"`
	ReviewDecision string `json:"reviewDecision"`
	Additions      int    `json:"additions"`
	Deletions      int    `json:"deletions"`
	UpdatedAt      string `json:"updatedAt"`
}

func normalizePullRequestState(rawState string, isDraft bool) protocol.PullRequestState {
	switch strings.ToUpper(strings.TrimSpace(rawState)) {
	case "OPEN":
		if isDraft {
			return protocol.PullRequestDraft
		}
		return protocol.PullRequestOpen
	case "MERGED":
		return protocol.PullRequestMerged
	case "CLOSED":
		return protocol.PullRequestClosed
	default:
		if isDraft {
			return protocol.PullRequestDraft
		}
		return protocol.PullRequestOpen
	}
}

func prStateRank(s protocol.PullRequestState) int {
	switch s {
	case protocol.PullRequestOpen:
		return 0
	case protocol.PullRequestDraft:
		return 1
	case protocol.PullRequestMerged:
		return 2
	case protocol.PullRequestClosed:
		return 3
	default:
		return 4
	}
}

func parseGHPRListJSON(raw []byte, fallbackRepo string) ([]protocol.PullRequestInfo, string) {
	var items []rawGHPR
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fallbackRepo
	}
	detectedRepo := fallbackRepo
	out := make([]protocol.PullRequestInfo, 0, len(items))
	for _, it := range items {
		if it.Number <= 0 || strings.TrimSpace(it.URL) == "" {
			continue
		}
		fullRepo, shortRepo := parseGitHubRepoFromURL(it.URL)
		if fullRepo == "" && detectedRepo != "" {
			fullRepo = detectedRepo
			if idx := strings.LastIndex(detectedRepo, "/"); idx >= 0 {
				shortRepo = detectedRepo[idx+1:]
			} else {
				shortRepo = detectedRepo
			}
		}
		if detectedRepo == "" && fullRepo != "" {
			detectedRepo = fullRepo
		}
		out = append(out, protocol.PullRequestInfo{
			Number:         it.Number,
			Repo:           shortRepo,
			FullRepo:       fullRepo,
			Title:          strings.TrimSpace(it.Title),
			URL:            strings.TrimSpace(it.URL),
			State:          normalizePullRequestState(it.State, it.IsDraft),
			IsDraft:        it.IsDraft,
			HeadBranch:     strings.TrimSpace(it.HeadRefName),
			BaseBranch:     strings.TrimSpace(it.BaseRefName),
			ReviewDecision: strings.TrimSpace(it.ReviewDecision),
			Additions:      it.Additions,
			Deletions:      it.Deletions,
			UpdatedAt:      strings.TrimSpace(it.UpdatedAt),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := prStateRank(out[i].State), prStateRank(out[j].State)
		if ri != rj {
			return ri < rj
		}
		return out[i].Number > out[j].Number
	})
	return out, detectedRepo
}

func isDefaultBranchName(branch string) bool {
	switch strings.ToLower(strings.TrimSpace(branch)) {
	case "", "main", "master", "head":
		return true
	default:
		return false
	}
}

// matchBranchPR picks the best PR whose head branch matches branch (skipping default branches).
func matchBranchPR(prs []protocol.PullRequestInfo, branch string) *protocol.PullRequestInfo {
	b := strings.TrimSpace(branch)
	if isDefaultBranchName(b) {
		return nil
	}
	var best *protocol.PullRequestInfo
	for i := range prs {
		pr := &prs[i]
		if pr.HeadBranch != b {
			continue
		}
		if best == nil {
			best = pr
			continue
		}
		ri, rj := prStateRank(pr.State), prStateRank(best.State)
		if ri < rj || (ri == rj && pr.Number > best.Number) {
			best = pr
		}
	}
	if best == nil {
		return nil
	}
	cp := *best
	return &cp
}

func (s *Server) fetchRepoPRs(ctx context.Context, targetID, cwd string, refresh bool) ([]protocol.PullRequestInfo, string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return []protocol.PullRequestInfo{}, ""
	}
	cacheKey := targetID + "\x00" + cwd
	now := time.Now()
	if !refresh {
		s.prCacheMu.RLock()
		if entry, ok := s.prCache[cacheKey]; ok && now.Before(entry.expiresAt) {
			prs := append([]protocol.PullRequestInfo(nil), entry.prs...)
			repo := entry.repo
			s.prCacheMu.RUnlock()
			return prs, repo
		}
		s.prCacheMu.RUnlock()
	}

	_, execTarget, err := s.execTargetFor(ctx, targetID)
	if err != nil {
		return []protocol.PullRequestInfo{}, ""
	}

	queryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	// Canonicalize worktrees to the primary repo root so all worktrees share one cache entry.
	repoKey := cacheKey
	if head, herr := target.Git(execTarget).GitHead(queryCtx, cwd); herr == nil && head != nil {
		if !head.IsRepo {
			s.storePRCache(cacheKey, "", nil, prCacheNegativeTTL)
			return []protocol.PullRequestInfo{}, ""
		}
		if head.RepoRoot != "" {
			repoKey = targetID + "\x00" + head.RepoRoot
			if !refresh && repoKey != cacheKey {
				s.prCacheMu.RLock()
				if entry, ok := s.prCache[repoKey]; ok && now.Before(entry.expiresAt) {
					prs := append([]protocol.PullRequestInfo(nil), entry.prs...)
					repo := entry.repo
					s.prCacheMu.RUnlock()
					s.storePRCache(cacheKey, repo, prs, time.Until(entry.expiresAt))
					return prs, repo
				}
				s.prCacheMu.RUnlock()
			}
		}
	}

	// Determine GitHub owner/repo from origin remote so we can also fall back to host `gh`.
	fullRepo := ""
	if remRes, rerr := execTarget.ExecOnce(queryCtx, target.ExecRequest{
		Command: "git",
		Args:    []string{"remote", "get-url", "origin"},
		Cwd:     cwd,
		Timeout: 3 * time.Second,
	}); rerr == nil && remRes != nil && remRes.ExitCode == 0 {
		fullRepo, _ = parseGitHubRepoFromURL(remRes.Stdout)
	}

	ghArgs := []string{
		"pr", "list",
		"--state", "all",
		"--limit", "40",
		"--json", "number,title,url,state,isDraft,headRefName,baseRefName,reviewDecision,additions,deletions,updatedAt",
	}

	var stdout string
	res, execErr := execTarget.ExecOnce(queryCtx, target.ExecRequest{
		Command: "gh",
		Args:    ghArgs,
		Cwd:     cwd,
		Timeout: 7 * time.Second,
	})
	if execErr == nil && res != nil && res.ExitCode == 0 {
		stdout = res.Stdout
	} else if fullRepo != "" {
		// Fall back to host local `gh -R owner/repo` (e.g. Docker/SSH devboxes without gh auth).
		if hostTarget, herr := s.resolveHostLocalTarget(""); herr == nil {
			hostArgs := append([]string{"pr", "list", "-R", fullRepo}, ghArgs[2:]...)
			if hres, herr2 := hostTarget.ExecOnce(queryCtx, target.ExecRequest{
				Command: "gh",
				Args:    hostArgs,
				Timeout: 7 * time.Second,
			}); herr2 == nil && hres != nil && hres.ExitCode == 0 {
				stdout = hres.Stdout
			}
		}
	}

	if strings.TrimSpace(stdout) == "" {
		s.storePRCache(cacheKey, fullRepo, nil, prCacheNegativeTTL)
		if repoKey != cacheKey {
			s.storePRCache(repoKey, fullRepo, nil, prCacheNegativeTTL)
		}
		return []protocol.PullRequestInfo{}, fullRepo
	}

	prs, detectedRepo := parseGHPRListJSON([]byte(stdout), fullRepo)
	if prs == nil {
		prs = []protocol.PullRequestInfo{}
	}
	s.storePRCache(cacheKey, detectedRepo, prs, prCacheTTL)
	if repoKey != cacheKey {
		s.storePRCache(repoKey, detectedRepo, prs, prCacheTTL)
	}
	return prs, detectedRepo
}

func (s *Server) storePRCache(key, repo string, prs []protocol.PullRequestInfo, ttl time.Duration) {
	if ttl <= 0 {
		ttl = prCacheTTL
	}
	s.prCacheMu.Lock()
	if s.prCache == nil {
		s.prCache = make(map[string]prCacheEntry)
	}
	s.prCache[key] = prCacheEntry{
		repo:      repo,
		prs:       append([]protocol.PullRequestInfo(nil), prs...),
		expiresAt: time.Now().Add(ttl),
	}
	s.prCacheMu.Unlock()
}

// handleListProjectPRs returns cached GitHub PRs for a project's git repository.
func (s *Server) handleListProjectPRs(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	proj, err := s.db.GetProject(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	prs, repo := s.fetchRepoPRs(r.Context(), proj.TargetID, proj.Cwd, refresh)
	writeJSON(w, http.StatusOK, protocol.ProjectPullRequestsResponse{
		ProjectID:    proj.ID,
		Repo:         repo,
		PullRequests: prs,
	})
}

// handleGetThreadPRs returns the PR matching a thread's active branch plus recent repo PRs.
func (s *Server) handleGetThreadPRs(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	thread, _, gt, cwd, err := s.threadGitContext(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
			return
		}
		writeJSON(w, http.StatusOK, protocol.ThreadPullRequestsResponse{
			ThreadID:     id,
			PullRequests: []protocol.PullRequestInfo{},
		})
		return
	}
	branch := strings.TrimSpace(thread.Branch)
	if cwd != "" && branch == "" {
		headCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		if head, herr := gt.GitHead(headCtx, cwd); herr == nil && head != nil && head.Branch != "" {
			branch = head.Branch
		}
		cancel()
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	prs, repo := s.fetchRepoPRs(r.Context(), thread.TargetID, cwd, refresh)
	writeJSON(w, http.StatusOK, protocol.ThreadPullRequestsResponse{
		ThreadID:     thread.ID,
		Branch:       branch,
		Repo:         repo,
		BranchPR:     matchBranchPR(prs, branch),
		PullRequests: prs,
	})
}
