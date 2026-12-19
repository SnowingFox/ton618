package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type stubRepos struct{ file string }

func (s stubRepos) ResolveBranch(_ context.Context, _, branch string) (string, string, error) {
	if branch == "" {
		branch = "main"
	}
	return branch, "c0ffee", nil
}

func (s stubRepos) FetchSetupFile(context.Context, string, string) ([]byte, bool, error) {
	if s.file == "" {
		return nil, false, nil
	}
	return []byte(s.file), true, nil
}

type stubImages struct{}

func (stubImages) ImageID(context.Context, machines.ProviderID, string) (string, error) {
	return "sha256:test", nil
}

type stubBuilder struct{}

func (stubBuilder) RunBuild(context.Context, machines.EnvironmentSpec, machines.Size, machines.ProviderID, func(string)) (string, error) {
	return "", errors.New("no docker in api tests")
}

func TestEnvironmentEndpoints(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	proj, err := store.CreateProject(ctx, protocol.Project{Name: "Env API " + uuid.NewString()[:8], Cwd: "/tmp/env-api", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })
	if err := store.SetProjectRepoURL(ctx, proj.ID, "https://github.com/acme/app.git"); err != nil {
		t.Fatal(err)
	}

	envSvc := envs.NewService(store, envs.Options{
		Repos:   stubRepos{file: `{"format_version":1,"scripts":{"initialize":"npm ci"},"startup":[{"name":"web","command":"npm run dev","port":3000}]}`},
		Images:  stubImages{},
		Builder: stubBuilder{},
	})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		envSvc.Stop(c)
	})
	router := NewServer(Dependencies{Config: config.Load(), DB: store, Envs: envSvc}).Router()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}

	rec := do(http.MethodGet, "/api/projects/"+proj.ID+"/environment", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get env: %d %s", rec.Code, rec.Body)
	}
	var env machines.Environment
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.CurrentVersion != 1 || len(env.Spec.Repositories) != 1 || env.Spec.Repositories[0].Branch != "main" || env.ProjectID != proj.ID {
		t.Fatalf("default env: %s", rec.Body)
	}
	if rec := do(http.MethodGet, "/api/projects/nope/environment", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown project: %d", rec.Code)
	}

	rec = do(http.MethodPut, "/api/projects/"+proj.ID+"/environment", `{"spec":{"format_version":1,"size":"medium","repositories":[{"url":"https://github.com/acme/app.git","branch":"main","timeouts":{"initialize":30}}]}}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_environment") || !strings.Contains(rec.Body.String(), "problems") {
		t.Fatalf("invalid put: %d %s", rec.Code, rec.Body)
	}
	rec = do(http.MethodPut, "/api/projects/"+proj.ID+"/environment", `{"spec":{"format_version":1,"size":"medium","repositories":[{"url":"https://github.com/acme/app.git","branch":"main"}],"prebuild":{"enabled":true}},"note":"bigger"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.CurrentVersion != 2 || env.Spec.Size != "medium" || !env.PrebuildEnabled {
		t.Fatalf("v2: %s", rec.Body)
	}

	rec = do(http.MethodPost, "/api/environments/"+env.ID+"/sync-repo", "")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Galaxia-Sync-Changed") != "true" {
		t.Fatalf("sync: %d %s", rec.Code, rec.Body)
	}
	var synced machines.Environment
	_ = json.Unmarshal(rec.Body.Bytes(), &synced)
	if synced.Source != "repo" || synced.CurrentVersion != 3 || len(synced.Spec.Startup) != 1 || synced.Spec.Repositories[0].SourceRef != "c0ffee" {
		t.Fatalf("synced: %s", rec.Body)
	}

	rec = do(http.MethodGet, "/api/environments/"+env.ID+"/versions", "")
	var vs []machines.EnvironmentVersion
	_ = json.Unmarshal(rec.Body.Bytes(), &vs)
	if rec.Code != http.StatusOK || len(vs) != 3 || vs[0].Author != "repo@c0ffee" || vs[1].Note != "bigger" {
		t.Fatalf("versions: %d %s", rec.Code, rec.Body)
	}

	rec = do(http.MethodPost, "/api/environments/"+env.ID+"/rollback", `{"version":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.CurrentVersion != 4 || env.Spec.Size != "small" || env.Source != "app" {
		t.Fatalf("rolled back: %s", rec.Body)
	}
	if rec := do(http.MethodPost, "/api/environments/"+env.ID+"/rollback", `{"version":0}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("rollback 0: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/api/environments/"+env.ID+"/rollback", `{"version":99}`); rec.Code != http.StatusNotFound {
		t.Fatalf("rollback 99: %d", rec.Code)
	}

	rec = do(http.MethodPost, "/api/environments/"+env.ID+"/prebuilds", `{"test":true}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start prebuild: %d %s", rec.Code, rec.Body)
	}
	var pb machines.Prebuild
	_ = json.Unmarshal(rec.Body.Bytes(), &pb)
	if pb.ID == "" || !pb.Inputs.Test || pb.Inputs.Repos[0].Commit != "c0ffee" {
		t.Fatalf("prebuild: %s", rec.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec = do(http.MethodGet, "/api/prebuilds/"+pb.ID, "")
		_ = json.Unmarshal(rec.Body.Bytes(), &pb)
		if pb.Status == machines.PrebuildFailed || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pb.Status != machines.PrebuildFailed || !strings.Contains(pb.Log, "no docker in api tests") {
		t.Fatalf("prebuild result: %s", rec.Body)
	}
	rec = do(http.MethodGet, "/api/environments/"+env.ID+"/prebuilds", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), pb.ID) || strings.Contains(rec.Body.String(), "no docker in api tests\\n") {
		t.Fatalf("list prebuilds: %d %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodGet, "/api/prebuilds/nope", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown prebuild: %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/api/environments/nope/versions", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown env: %d", rec.Code)
	}

	// Without the service the routes answer 503, never panic.
	bare := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	rec = httptest.NewRecorder()
	bare.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/"+proj.ID+"/environment", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no envs service: %d", rec.Code)
	}
}
