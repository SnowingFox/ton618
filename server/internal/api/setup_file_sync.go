package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// setupSynced remembers for a minute which projects were looked at, and for whom.
var setupSynced = &ttlCache{ttl: time.Minute, m: map[string]ttlEntry{}}

// SyncSetupFile brings a project's environment up to the .ton618/setup.json on its branch, read as the person that ctx acts for
// (TON-610). It never stops anything: without an answer in time, or with a file that has a mistake, the environment stays as it
// is, and "Sync" on the project's page says why.
func (s *Server) SyncSetupFile(ctx context.Context, proj protocol.Project) {
	if s.envs == nil || !s.hasGitHub() || strings.TrimSpace(proj.RepoURL) == "" {
		return
	}
	key := proj.ID + "\x00" + gitperson.From(ctx)
	if _, ok := setupSynced.get(key); ok {
		return
	}
	setupSynced.put(key, nil)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if _, err := s.envs.SyncProject(ctx, proj.ID, setupReader{s: s, workspaceID: proj.WorkspaceID}); err != nil && !errors.Is(err, envs.ErrNotFound) {
		log.Printf("environment of project %s: read the setup file: %s", proj.ID, errkind.Of(err))
	}
}

// setupReader reads setup files from GitHub with the access of one person.
type setupReader struct {
	s           *Server
	workspaceID string
}

var _ envs.RepoInspector = setupReader{}

func (r setupReader) ResolveBranch(ctx context.Context, repoURL, branch string) (string, string, error) {
	who, err := r.reader(ctx, repoURL)
	if err != nil {
		return "", "", err
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		if branch, _, err = who.RepoBranches(ctx); err != nil {
			return "", "", inPlainWords(err)
		}
	}
	commits, err := who.RepoCommits(ctx, branch, 1)
	if err != nil && !githubapp.IsStatus(err, http.StatusNotFound) {
		return "", "", inPlainWords(err)
	}
	if len(commits) == 0 { // the reader can see the repository, so it is the branch that is missing
		return "", "", fmt.Errorf("%w: %q", envs.ErrBranchNotFound, branch)
	}
	return branch, commits[0].SHA, nil
}

func (r setupReader) FetchSetupFile(ctx context.Context, repoURL, ref string) ([]byte, bool, error) {
	who, err := r.reader(ctx, repoURL)
	if err != nil {
		return nil, false, err
	}
	data, _, _, ok, err := who.RepoFile(ctx, envs.SetupFilePath, ref, envs.MaxSetupFileBytes+1)
	return data, ok, inPlainWords(err)
}

func (r setupReader) reader(ctx context.Context, repoURL string) (*githubapp.Person, error) {
	slug, ok := envs.GitHubRepo(repoURL)
	if !ok {
		return nil, fmt.Errorf("%s is not a GitHub repository", envs.RepoName(repoURL))
	}
	who, err := r.s.repoReader(ctx, r.workspaceID, gitperson.From(ctx), slug)
	if err != nil {
		return nil, inPlainWords(err)
	}
	return who, nil
}

// inPlainWords is err with a text for the person when GitHub is silent or takes no more requests.
func inPlainWords(err error) error {
	if err == nil || !gitHostAway(err) {
		return err
	}
	return &turn.GitHostProblem{Message: gitHostProblem("GitHub", err), Err: err, Host: "github.com", Away: true, Limited: gitHostLimits(err)}
}
