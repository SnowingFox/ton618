package envs

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

// SyncProject is SyncRepo for a project, with repos to read the files. A project whose environment nobody has opened yet has
// none. It gets one here only when its repository has a valid setup file; without that, everything stays at its default.
func (s *Service) SyncProject(ctx context.Context, projectID string, repos RepoInspector) (SyncResult, error) {
	env, err := s.store.GetEnvironmentByProject(ctx, projectID)
	if errors.Is(err, db.ErrNotFound) {
		return s.firstSetupFile(ctx, projectID, repos)
	}
	if err != nil {
		return SyncResult{}, mapStoreErr(err)
	}
	return s.syncRepo(ctx, env.ID, repos)
}

// keepNoSize gives normal, made from asked, the empty size back when the environment had none and nobody asks for one: then the
// workspace's default size counts, and Normalize would have put "small" there.
func keepNoSize(cur, asked, normal machines.EnvironmentSpec) machines.EnvironmentSpec {
	if strings.TrimSpace(cur.Size) == "" && strings.TrimSpace(asked.Size) == "" {
		normal.Size = ""
	}
	return normal
}

func (s *Service) firstSetupFile(ctx context.Context, projectID string, repos RepoInspector) (SyncResult, error) {
	none := SyncResult{Repos: []RepoSyncResult{}}
	proj, err := s.store.GetProjectRepoInfo(ctx, projectID)
	if err != nil {
		return none, mapStoreErr(err)
	}
	repoURL := strings.TrimSpace(proj.RepoURL)
	if _, ok := GitHubRepo(repoURL); !ok || s.noGitHub {
		return none, nil
	}
	// As in GetForProject: a branch that is only on somebody's computer isn't pinned.
	pinned := strings.TrimSpace(proj.DefaultBranch)
	_, commit, err := repos.ResolveBranch(ctx, repoURL, pinned)
	if pinned != "" && errors.Is(err, ErrBranchNotFound) {
		pinned = ""
		_, commit, err = repos.ResolveBranch(ctx, repoURL, "")
	}
	if err != nil {
		return none, err
	}
	data, found, err := repos.FetchSetupFile(ctx, repoURL, commit)
	if err != nil || !found {
		return none, err
	}
	file, err := ParseSetupFile(data)
	if err != nil {
		return none, err
	}
	spec, err := ApplySetupFile(DefaultSpec(repoURL, pinned), repoURL, file, commit)
	if err != nil {
		return none, err
	}
	spec = Normalize(spec)
	if err := Validate(spec); err != nil {
		return none, err
	}
	spec.Size = "" // nobody has chosen one, and "small" here would beat the workspace's default
	s.createMu.Lock()
	env, err := s.store.CreateEnvironment(ctx, machines.Environment{WorkspaceID: proj.WorkspaceID, ProjectID: proj.ProjectID, Name: proj.Name,
		Source: SpecSource(spec), Spec: spec}, "repo@"+short(commit), "read "+SetupFilePath)
	s.createMu.Unlock()
	if errors.Is(err, db.ErrConflict) { // somebody opened the page in between
		if env, err = s.store.GetEnvironmentByProject(ctx, projectID); err == nil {
			return s.syncRepo(ctx, env.ID, repos)
		}
	}
	if err != nil {
		return none, mapStoreErr(err)
	}
	return SyncResult{Environment: s.withPrebuild(ctx, env), Changed: true, Repos: []RepoSyncResult{{URL: repoURL, Branch: pinned, Commit: commit, Status: "applied"}}}, nil
}
