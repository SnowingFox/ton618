package githost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

type glMergeRequest struct {
	IID            int    `json:"iid"`
	Title          string `json:"title"`
	WebURL         string `json:"web_url"`
	State          string `json:"state"` // opened | closed | merged | locked
	Draft          bool   `json:"draft"`
	WorkInProgress bool   `json:"work_in_progress"`
	SourceBranch   string `json:"source_branch"`
	TargetBranch   string `json:"target_branch"`
	SHA            string `json:"sha"`
	UpdatedAt      string `json:"updated_at"`
	MergedAt       string `json:"merged_at"`
	ClosedAt       string `json:"closed_at"`
	Author         struct {
		Username string `json:"username"`
	} `json:"author"`
	HeadPipeline *struct {
		Status string `json:"status"`
	} `json:"head_pipeline"`
}

func (m glMergeRequest) toChangeRequest(ref RepoRef, secret string) ChangeRequest {
	state := "open"
	merged := false
	switch strings.ToLower(strings.TrimSpace(m.State)) {
	case "merged":
		state = "merged"
		merged = true
	case "closed":
		state = "closed"
	case "opened":
		state = "open"
	}
	if m.MergedAt != "" {
		merged = true
		state = "merged"
	}
	draft := m.Draft || m.WorkInProgress || hasDraftTitlePrefix(m.Title)
	checks := "none"
	if m.HeadPipeline != nil {
		checks = mapGitLabPipelineStatus(m.HeadPipeline.Status)
	}
	return ChangeRequest{
		Number:      m.IID,
		HostKind:    HostGitLab,
		Host:        ref.Host,
		Kind:        "mr",
		RepoPath:    ref.RepoPath,
		RepoName:    ref.Name,
		Title:       redactSecret(strings.TrimSpace(m.Title), secret),
		HTMLURL:     redactSecret(m.WebURL, secret),
		State:       state,
		Draft:       draft,
		Merged:      merged,
		HeadRef:     redactSecret(m.SourceBranch, secret),
		HeadSHA:     redactSecret(m.SHA, secret),
		BaseRef:     redactSecret(m.TargetBranch, secret),
		UpdatedAt:   redactSecret(m.UpdatedAt, secret),
		ChecksState: checks,
		Author:      redactSecret(m.Author.Username, secret),
		MergedAt:    redactSecret(m.MergedAt, secret),
		ClosedAt:    redactSecret(m.ClosedAt, secret),
	}
}

func mapGitLabPipelineStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success":
		return "passing"
	case "failed", "canceled", "cancelled":
		return "failing"
	case "running", "pending", "created", "preparing", "waiting_for_resource", "scheduled":
		return "pending"
	default:
		return "none"
	}
}

func hasDraftTitlePrefix(title string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	return strings.HasPrefix(t, "draft:") || strings.HasPrefix(t, "[draft]") ||
		strings.HasPrefix(t, "wip:") || strings.HasPrefix(t, "[wip]")
}

func (g *GitLabProvider) ListChangeRequests(ctx context.Context, ref RepoRef, auth AuthContext, opts ListCROptions) ([]ChangeRequest, error) {
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, false)
	if err != nil {
		return nil, err
	}
	state := mapStateToGitLab(opts.State)
	limit := opts.Limit
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	q := url.Values{
		"state":    {state},
		"per_page": {fmt.Sprint(limit)},
		"order_by": {"updated_at"},
		"sort":     {"desc"},
	}
	endpoint := g.projectEndpoint(ref) + "/merge_requests?" + q.Encode()
	var list []glMergeRequest
	if err := g.callJSON(ctx, ref.Host, http.MethodGet, endpoint, tok, kind, nil, &list); err != nil {
		return nil, err
	}
	out := make([]ChangeRequest, 0, len(list))
	for _, m := range list {
		out = append(out, m.toChangeRequest(ref, tok))
	}
	g.fillMRPipelines(ctx, ref, tok, kind, out, 10)
	return out, nil
}

