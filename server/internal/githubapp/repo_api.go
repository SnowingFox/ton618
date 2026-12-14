package githubapp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Repository REST calls the server makes on a user's behalf (cloud-first: no gh CLI, no online
// device). Reads use a read-only installation token scoped to the one repository; writes take
// a token the caller picked (the user's own sign-in for attribution, else a write installation
// token). Tokens never leave this package except as the Authorization header to GitHub.

// PullRequest is the subset of a GitHub pull request the UI shows.
type PullRequest struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	HTMLURL     string `json:"htmlUrl"`
	State       string `json:"state"` // open | closed
	Draft       bool   `json:"draft"`
	Merged      bool   `json:"merged"`
	HeadRef     string `json:"headRef"`
	HeadSHA     string `json:"headSha"`
	BaseRef     string `json:"baseRef"`
	UpdatedAt   string `json:"updatedAt"`
	ChecksState string `json:"checksState,omitempty"` // passing | failing | pending | none ("" = not read)
	Author      string `json:"author,omitempty"`
	MergedAt    string `json:"mergedAt,omitempty"`
	ClosedAt    string `json:"closedAt,omitempty"`
}

type ghPull struct {
	Number   int    `json:"number"`
	Title    string `json:"title"`
	HTMLURL  string `json:"html_url"`
	State    string `json:"state"`
	Draft    bool   `json:"draft"`
	MergedAt string `json:"merged_at"`
	ClosedAt string `json:"closed_at"`
	Merged   bool   `json:"merged"`
	Head     struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	UpdatedAt string `json:"updated_at"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (g ghPull) toPull() PullRequest {
	return PullRequest{Number: g.Number, Title: g.Title, HTMLURL: g.HTMLURL, State: g.State, Draft: g.Draft,
		Merged: g.Merged || g.MergedAt != "", HeadRef: g.Head.Ref, HeadSHA: g.Head.SHA, BaseRef: g.Base.Ref,
		UpdatedAt: g.UpdatedAt, Author: g.User.Login, MergedAt: g.MergedAt, ClosedAt: g.ClosedAt}
}

// SplitRepo validates "owner/name".
func SplitRepo(ownerRepo string) (string, string, error) {
	owner, name, ok := strings.Cut(strings.TrimSpace(ownerRepo), "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", "", fmt.Errorf("invalid repository %q (want owner/name)", ownerRepo)
	}
	return owner, name, nil
}

func (p *Platform) repoBase(ownerRepo string) (string, error) {
	owner, name, err := SplitRepo(ownerRepo)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/repos/%s/%s", p.api, url.PathEscape(owner), url.PathEscape(name)), nil
}

// readToken is a read-only installation token for ownerRepo through the workspace's
// installations (db.ErrNotFound when none covers it).
func (p *Platform) readToken(ctx context.Context, workspaceID, ownerRepo string) (string, error) {
	t, _, err := p.RepoToken(ctx, workspaceID, ownerRepo, false)
	if err != nil {
		return "", err
	}
	return t.Value, nil
}

// RepoInfo is GET /repos/{owner}/{repo} through the workspace's installation.
func (p *Platform) RepoInfo(ctx context.Context, workspaceID, ownerRepo string) (Repo, error) {
	tok, inst, err := p.RepoToken(ctx, workspaceID, ownerRepo, false)
	if err != nil {
		return Repo{}, err
	}
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return Repo{}, err
	}
	var g ghRepo
	if err := p.call(ctx, http.MethodGet, base, bearer(tok.Value), nil, &g); err != nil {
		return Repo{}, err
	}
	return repoFrom(g, inst), nil
}

// RepoPulls lists a repository's pull requests (state open|closed|all, newest first, at most
// limit), with the checks state of up to 15 open ones.
func (p *Platform) RepoPulls(ctx context.Context, workspaceID, ownerRepo, state string, limit int) ([]PullRequest, error) {
	tok, err := p.readToken(ctx, workspaceID, ownerRepo)
	if err != nil {
		return nil, err
	}
	return p.listPulls(ctx, tok, ownerRepo, state, "", limit)
}

func (p *Platform) listPulls(ctx context.Context, token, ownerRepo, state, head string, limit int) ([]PullRequest, error) {
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return nil, err
	}
	if state == "" {
		state = "all"
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	q := url.Values{"state": {state}, "per_page": {fmt.Sprint(limit)}, "sort": {"updated"}, "direction": {"desc"}}
	if head != "" {
		q.Set("head", head)
	}
	var list []ghPull
	if err := p.call(ctx, http.MethodGet, base+"/pulls?"+q.Encode(), bearer(token), nil, &list); err != nil {
		return nil, err
	}
	out := make([]PullRequest, 0, len(list))
	for _, g := range list {
		out = append(out, g.toPull())
	}
	p.fillChecks(ctx, token, base, out, 15)
	return out, nil
}

// fillChecks reads the check runs of up to max open pull requests (best effort, in parallel).
func (p *Platform) fillChecks(ctx context.Context, token, base string, prs []PullRequest, max int) {
	var wg sync.WaitGroup
	n := 0
	for i := range prs {
		if prs[i].State != "open" || prs[i].HeadSHA == "" || n >= max {
			continue
		}
		n++
		wg.Add(1)
		go func(pr *PullRequest) {
			defer wg.Done()
			var runs struct {
				CheckRuns []struct {
					Status     string `json:"status"`
					Conclusion string `json:"conclusion"`
				} `json:"check_runs"`
			}
			if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/commits/%s/check-runs?per_page=100", base, url.PathEscape(pr.HeadSHA)), bearer(token), nil, &runs); err != nil {
				return
			}
			failing, pending, passing := false, false, false
			for _, r := range runs.CheckRuns {
				switch strings.ToLower(r.Conclusion) {
				case "failure", "timed_out", "cancelled", "action_required", "startup_failure":
					failing = true
					continue
				case "success", "neutral", "skipped":
					passing = true
					continue
				}
				if r.Status != "completed" {
					pending = true
				}
			}
			switch {
			case failing:
				pr.ChecksState = "failing"
			case pending:
				pr.ChecksState = "pending"
			case passing:
				pr.ChecksState = "passing"
			default:
				pr.ChecksState = "none"
			}
		}(&prs[i])
	}
	wg.Wait()
}

// CreatePullInput opens a pull request.
type CreatePullInput struct {
	Head  string `json:"head"`
	Base  string `json:"base"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	Draft bool   `json:"draft,omitempty"`
}

