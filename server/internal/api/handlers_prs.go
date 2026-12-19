package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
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
	ghPRURLRe       = regexp.MustCompile(`(?i)^https?://github\.com/([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)/pull/(\d+)`)
	ghRemoteHTTPSRe = regexp.MustCompile(`(?i)github\.com[:/]([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)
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

type rawGHCheck struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

type rawGHPR struct {
	Number            int          `json:"number"`
	Title             string       `json:"title"`
	URL               string       `json:"url"`
	State             string       `json:"state"`
	IsDraft           bool         `json:"isDraft"`
	HeadRefName       string       `json:"headRefName"`
	BaseRefName       string       `json:"baseRefName"`
	ReviewDecision    string       `json:"reviewDecision"`
	Additions         int          `json:"additions"`
	Deletions         int          `json:"deletions"`
	UpdatedAt         string       `json:"updatedAt"`
	MergedAt          string       `json:"mergedAt"`
	ClosedAt          string       `json:"closedAt"`
	StatusCheckRollup []rawGHCheck `json:"statusCheckRollup"`
}

func deriveChecksState(checks []rawGHCheck) string {
	if len(checks) == 0 {
		return "none"
	}
	var hasFailing, hasPending, hasPassing bool
	for _, c := range checks {
		conclusion := strings.ToUpper(strings.TrimSpace(c.Conclusion))
		state := strings.ToUpper(strings.TrimSpace(c.State))
		status := strings.ToUpper(strings.TrimSpace(c.Status))

		switch conclusion {
		case "FAILURE", "ERROR", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
			hasFailing = true
			continue
		case "SUCCESS", "NEUTRAL", "SKIPPED":
			hasPassing = true
			continue
		}

		switch state {
		case "FAILURE", "ERROR", "TIMED_OUT", "CANCELLED":
			hasFailing = true
			continue
		case "PENDING", "IN_PROGRESS", "QUEUED", "EXPECTED":
			hasPending = true
			continue
		case "SUCCESS", "NEUTRAL", "SKIPPED":
			hasPassing = true
			continue
		}

		switch status {
		case "PENDING", "IN_PROGRESS", "QUEUED", "WAITING", "REQUESTED", "EXPECTED":
			hasPending = true
		}
	}
	switch {
	case hasFailing:
		return "failing"
	case hasPending:
		return "pending"
	case hasPassing:
		return "passing"
	default:
		return "none"
	}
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
			MergedAt:       ghTimestamp(it.MergedAt),
			ClosedAt:       ghTimestamp(it.ClosedAt),
			ChecksState:    deriveChecksState(it.StatusCheckRollup),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := prStateRank(out[i].State), prStateRank(out[j].State)
		if ri != rj {
			return ri < rj
		}
		return out[i].Number > out[j].Number
	})
	computePRStacks(out)
	return out, detectedRepo
}

func prStackBranchKey(fullRepo, branch string) string {
	return strings.ToLower(strings.TrimSpace(fullRepo)) + "\x00" + strings.TrimSpace(branch)
}

// computePRStacks detects stacked pull requests where one PR's baseBranch targets another PR's
// headBranch, annotating every connected stack of size >= 2 with StackID, 1-based bottom-up
// StackPosition, StackSize, and StackParentNumber.
func computePRStacks(prs []protocol.PullRequestInfo) {
	for i := range prs {
		prs[i].StackID = ""
		prs[i].StackPosition = 0
		prs[i].StackSize = 0
		prs[i].StackParentNumber = 0
	}
	if len(prs) < 2 {
		return
	}

	byHead := make(map[string]int, len(prs))
	for i := range prs {
		pr := &prs[i]
		if pr.State == protocol.PullRequestClosed || isDefaultBranchName(pr.HeadBranch) {
			continue
		}
		key := prStackBranchKey(pr.FullRepo, pr.HeadBranch)
		if prevIdx, exists := byHead[key]; exists {
			prev := &prs[prevIdx]
			ri, rj := prStateRank(pr.State), prStateRank(prev.State)
			if ri < rj || (ri == rj && pr.Number > prev.Number) {
				byHead[key] = i
			}
		} else {
			byHead[key] = i
		}
	}

	canonical := make(map[int]bool, len(byHead))
	for _, idx := range byHead {
		canonical[idx] = true
	}

	parentIdx := make(map[int]int, len(canonical))
	for idx := range canonical {
		base := strings.TrimSpace(prs[idx].BaseBranch)
		if isDefaultBranchName(base) {
			continue
		}
		baseKey := prStackBranchKey(prs[idx].FullRepo, base)
		if pIdx, ok := byHead[baseKey]; ok && pIdx != idx {
			parentIdx[idx] = pIdx
		}
	}

	type nodeInfo struct {
		rootIdx int
		depth   int
	}
	resolved := make(map[int]nodeInfo, len(canonical))
	membersByRoot := make(map[int][]int)

	for idx := range canonical {
		visited := make(map[int]bool)
		cur := idx
		depth := 0
		cyclic := false
		for {
			if visited[cur] {
				cyclic = true
				break
			}
			visited[cur] = true
			pIdx, hasParent := parentIdx[cur]
			if !hasParent {
				break
			}
			cur = pIdx
			depth++
		}
		if cyclic {
			continue
		}
		resolved[idx] = nodeInfo{rootIdx: cur, depth: depth}
		membersByRoot[cur] = append(membersByRoot[cur], idx)
	}

	for rootIdx, members := range membersByRoot {
		if len(members) < 2 {
			continue
		}
		stackID := fmt.Sprintf("stack-%d", prs[rootIdx].Number)
		stackSize := len(members)
		for _, idx := range members {
			info := resolved[idx]
			prs[idx].StackID = stackID
			prs[idx].StackPosition = info.depth + 1
			prs[idx].StackSize = stackSize
			if pIdx, ok := parentIdx[idx]; ok {
				prs[idx].StackParentNumber = prs[pIdx].Number
			}
		}
	}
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

	stdout := runGHPRList(queryCtx, execTarget, cwd, "")
	if strings.TrimSpace(stdout) == "" && fullRepo != "" {
		// Fall back to host local `gh -R owner/repo` (e.g. Docker/SSH devboxes without gh auth).
		if hostTarget, herr := s.serverHostLocalTarget(); herr == nil {
			stdout = runGHPRList(queryCtx, hostTarget, "", fullRepo)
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

const (
	ghPRFieldsFull   = "number,title,url,state,isDraft,headRefName,baseRefName,reviewDecision,additions,deletions,updatedAt,mergedAt,closedAt,statusCheckRollup"
	ghPRFieldsLegacy = "number,title,url,state,isDraft,headRefName,baseRefName,reviewDecision,additions,deletions,updatedAt"
)

// ghTimestamp drops gh's zero time ("0001-01-01T00:00:00Z" for a PR that was never merged).
func ghTimestamp(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "0001-01-01") {
		return ""
	}
	return v
}

func runGHPRList(ctx context.Context, execTarget target.ExecutionTarget, cwd, fullRepo string) string {
	buildArgs := func(fields string) []string {
		args := []string{"pr", "list"}
		if cwd == "" && fullRepo != "" {
			args = append(args, "-R", fullRepo)
		}
		return append(args, "--state", "all", "--limit", "40", "--json", fields)
	}

	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "gh",
		Args:    buildArgs(ghPRFieldsFull),
		Cwd:     cwd,
		Timeout: 7 * time.Second,
	})
	if err == nil && res != nil && res.ExitCode == 0 {
		return res.Stdout
	}
	// Gracefully retry once without statusCheckRollup for older `gh` CLI versions.
	if res != nil && res.ExitCode != 0 {
		res2, err2 := execTarget.ExecOnce(ctx, target.ExecRequest{
			Command: "gh",
			Args:    buildArgs(ghPRFieldsLegacy),
			Cwd:     cwd,
			Timeout: 7 * time.Second,
		})
		if err2 == nil && res2 != nil && res2.ExitCode == 0 {
			return res2.Stdout
		}
	}
	return ""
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
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	// The GitHub App first (server-side, no gh, no online device); GitLab / self-hosted hosts via
	// the project creator's sealed token next; the gh CLI on the project's target stays the fallback.
	if slug := projectRepoSlug(proj); slug != "" {
		if prs, aerr := s.appRepoPRs(r.Context(), proj.WorkspaceID, slug, refresh); aerr == nil {
			writeJSON(w, http.StatusOK, protocol.ProjectPullRequestsResponse{ProjectID: proj.ID, Repo: slug, PullRequests: prs})
			return
		}
	}
	if prs, repo, ok := s.nonGitHubProjectMRs(r.Context(), proj, s.callerUserID(r), refresh); ok {
		writeJSON(w, http.StatusOK, protocol.ProjectPullRequestsResponse{ProjectID: proj.ID, Repo: repo, PullRequests: prs})
		return
	}
	if isCloudProject(proj) {
		writeJSON(w, http.StatusOK, protocol.ProjectPullRequestsResponse{ProjectID: proj.ID, Repo: projectRepoSlug(proj), PullRequests: []protocol.PullRequestInfo{}})
		return
	}
	// gh on the project's device: never on a teammate's personal device (TON-126).
	if !s.callerMayAccessTarget(r, proj.TargetID) {
		writeJSON(w, http.StatusOK, protocol.ProjectPullRequestsResponse{ProjectID: proj.ID, Repo: projectRepoSlug(proj), PullRequests: []protocol.PullRequestInfo{}})
		return
	}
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
	if _, ok := s.loadRunnableThread(w, r, id); !ok {
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	thread, _, gt, cwd, err := s.threadGitContext(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}
	branch := strings.TrimSpace(thread.Branch)
	if err == nil && cwd != "" && branch == "" {
		headCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		if head, herr := gt.GitHead(headCtx, cwd); herr == nil && head != nil && head.Branch != "" {
			branch = head.Branch
		}
		cancel()
	}
	// The project's repository through the GitHub App or GitLab provider: works while the machine
	// sleeps and with no gh anywhere.
	if thread.ProjectID != "" {
		if proj, perr := s.db.GetProject(r.Context(), thread.ProjectID); perr == nil {
			if slug := projectRepoSlug(proj); slug != "" {
				if prs, aerr := s.appRepoPRs(r.Context(), proj.WorkspaceID, slug, refresh); aerr == nil {
					writeJSON(w, http.StatusOK, protocol.ThreadPullRequestsResponse{ThreadID: thread.ID, Branch: branch, Repo: slug,
						BranchPR: matchBranchPR(prs, branch), PullRequests: prs})
					return
				}
			}
			if prs, repo, ok := s.nonGitHubProjectMRs(r.Context(), proj, s.callerUserID(r), refresh); ok {
				writeJSON(w, http.StatusOK, protocol.ThreadPullRequestsResponse{ThreadID: thread.ID, Branch: branch, Repo: repo,
					BranchPR: matchBranchPR(prs, branch), PullRequests: prs})
				return
			}
		}
	}
	if err != nil {
		writeJSON(w, http.StatusOK, protocol.ThreadPullRequestsResponse{
			ThreadID:     id,
			PullRequests: []protocol.PullRequestInfo{},
		})
		return
	}
	prs, repo := s.fetchRepoPRs(r.Context(), thread.TargetID, cwd, refresh)
	writeJSON(w, http.StatusOK, protocol.ThreadPullRequestsResponse{
		ThreadID:     thread.ID,
		Branch:       branch,
		Repo:         repo,
		BranchPR:     matchBranchPR(prs, branch),
		PullRequests: prs,
	})
}

// botPRLinkKeys returns the match keys of a PR link: its normalized URL and, when known, the
// lowercased owner/repo#number.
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

// isSharedBranchName reports whether branch is a default or long-lived shared branch (develop,
// dev, staging, release, trunk) that many people push to, so a crew thread on it says nothing
// about who opened a PR from it.
func isSharedBranchName(branch string) bool {
	if isDefaultBranchName(branch) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(branch)) {
	case "develop", "development", "dev", "staging", "release", "trunk":
		return true
	default:
		return false
	}
}

// crewBranchKey keys a crew thread's head branch by its repository (owner/repo, case-insensitive).
func crewBranchKey(fullRepo, branch string) string {
	return strings.ToLower(strings.TrimSpace(fullRepo)) + "\x00" + strings.TrimSpace(branch)
}

// scopeBotPRs keeps the pull requests that belong to a bot: those whose repository and head
// branch are a crew thread's (threadsByRepoBranch, keyed by crewBranchKey; shared branches never
// match, and a PR whose repository is unknown never matches by branch) and those linked to one of
// the bot's issues (matched by URL or owner/repo#number). Kept PRs get MatchedThreadIDs and
// MatchedIssueCodes filled; input order is preserved and the input slice is not modified.
func scopeBotPRs(prs []protocol.PullRequestInfo, threadsByRepoBranch map[string][]string, linked []db.BotLinkedPR) []protocol.PullRequestInfo {
	issuesByKey := make(map[string][]string)
	for _, link := range linked {
		code := strings.TrimSpace(link.IssueCode)
		if code == "" {
			continue
		}
		for _, k := range botPRLinkKeys(link) {
			if !slices.Contains(issuesByKey[k], code) {
				issuesByKey[k] = append(issuesByKey[k], code)
			}
		}
	}

	out := make([]protocol.PullRequestInfo, 0, len(prs))
	for _, pr := range prs {
		var threadIDs []string
		if head, repo := strings.TrimSpace(pr.HeadBranch), strings.TrimSpace(pr.FullRepo); repo != "" && !isSharedBranchName(head) {
			threadIDs = threadsByRepoBranch[crewBranchKey(repo, head)]
		}
		var codes []string
		keys := []string{normalizePRURLKey(pr.URL)}
		if strings.TrimSpace(pr.FullRepo) != "" && pr.Number > 0 {
			keys = append(keys, prRepoNumberKey(pr.FullRepo, pr.Number))
		}
		for _, k := range keys {
			if k == "" {
				continue
			}
			for _, code := range issuesByKey[k] {
				if !slices.Contains(codes, code) {
					codes = append(codes, code)
				}
			}
		}
		if len(threadIDs) == 0 && len(codes) == 0 {
			continue
		}
		pr.MatchedThreadIDs = nil
		if len(threadIDs) > 0 {
			pr.MatchedThreadIDs = append([]string(nil), threadIDs...)
		}
		pr.MatchedIssueCodes = codes
		out = append(out, pr)
	}
	return out
}

// handleGetBotPRs aggregates deduplicated GitHub PRs across a bot's project and crew repositories
// and keeps only the bot's own: PRs from a crew thread's branch in that crew thread's repository
// (archived crew included) and PRs linked to the bot's issues (see scopeBotPRs). A crew thread's
// repository is its project's repo_url, else the origin of the checkout it was scanned from.
// Stacks are recomputed over the kept PRs.
func (s *Server) handleGetBotPRs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bot, ok := s.loadAccessibleBot(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	wsID := bot.WorkspaceID
	if wsID == "" {
		wsID = s.workspaceID
	}
	crew, err := s.db.ListThreads(ctx, db.ThreadFilter{
		WorkspaceID:     wsID,
		ViewerUserID:    s.callerUserID(r),
		CaptainID:       bot.ID,
		IncludeArchived: true,
		Limit:           500,
	})
	if err != nil {
		handleDBError(w, err, "list crew failed")
		return
	}
	linked, err := s.db.ListBotLinkedPRs(ctx, wsID, bot.ID)
	if err != nil {
		handleDBError(w, err, "list bot linked prs failed")
		return
	}

	const maxBotPRRoots = 8
	type repoRoot struct {
		targetID string
		cwd      string
	}
	roots := make([]repoRoot, 0, maxBotPRRoots)
	seenRoots := make(map[string]bool, maxBotPRRoots)
	// addRoot schedules a checkout for scanning and returns its key ("" when there is none).
	addRoot := func(targetID, cwd string) string {
		targetID = strings.TrimSpace(targetID)
		cwd = strings.TrimRight(strings.TrimSpace(cwd), "/")
		if targetID == "" || cwd == "" {
			return ""
		}
		key := targetID + "\x00" + cwd
		if seenRoots[key] || len(roots) >= maxBotPRRoots {
			return key
		}
		seenRoots[key] = true
		roots = append(roots, repoRoot{targetID: targetID, cwd: cwd})
		return key
	}

	projectCache := make(map[string]protocol.Project)
	getProject := func(projectID string) (protocol.Project, bool) {
		projectID = strings.TrimSpace(projectID)
		if projectID == "" {
			return protocol.Project{}, false
		}
		if p, ok := projectCache[projectID]; ok {
			return p, true
		}
		p, pErr := s.db.GetProject(ctx, projectID)
		if pErr != nil {
			return protocol.Project{}, false
		}
		projectCache[projectID] = p
		return p, true
	}

	// Bot's own project comes first.
	if proj, ok := getProject(bot.ProjectID); ok {
		addRoot(proj.TargetID, proj.Cwd)
	}

	projectRepoCache := make(map[string]string)
	projectRepo := func(projectID string) string {
		projectID = strings.TrimSpace(projectID)
		if projectID == "" {
			return ""
		}
		if repo, ok := projectRepoCache[projectID]; ok {
			return repo
		}
		repo := ""
		if info, iErr := s.db.GetProjectRepoInfo(ctx, projectID); iErr == nil {
			repo, _ = parseGitHubRepoFromURL(info.RepoURL)
			if repo == "" && strings.TrimSpace(info.RepoURL) != "" {
				if ref, perr := githost.ParseURL(info.RepoURL); perr == nil {
					repo = ref.RepoPath
				}
			}
		}
		projectRepoCache[projectID] = repo
		return repo
	}

	// Collect crew repos and each crew branch's repository (archived crew too). Archived crew
	// only contribute their project's repo: their worktrees are usually gone.
	type crewBranch struct {
		threadID, branch string
		repo             string // owner/repo from the project's repo_url
		rootKey          string // checkout it was scanned from (its origin is the fallback repo)
	}
	crewBranches := make([]crewBranch, 0, len(crew))
	for _, th := range crew {
		cb := crewBranch{threadID: th.ID, branch: strings.TrimSpace(th.Branch), repo: projectRepo(th.ProjectID)}
		if th.Archived {
			if proj, ok := getProject(th.ProjectID); ok {
				cb.rootKey = addRoot(proj.TargetID, proj.Cwd)
			}
		} else {
			effCwd := strings.TrimSpace(th.WorktreePath)
			if effCwd == "" {
				effCwd = strings.TrimSpace(th.Cwd)
			}
			if effCwd == "" && th.ProjectID != "" {
				if proj, ok := getProject(th.ProjectID); ok && (proj.TargetID == "" || proj.TargetID == th.TargetID) {
					effCwd = strings.TrimSpace(proj.Cwd)
				}
			}
			cb.rootKey = addRoot(th.TargetID, effCwd)
		}
		if !isSharedBranchName(cb.branch) {
			crewBranches = append(crewBranches, cb)
		}
	}

	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	seenPRs := make(map[string]bool)
	combined := make([]protocol.PullRequestInfo, 0)

	// Every GitHub project repository the bot and its crew work in, through the GitHub App first.
	prDedupKey := func(pr protocol.PullRequestInfo) string {
		if strings.TrimSpace(pr.FullRepo) == "" {
			return strings.TrimSpace(pr.URL)
		}
		host := strings.ToLower(strings.TrimSpace(pr.Host))
		if host == "" {
			host = "github.com"
		}
		return host + "/" + strings.ToLower(strings.TrimSpace(pr.FullRepo)) + "#" + strconv.Itoa(pr.Number)
	}
	projectGitHubSlug := func(projectID string) string {
		if proj, ok := getProject(projectID); ok {
			return projectRepoSlug(proj)
		}
		return ""
	}
	appRepos := map[string]bool{}
	addAppPRs := func(slug string) {
		key := strings.ToLower(slug)
		if slug == "" || appRepos[key] {
			return
		}
		appRepos[key] = true
		prs, aerr := s.appRepoPRs(ctx, wsID, slug, refresh)
		if aerr != nil {
			return
		}
		for _, pr := range prs {
			prKey := prDedupKey(pr)
			if !seenPRs[prKey] {
				seenPRs[prKey] = true
				combined = append(combined, pr)
			}
		}
	}
	addAppPRs(projectGitHubSlug(bot.ProjectID))
	for _, th := range crew {
		addAppPRs(projectGitHubSlug(th.ProjectID))
	}
	// Also fetch GitLab / self-hosted MRs for any non-GitHub projects the bot or crew work in.
	seenHostProjects := map[string]bool{}
	addHostProjectMRs := func(projectID string) {
		if projectID == "" || seenHostProjects[projectID] {
			return
		}
		seenHostProjects[projectID] = true
		proj, ok := getProject(projectID)
		if !ok {
			return
		}
		prs, _, handled := s.nonGitHubProjectMRs(ctx, proj, s.callerUserID(r), refresh)
		if !handled {
			return
		}
		for _, pr := range prs {
			prKey := prDedupKey(pr)
			if !seenPRs[prKey] {
				seenPRs[prKey] = true
				combined = append(combined, pr)
			}
		}
	}
	addHostProjectMRs(bot.ProjectID)
	for _, th := range crew {
		addHostProjectMRs(th.ProjectID)
	}

	rootRepo := make(map[string]string, len(roots))
	for _, root := range roots {
		// gh runs on each root's device: skip a teammate's personal device (TON-126).
		if !s.callerMayAccessTarget(r, root.targetID) {
			continue
		}
		prs, repo := s.fetchRepoPRs(ctx, root.targetID, root.cwd, refresh)
		rootRepo[root.targetID+"\x00"+root.cwd] = repo
		for _, pr := range prs {
			prKey := prDedupKey(pr)
			if seenPRs[prKey] {
				continue
			}
			seenPRs[prKey] = true
			combined = append(combined, pr)
		}
	}

	threadsByRepoBranch := make(map[string][]string, len(crewBranches))
	for _, cb := range crewBranches {
		repo := cb.repo
		if repo == "" {
			repo = rootRepo[cb.rootKey]
		}
		if repo == "" {
			continue // unknown repository: a same-named branch elsewhere is not this crew's
		}
		key := crewBranchKey(repo, cb.branch)
		threadsByRepoBranch[key] = append(threadsByRepoBranch[key], cb.threadID)
	}
	combined = scopeBotPRs(combined, threadsByRepoBranch, linked)
	sort.SliceStable(combined, func(i, j int) bool {
		ri, rj := prStateRank(combined[i].State), prStateRank(combined[j].State)
		if ri != rj {
			return ri < rj
		}
		return combined[i].Number > combined[j].Number
	})
	// Stack annotations came from each repo's full PR list; recompute them over the kept PRs
	// so no stack points at a PR that was scoped out.
	computePRStacks(combined)

	writeJSON(w, http.StatusOK, protocol.BotPullRequestsResponse{
		BotID:        bot.ID,
		PullRequests: combined,
	})
}
