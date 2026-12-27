package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// knownPullsTime is how long after a list ran out it is still shown while the host is asked again.
const knownPullsTime = 12 * time.Hour

// knownPulls is the list last stored under key, however old. fresh is false when it ran out, or when there is none.
func (s *Server) knownPulls(key string) (entry prCacheEntry, fresh bool) {
	s.prCacheMu.RLock()
	defer s.prCacheMu.RUnlock()
	entry = s.prCache[key]
	if time.Since(entry.expiresAt) > knownPullsTime {
		return prCacheEntry{}, false
	}
	entry.prs = append([]protocol.PullRequestInfo(nil), entry.prs...)
	return entry, time.Now().Before(entry.expiresAt)
}

// pullRead is a list on its way from the host. An older read can end after a newer one was refused (dropPullLists).
type pullRead struct {
	key              string
	dropped, refused bool
}

func (s *Server) startPullRead(key string) *pullRead {
	read := &pullRead{key: key}
	s.prCacheMu.Lock()
	defer s.prCacheMu.Unlock()
	s.prReads[read] = struct{}{}
	return read
}

func (s *Server) endPullRead(read *pullRead) {
	s.prCacheMu.Lock()
	defer s.prCacheMu.Unlock()
	delete(s.prReads, read)
}

// keepPulls stores what was read, unless its list was dropped meanwhile. It is false when nobody may see it any more.
func (s *Server) keepPulls(read *pullRead, list pullList) bool {
	s.prCacheMu.Lock()
	defer s.prCacheMu.Unlock()
	if !read.dropped {
		s.prCache[read.key] = prCacheEntry{repo: list.Repo, prs: append([]protocol.PullRequestInfo(nil), list.Pulls...), expiresAt: time.Now().Add(prCacheTTL)}
	}
	return !read.refused
}

// pullsRefused reports whether the host said no. No answer, also because nobody waited for it, says nothing.
func pullsRefused(err error) bool {
	return !gitHostAway(err) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled)
}

// repoRoot is a checkout on a computer.
type repoRoot struct{ targetID, cwd string }

func (r repoRoot) key() string { return r.targetID + "\x00" + r.cwd }

// pullsOfCrew lists the pull requests of a captain's projects and of its crew's checkouts, each once, projects first. repos
// names the repository of each checkout by its key. With known=1 no host, program or computer is asked: stale says that
// something is old or not known.
func (s *Server) pullsOfCrew(r *http.Request, projects []protocol.Project, roots []repoRoot) (pulls []protocol.PullRequestInfo, repos map[string]string, missing []string, stale bool) {
	q, auth, person := r.URL.Query(), s.listAuth(r), s.requestGitPerson(r)
	refresh := parseBoolQuery(q, "refresh")
	var ofProjects []protocol.PullRequestInfo
	ofRoots := make([][]protocol.PullRequestInfo, len(roots))
	repos = make(map[string]string, len(roots))
	if parseBoolQuery(q, "known") && !refresh {
		for _, proj := range oncePerRepository(projects) {
			entry, fresh := s.knownProjectPulls(r.Context(), proj, auth)
			ofProjects, stale = append(ofProjects, entry.prs...), stale || !fresh
		}
		for i, root := range roots {
			if !s.mayUseGitLogin(r.Context(), root.targetID, person) {
				continue
			}
			entry, fresh := s.knownPulls(root.key())
			ofRoots[i], repos[root.key()], stale = entry.prs, entry.repo, stale || !fresh
		}
	} else {
		done := make(chan struct{})
		go func() {
			defer close(done)
			ofProjects, missing = s.pullsOfProjects(r.Context(), projects, auth, refresh)
		}()
		for i, root := range roots { // One after another: checkouts of one repository share the first one's list.
			ofRoots[i], repos[root.key()] = s.fetchRepoPRs(r.Context(), person, root.targetID, root.cwd, refresh)
		}
		<-done
	}
	pulls = make([]protocol.PullRequestInfo, 0, len(ofProjects))
	seen := make(map[string]bool, len(ofProjects))
	for _, list := range append([][]protocol.PullRequestInfo{ofProjects}, ofRoots...) {
		for _, pr := range list {
			if key := prDedupKey(pr); !seen[key] {
				seen[key] = true
				pulls = append(pulls, pr)
			}
		}
	}
	return pulls, repos, missing, stale
}

// knownProjectPulls is what the person of auth last saw of a project's repository.
func (s *Server) knownProjectPulls(ctx context.Context, proj protocol.Project, auth githost.AuthContext) (entry prCacheEntry, fresh bool) {
	reg := s.gitHostRegistry()
	auth.WorkspaceID = proj.WorkspaceID
	ref, _, err := reg.Resolve(ctx, strings.TrimSpace(proj.RepoURL), auth)
	if err != nil {
		return prCacheEntry{}, false
	}
	account, err := reg.Account(ctx, auth, ref)
	if err != nil {
		return prCacheEntry{}, false
	}
	return s.knownPulls(pullListKey(auth, account, ref))
}