// ErrPullExists means an open pull request for the head branch already exists (Existing set).
type ErrPullExists struct{ Existing PullRequest }

func (e *ErrPullExists) Error() string {
	return fmt.Sprintf("a pull request for %s already exists: %s", e.Existing.HeadRef, e.Existing.HTMLURL)
}

// CreatePull opens a pull request with token (the caller decided whose). An already open pull
// request for the same head is returned as *ErrPullExists.
func (p *Platform) CreatePull(ctx context.Context, token, ownerRepo string, in CreatePullInput) (PullRequest, error) {
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return PullRequest{}, err
	}
	if strings.TrimSpace(in.Head) == "" || strings.TrimSpace(in.Base) == "" || strings.TrimSpace(in.Title) == "" {
		return PullRequest{}, errors.New("head, base and title are required")
	}
	var g ghPull
	err = p.call(ctx, http.MethodPost, base+"/pulls", bearer(token), map[string]any{
		"head": in.Head, "base": in.Base, "title": in.Title, "body": in.Body, "draft": in.Draft,
	}, &g)
	if IsStatus(err, http.StatusUnprocessableEntity) {
		owner, _, _ := SplitRepo(ownerRepo)
		head := in.Head
		if !strings.Contains(head, ":") {
			head = owner + ":" + head
		}
		if open, lerr := p.listPulls(ctx, token, ownerRepo, "open", head, 5); lerr == nil && len(open) > 0 {
			return PullRequest{}, &ErrPullExists{Existing: open[0]}
		}
	}
	if err != nil {
		return PullRequest{}, err
	}
	return g.toPull(), nil
}

// MergePull merges a pull request (method merge|squash|rebase) with token.
func (p *Platform) MergePull(ctx context.Context, token, ownerRepo string, number int, method string) (string, error) {
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return "", err
	}
	switch method {
	case "", "squash":
		method = "squash"
	case "merge", "rebase":
	default:
		return "", fmt.Errorf("unknown merge method %q", method)
	}
	var out struct {
		SHA    string `json:"sha"`
		Merged bool   `json:"merged"`
	}
	if err := p.call(ctx, http.MethodPut, fmt.Sprintf("%s/pulls/%d/merge", base, number), bearer(token), map[string]any{"merge_method": method}, &out); err != nil {
		return "", err
	}
	return out.SHA, nil
}

