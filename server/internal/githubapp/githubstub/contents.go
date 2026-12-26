package githubstub

import (
	"encoding/base64"
	"net/http"
	"sort"
	"strings"
)

// The read endpoints ton618 shows a repository with. All of them follow allowedLocked, so what a
// person sees is what GitHub would show them.
func (g *GitHub) contentRoutes(mux *http.ServeMux) {
	read := func(permission string, answer func(Repo, *http.Request) any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue("owner") + "/" + r.PathValue("name")
			g.mu.Lock()
			defer g.mu.Unlock()
			if st := g.allowedLocked(bearerOf(r), name, Read, permission); st != http.StatusOK {
				refuse(w, st)
				return
			}
			body := answer(g.repos[key(name)], r)
			if body == nil {
				refuse(w, http.StatusNotFound)
				return
			}
			reply(w, http.StatusOK, body)
		}
	}
	file := func(repo Repo, path string) any {
		text, ok := repo.Files[path]
		if !ok {
			return nil
		}
		if len(text) > 1<<20 { // as GitHub does it
			return map[string]any{"type": "file", "path": path, "size": len(text), "encoding": "none", "content": ""}
		}
		return map[string]any{"type": "file", "path": path, "size": len(text), "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(text))}
	}
	mux.HandleFunc("GET /repos/{owner}/{name}/readme", read("contents", func(repo Repo, _ *http.Request) any { return file(repo, "README.md") }))
	mux.HandleFunc("GET /repos/{owner}/{name}/contents/{path...}", read("contents", func(repo Repo, r *http.Request) any { return file(repo, r.PathValue("path")) }))
	mux.HandleFunc("GET /repos/{owner}/{name}/git/trees/{ref}", read("contents", func(repo Repo, _ *http.Request) any {
		paths := make([]string, 0, len(repo.Files))
		for p := range repo.Files {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		tree := []map[string]any{}
		for _, p := range paths {
			tree = append(tree, map[string]any{"path": p, "type": "blob", "size": len(repo.Files[p]), "sha": "sha-" + p})
		}
		return map[string]any{"tree": tree}
	}))
	mux.HandleFunc("GET /repos/{owner}/{name}/branches", read("contents", func(repo Repo, _ *http.Request) any {
		return []map[string]any{{"name": repo.DefaultBranch}, {"name": "feature"}}
	}))
	mux.HandleFunc("GET /repos/{owner}/{name}/commits", read("contents", func(repo Repo, _ *http.Request) any {
		return []map[string]any{{"sha": "0123456789abcdef", "commit": map[string]any{"message": "First commit of " + repo.FullName}}}
	}))
	mux.HandleFunc("GET /repos/{owner}/{name}/issues", read("issues", func(repo Repo, _ *http.Request) any {
		out := []map[string]any{}
		for i, title := range repo.Issues {
			out = append(out, map[string]any{"number": i + 1, "title": title, "state": "open", "html_url": "https://github.com/" + strings.ToLower(repo.FullName) + "/issues"})
		}
		return out
	}))
}
