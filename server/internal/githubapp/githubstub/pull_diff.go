package githubstub

import (
	"net/http"
	"strconv"
)

// PullDiff is what the REST API tells of one pull request.
type PullDiff struct {
	State, HeadSHA   string // State: open | closed
	Merged           bool
	Title            string
	Count            int              // changed_files (0 = len(Files))
	Files            []map[string]any // as GitHub lists them
	CheckRuns        []map[string]any
	Statuses         []map[string]any
	ChecksAreRefused bool // GitHub refuses to list the check runs
}

// SetPullDiff sets what GitHub tells of a pull request.
func (g *GitHub) SetPullDiff(repo string, number int, d PullDiff) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.diffs == nil {
		g.diffs = map[string]PullDiff{}
	}
	g.diffs[key(repo)+"#"+strconv.Itoa(number)] = d
}

func pageOf(r *http.Request, list []map[string]any) []map[string]any {
	size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	from := min(max(page-1, 0)*size, len(list))
	return append([]map[string]any{}, list[from:min(from+size, len(list))]...)
}

func (g *GitHub) pullDiffRoutes(mux *http.ServeMux) {
	read := func(permission string, answer func(repo string, r *http.Request) any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue("owner") + "/" + r.PathValue("name")
			g.mu.Lock()
			defer g.mu.Unlock()
			if st := g.allowedLocked(bearerOf(r), name, Read, permission); st != http.StatusOK {
				refuse(w, st)
				return
			}
			switch body := answer(key(name), r).(type) {
			case nil:
				refuse(w, http.StatusNotFound)
			case int:
				refuse(w, body)
			default:
				reply(w, http.StatusOK, body)
			}
		}
	}
	ofCommit := func(repo, sha string) (PullDiff, bool) {
		for at, d := range g.diffs {
			if d.HeadSHA == sha && len(at) > len(repo) && at[:len(repo)+1] == repo+"#" {
				return d, true
			}
		}
		return PullDiff{}, false
	}
	mux.HandleFunc("GET /repos/{owner}/{name}/pulls/{number}", read("pull_requests", func(repo string, r *http.Request) any {
		d, ok := g.diffs[repo+"#"+r.PathValue("number")]
		if !ok {
			return nil
		}
		n, _ := strconv.Atoi(r.PathValue("number"))
		return map[string]any{"number": n, "title": d.Title, "state": d.State, "merged": d.Merged, "changed_files": max(d.Count, len(d.Files)),
			"html_url": "https://github.com/" + repo + "/pull/" + r.PathValue("number"), "head": map[string]any{"ref": "feat/x", "sha": d.HeadSHA}, "base": map[string]any{"ref": "main"},
			"user": map[string]any{"login": "ada-gh"}}
	}))
	mux.HandleFunc("GET /repos/{owner}/{name}/pulls/{number}/files", read("pull_requests", func(repo string, r *http.Request) any {
		d, ok := g.diffs[repo+"#"+r.PathValue("number")]
		if !ok {
			return nil
		}
		return pageOf(r, d.Files)
	}))
	mux.HandleFunc("GET /repos/{owner}/{name}/commits/{sha}/check-runs", read("checks", func(repo string, r *http.Request) any {
		d, ok := ofCommit(repo, r.PathValue("sha"))
		if !ok {
			return nil
		}
		if d.ChecksAreRefused {
			return http.StatusForbidden
		}
		return map[string]any{"total_count": len(d.CheckRuns), "check_runs": pageOf(r, d.CheckRuns)}
	}))
	mux.HandleFunc("GET /repos/{owner}/{name}/commits/{sha}/status", read("statuses", func(repo string, r *http.Request) any {
		d, ok := ofCommit(repo, r.PathValue("sha"))
		if !ok {
			return nil
		}
		return map[string]any{"total_count": len(d.Statuses), "statuses": pageOf(r, d.Statuses)}
	}))
}