// fillMRPipelines fetches the latest pipeline status for up to max open MRs in parallel (best
// effort), because GitLab's list endpoint omits head_pipeline on many versions.
func (g *GitLabProvider) fillMRPipelines(ctx context.Context, ref RepoRef, tok string, kind TokenKind, mrs []ChangeRequest, max int) {
	var wg sync.WaitGroup
	n := 0
	for i := range mrs {
		if mrs[i].State != "open" || mrs[i].ChecksState != "none" || n >= max {
			continue
		}
		n++
		wg.Add(1)
		go func(cr *ChangeRequest) {
			defer wg.Done()
			var pipes []struct {
				Status string `json:"status"`
			}
			ep := fmt.Sprintf("%s/merge_requests/%d/pipelines?per_page=1", g.projectEndpoint(ref), cr.Number)
			if err := g.callJSON(ctx, ref.Host, http.MethodGet, ep, tok, kind, nil, &pipes); err != nil || len(pipes) == 0 {
				return
			}
			cr.ChecksState = mapGitLabPipelineStatus(pipes[0].Status)
		}(&mrs[i])
	}
	wg.Wait()
}

func (g *GitLabProvider) CreateChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, in CreateCRInput) (ChangeRequest, error) {
	auth.Write = true
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, true)
	if err != nil {
		return ChangeRequest{}, err
	}
	head := strings.TrimSpace(in.Head)
	base := strings.TrimSpace(in.Base)
	title := strings.TrimSpace(in.Title)
	if head == "" || base == "" || title == "" {
		return ChangeRequest{}, errors.New("head, base and title are required")
	}
	// GitLab marks draft MRs via a "Draft: " title prefix (there is no draft boolean on POST).
	if in.Draft && !hasDraftTitlePrefix(title) {
		title = "Draft: " + title
	}
	body := map[string]any{
		"source_branch": head,
		"target_branch": base,
		"title":         title,
		"description":   in.Body,
	}
	var created glMergeRequest
	ep := g.projectEndpoint(ref) + "/merge_requests"
	err = g.callJSON(ctx, ref.Host, http.MethodPost, ep, tok, kind, body, &created)
	if IsAPIStatus(err, http.StatusConflict) {
		// GitLab returns 409 Conflict when an open MR already exists for source_branch.
		q := url.Values{"state": {"opened"}, "source_branch": {head}, "per_page": {"5"}}
		var open []glMergeRequest
		if lerr := g.callJSON(ctx, ref.Host, http.MethodGet, ep+"?"+q.Encode(), tok, kind, nil, &open); lerr == nil && len(open) > 0 {
			return ChangeRequest{}, &ErrChangeRequestExists{Existing: open[0].toChangeRequest(ref, tok)}
		}
	}
	if err != nil {
		return ChangeRequest{}, err
	}
	return created.toChangeRequest(ref, tok), nil
}

func (g *GitLabProvider) MergeChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, number int, method string) (string, error) {
	auth.Write = true
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, true)
	if err != nil {
		return "", err
	}
	payload := map[string]any{}
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "", "squash":
		payload["squash"] = true
	case "merge":
		payload["squash"] = false
	case "rebase":
		// GitLab API v4 merges via fast-forward/merge; squash=false preserves linear commits when FF-only is configured.
		payload["squash"] = false
	default:
		return "", fmt.Errorf("unknown merge method %q", method)
	}
	var out struct {
		MergeCommitSHA  string `json:"merge_commit_sha"`
		SquashCommitSHA string `json:"squash_commit_sha"`
		SHA             string `json:"sha"`
	}
	ep := fmt.Sprintf("%s/merge_requests/%d/merge", g.projectEndpoint(ref), number)
	if err := g.callJSON(ctx, ref.Host, http.MethodPut, ep, tok, kind, payload, &out); err != nil {
		return "", err
	}
	if out.MergeCommitSHA != "" {
		return redactSecret(out.MergeCommitSHA, tok), nil
	}
	if out.SquashCommitSHA != "" {
		return redactSecret(out.SquashCommitSHA, tok), nil
	}
	return redactSecret(out.SHA, tok), nil
}

func (g *GitLabProvider) UpdateChangeRequestBase(ctx context.Context, ref RepoRef, auth AuthContext, number int, baseRef string) (ChangeRequest, error) {
	auth.Write = true
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, true)
	if err != nil {
		return ChangeRequest{}, err
	}
	var updated glMergeRequest
	ep := fmt.Sprintf("%s/merge_requests/%d", g.projectEndpoint(ref), number)
	if err := g.callJSON(ctx, ref.Host, http.MethodPut, ep, tok, kind, map[string]any{"target_branch": strings.TrimSpace(baseRef)}, &updated); err != nil {
		return ChangeRequest{}, err
	}
	return updated.toChangeRequest(ref, tok), nil
}

func mapStateToGitLab(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "open", "opened":
		return "opened"
	case "closed":
		return "closed"
	case "merged":
		return "merged"
	default:
		return "all"
	}
}