// UpdatePullBase retargets a pull request (restack after its parent landed).
func (p *Platform) UpdatePullBase(ctx context.Context, token, ownerRepo string, number int, baseRef string) (PullRequest, error) {
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return PullRequest{}, err
	}
	var g ghPull
	if err := p.call(ctx, http.MethodPatch, fmt.Sprintf("%s/pulls/%d", base, number), bearer(token), map[string]any{"base": baseRef}, &g); err != nil {
		return PullRequest{}, err
	}
	return g.toPull(), nil
}

// Issue is the subset of a GitHub issue the importer needs.
type Issue struct {
	Number    int      `json:"number"`
	Title     string   `json:"title"`
	HTMLURL   string   `json:"htmlUrl"`
	State     string   `json:"state"`
	Body      string   `json:"body"`
	Labels    []string `json:"labels"`
	UpdatedAt string   `json:"updatedAt"`
}

// RepoIssues lists issues (not pull requests) of a repository, newest activity first.
func (p *Platform) RepoIssues(ctx context.Context, workspaceID, ownerRepo, state string, limit int) ([]Issue, error) {
	tok, err := p.readToken(ctx, workspaceID, ownerRepo)
	if err != nil {
		return nil, err
	}
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return nil, err
	}
	if state == "" {
		state = "open"
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	var list []struct {
		Number      int       `json:"number"`
		Title       string    `json:"title"`
		HTMLURL     string    `json:"html_url"`
		State       string    `json:"state"`
		Body        string    `json:"body"`
		UpdatedAt   string    `json:"updated_at"`
		PullRequest *struct{} `json:"pull_request"`
		Labels      []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	q := url.Values{"state": {state}, "per_page": {fmt.Sprint(limit)}, "sort": {"updated"}}
	if err := p.call(ctx, http.MethodGet, base+"/issues?"+q.Encode(), bearer(tok), nil, &list); err != nil {
		return nil, err
	}
	out := make([]Issue, 0, len(list))
	for _, it := range list {
		if it.PullRequest != nil {
			continue
		}
		labels := make([]string, 0, len(it.Labels))
		for _, l := range it.Labels {
			labels = append(labels, l.Name)
		}
		out = append(out, Issue{Number: it.Number, Title: it.Title, HTMLURL: it.HTMLURL, State: strings.ToUpper(it.State),
			Body: it.Body, Labels: labels, UpdatedAt: it.UpdatedAt})
	}
	return out, nil
}

// Commit is one entry of a branch's history.
type Commit struct {
	SHA         string `json:"sha"`
	Subject     string `json:"subject"`
	AuthorName  string `json:"authorName"`
	AuthorEmail string `json:"authorEmail"`
	AuthoredAt  string `json:"authoredAt"`
}

// RepoCommits lists the latest commits of ref (default branch when empty).
func (p *Platform) RepoCommits(ctx context.Context, workspaceID, ownerRepo, ref string, limit int) ([]Commit, error) {
	tok, err := p.readToken(ctx, workspaceID, ownerRepo)
	if err != nil {
		return nil, err
	}
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := url.Values{"per_page": {fmt.Sprint(limit)}}
	if ref != "" {
		q.Set("sha", ref)
	}
	var list []struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
			Author  struct {
				Name  string `json:"name"`
				Email string `json:"email"`
				Date  string `json:"date"`
			} `json:"author"`
		} `json:"commit"`
	}
	if err := p.call(ctx, http.MethodGet, base+"/commits?"+q.Encode(), bearer(tok), nil, &list); err != nil {
		return nil, err
	}
	out := make([]Commit, 0, len(list))
	for _, c := range list {
		subject, _, _ := strings.Cut(c.Commit.Message, "\n")
		out = append(out, Commit{SHA: c.SHA, Subject: subject, AuthorName: c.Commit.Author.Name,
			AuthorEmail: c.Commit.Author.Email, AuthoredAt: c.Commit.Author.Date})
	}
	return out, nil
}

