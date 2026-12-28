package api

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The setup file is read from GitHub with the access of the person who acts, also when nobody has opened the project's
// environment yet. For somebody without access nothing happens.
func TestSetupFileIsReadAsThePersonWhoActs(t *testing.T) {
	f := newGitPeople(t)
	f.srv.envs = envs.NewService(f.store, envs.Options{})
	setupSynced = &ttlCache{ttl: time.Minute, m: map[string]ttlEntry{}}
	name := "acme/setup-" + uuid.NewString()[:8]
	set := func(files map[string]string) {
		f.gh.SetRepo(githubstub.Repo{FullName: name, Private: true, DefaultBranch: "main", Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write}, Files: files})
	}
	set(map[string]string{envs.SetupFilePath: `{"format_version":1,"scripts":{"initialize":"make all"}}`})
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, Name: "setup", RepoURL: "https://github.com/" + name, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	f.srv.SyncSetupFile(gitperson.With(f.ctx, f.eve), proj)
	if _, err := f.store.GetEnvironmentByProject(f.ctx, proj.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("somebody without access changed it: %v", err)
	}
	f.srv.SyncSetupFile(gitperson.With(f.ctx, f.ada), proj)
	env, err := f.store.GetEnvironmentByProject(f.ctx, proj.ID)
	if err != nil || env.Spec.Repositories[0].Scripts.Initialize != "make all" || env.Spec.Size != "" {
		t.Fatalf("%+v, %v", env, err)
	}
	set(map[string]string{envs.SetupFilePath: `{"format_version":1,"scripts":{"initialize":"make more"}}`})
	setupSynced = &ttlCache{ttl: time.Minute, m: map[string]ttlEntry{}} // a minute later
	f.srv.SyncSetupFile(gitperson.With(f.ctx, f.ada), proj)
	if env, err = f.store.GetEnvironmentByProject(f.ctx, proj.ID); err != nil || env.Spec.Repositories[0].Scripts.Initialize != "make more" || env.CurrentVersion != 2 {
		t.Fatalf("a changed file: %+v, %v", env, err)
	}
}
