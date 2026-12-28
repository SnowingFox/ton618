package envs_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/envs"
)

// The setup file of a project counts before anybody has opened its environment (TON-610).
func TestTheFirstSetupFile(t *testing.T) {
	ctx := context.Background()
	const repo, file = "github.com/acme/app", `{"format_version":1,"scripts":{"initialize":"make all"}}`
	project := func(t *testing.T, branch string) *harness {
		t.Helper()
		h := newHarness(t)
		h.store.projects["p"] = db.ProjectRepoInfo{ProjectID: "p", WorkspaceID: "default", Name: "app", RepoURL: "https://" + repo + ".git", DefaultBranch: branch}
		return h
	}
	none := func(t *testing.T, h *harness) {
		t.Helper()
		if _, err := h.store.GetEnvironmentByProject(ctx, "p"); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("it has an environment now: %v", err)
		}
	}

	t.Run("a valid file", func(t *testing.T) {
		h := project(t, "main")
		h.repos.files[repo] = file
		res, err := h.svc.SyncProject(ctx, "p", h.repos)
		if err != nil || !res.Changed || res.Environment.Source != "repo" || res.Environment.Spec.Repositories[0].Scripts.Initialize != "make all" || !res.Environment.Spec.Prebuild.Enabled {
			t.Fatalf("%+v, %v", res, err)
		}
		if size := res.Environment.Spec.Size; size != "" {
			t.Fatalf("size %q beats the workspace's default, and nobody chose it", size)
		}
		h.repos.files[repo] = `{"format_version":1,"scripts":{"initialize":"make more"}}`
		if res, err = h.svc.SyncProject(ctx, "p", h.repos); err != nil || !res.Changed || res.Environment.CurrentVersion != 2 || res.Environment.Spec.Size != "" {
			t.Fatalf("a changed file: %+v, %v", res, err)
		}
		if res, err = h.svc.SyncProject(ctx, "p", h.repos); err != nil || res.Changed {
			t.Fatalf("the same file again: %+v, %v", res, err)
		}
		// Somebody saves another field on the page, and later chooses a size.
		spec := res.Environment.Spec
		spec.EnvVars = map[string]string{"A": "1"}
		env, err := h.svc.Update(ctx, res.Environment.ID, spec, "u", "")
		if err != nil || env.Spec.Size != "" || env.Spec.EnvVars["A"] != "1" {
			t.Fatalf("saved without a size: %+v, %v", env.Spec, err)
		}
		spec.Size = "large"
		if env, err = h.svc.Update(ctx, env.ID, spec, "u", ""); err != nil || env.Spec.Size != "large" {
			t.Fatalf("saved with a size: %+v, %v", env.Spec, err)
		}
		if env, err = h.svc.Rollback(ctx, env.ID, 1, "u"); err != nil || env.Spec.Size != "" {
			t.Fatalf("back to a version without a size: %q, %v", env.Spec.Size, err)
		}
	})
	t.Run("a branch that is only on a computer", func(t *testing.T) {
		h := project(t, "local-work")
		h.repos.files[repo] = file
		if res, err := h.svc.SyncProject(ctx, "p", h.repos); err != nil || !res.Changed || res.Environment.Spec.Repositories[0].Branch != "" {
			t.Fatalf("%+v, %v", res, err)
		}
	})
	t.Run("no file", func(t *testing.T) {
		h := project(t, "main")
		if res, err := h.svc.SyncProject(ctx, "p", h.repos); err != nil || res.Changed {
			t.Fatalf("%+v, %v", res, err)
		}
		none(t, h)
	})
	t.Run("a file with a mistake", func(t *testing.T) {
		h := project(t, "main")
		h.repos.files[repo] = `{"format_version":1,"scripts":{"initialise":"x"}}`
		if _, err := h.svc.SyncProject(ctx, "p", h.repos); !errors.Is(err, envs.ErrInvalidSpec) {
			t.Fatalf("%v", err)
		}
		none(t, h)
	})
}