// RepoFile reads one file at ref (the default branch when empty). ok=false when it doesn't
// exist; content is decoded and cut at max bytes (truncated reports the cut).
func (p *Platform) RepoFile(ctx context.Context, workspaceID, ownerRepo, path, ref string, max int) (content []byte, size int64, truncated, ok bool, err error) {
	tok, err := p.readToken(ctx, workspaceID, ownerRepo)
	if err != nil {
		return nil, 0, false, false, err
	}
	return p.contents(ctx, tok, ownerRepo, "/contents/"+escapePath(path), ref, max)
}

// RepoReadme reads the repository's README (GitHub picks the file). ok=false when none.
func (p *Platform) RepoReadme(ctx context.Context, workspaceID, ownerRepo, ref string, max int) (path string, content []byte, ok bool, err error) {
	tok, err := p.readToken(ctx, workspaceID, ownerRepo)
	if err != nil {
		return "", nil, false, err
	}
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return "", nil, false, err
	}
	u := base + "/readme"
	if ref != "" {
		u += "?ref=" + url.QueryEscape(ref)
	}
	var f ghContent
	err = p.call(ctx, http.MethodGet, u, bearer(tok), nil, &f)
	if IsStatus(err, http.StatusNotFound) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	raw, _ := f.decode()
	if max > 0 && len(raw) > max {
		raw = raw[:max]
	}
	return f.Path, raw, true, nil
}

type ghContent struct {
	Type     string `json:"type"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

func (f ghContent) decode() ([]byte, error) {
	if f.Encoding != "base64" {
		return []byte(f.Content), nil
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
}

func (p *Platform) contents(ctx context.Context, token, ownerRepo, rel, ref string, max int) ([]byte, int64, bool, bool, error) {
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return nil, 0, false, false, err
	}
	u := base + rel
	if ref != "" {
		u += "?ref=" + url.QueryEscape(ref)
	}
	var f ghContent
	err = p.call(ctx, http.MethodGet, u, bearer(token), nil, &f)
	if IsStatus(err, http.StatusNotFound) {
		return nil, 0, false, false, nil
	}
	if err != nil {
		return nil, 0, false, false, err
	}
	if f.Type != "file" {
		return nil, 0, false, false, nil
	}
	raw, err := f.decode()
	if err != nil {
		return nil, 0, false, false, err
	}
	truncated := false
	if max > 0 && len(raw) > max {
		raw, truncated = raw[:max], true
	}
	return raw, f.Size, truncated, true, nil
}

func escapePath(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// RepoSlugFromURL returns "owner/name" for a github.com https/ssh/scp URL ("" otherwise).
func RepoSlugFromURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	var rest string
	switch {
	case strings.HasPrefix(low, "git@github.com:"):
		rest = s[len("git@github.com:"):]
	default:
		u, err := url.Parse(s)
		if err != nil || (u.Host != "github.com" && u.Host != "www.github.com") {
			if !strings.Contains(s, "://") && strings.Count(s, "/") == 1 {
				rest = s // owner/name
				break
			}
			return ""
		}
		rest = strings.TrimPrefix(u.Path, "/")
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	owner, name, ok := strings.Cut(rest, "/")
	if !ok || owner == "" || name == "" {
		return ""
	}
	if i := strings.Index(name, "/"); i >= 0 {
		name = name[:i]
	}
	return owner + "/" + name
}

// TreeEntry is a file of a repository tree.
type TreeEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// RepoTree lists the files of ref (recursive git tree, files only, at most limit, filtered by a
// case-insensitive substring of the path when query is set).
func (p *Platform) RepoTree(ctx context.Context, workspaceID, ownerRepo, ref, query string, limit int) ([]TreeEntry, error) {
	tok, err := p.readToken(ctx, workspaceID, ownerRepo)
	if err != nil {
		return nil, err
	}
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return nil, err
	}
	if ref == "" {
		ref = "HEAD"
	}
	var tree struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			Size int64  `json:"size"`
		} `json:"tree"`
	}
	if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/git/trees/%s?recursive=1", base, url.PathEscape(ref)), bearer(tok), nil, &tree); err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := []TreeEntry{}
	for _, e := range tree.Tree {
		if e.Type != "blob" || (q != "" && !strings.Contains(strings.ToLower(e.Path), q)) {
			continue
		}
		out = append(out, TreeEntry{Path: e.Path, Size: e.Size})
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}
