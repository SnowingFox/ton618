package envs_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

func validSpec() machines.EnvironmentSpec {
	return envs.Normalize(machines.EnvironmentSpec{
		Repositories: []machines.EnvironmentRepo{{
			URL:      "https://github.com/acme/app",
			Branch:   "main",
			Scripts:  machines.SetupScripts{Initialize: "pnpm install", Refresh: "pnpm install"},
			Timeouts: machines.SetupTimeouts{Initialize: 900},
		}},
		Startup:  []machines.StartupTask{{Name: "db", Command: "docker compose up -d --wait postgres"}, {Name: "web", Command: "pnpm dev", Port: 3000}},
		Commands: []machines.NamedCommand{{Name: "test", Command: "pnpm test"}},
		EnvVars:  map[string]string{"NODE_ENV": "development"},
	})
}

func TestNormalizeDefaults(t *testing.T) {
	s := envs.Normalize(machines.EnvironmentSpec{Repositories: []machines.EnvironmentRepo{{URL: "  https://github.com/a/b  "}}})
	if s.FormatVersion != 1 || s.Size != "small" || s.Repositories[0].URL != "https://github.com/a/b" {
		t.Fatalf("normalize: %+v", s)
	}
	if envs.Normalize(machines.EnvironmentSpec{}).Repositories == nil {
		t.Fatal("repositories must never be null")
	}
	r := machines.EnvironmentRepo{URL: "git@github.com:Acme/App.git"}
	if envs.RepoPath(r) != "/workspace/App" {
		t.Fatalf("repo path %q", envs.RepoPath(r))
	}
	if envs.InitializeTimeout(r) != 900 || envs.RefreshTimeout(r) != 300 || envs.StartupTimeout(machines.StartupTask{}) != 300 {
		t.Fatal("default timeouts")
	}
	if envs.InPrebuild(machines.EnvironmentRepo{Lazy: true}) {
		t.Fatal("lazy repos are never prebuilt")
	}
	no := false
	if envs.InPrebuild(machines.EnvironmentRepo{Prebuild: &no}) || !envs.InPrebuild(machines.EnvironmentRepo{}) {
		t.Fatal("prebuild selection")
	}
}

func TestRepoURLHelpers(t *testing.T) {
	for _, u := range []string{"https://github.com/Acme/App", "https://github.com/Acme/App.git", "git@github.com:Acme/App.git", "https://github.com/Acme/App/"} {
		if k := envs.RepoKey(u); k != "github.com/acme/app" {
			t.Fatalf("RepoKey(%q) = %q", u, k)
		}
		if slug, ok := envs.GitHubRepo(u); !ok || slug != "Acme/App" {
			t.Fatalf("GitHubRepo(%q) = %q %v", u, slug, ok)
		}
		if c := envs.CloneURL(u); c != "https://github.com/Acme/App.git" {
			t.Fatalf("CloneURL(%q) = %q", u, c)
		}
	}
	if _, ok := envs.GitHubRepo("https://gitlab.com/a/b"); ok {
		t.Fatal("gitlab is not github")
	}
}

func TestValidate(t *testing.T) {
	if err := envs.Validate(validSpec()); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
	cases := map[string]func(*machines.EnvironmentSpec){
		"format":             func(s *machines.EnvironmentSpec) { s.FormatVersion = 2 },
		"size":               func(s *machines.EnvironmentSpec) { s.Size = "galactic" },
		"no url":             func(s *machines.EnvironmentSpec) { s.Repositories[0].URL = "" },
		"credentials in url": func(s *machines.EnvironmentSpec) { s.Repositories[0].URL = "https://x:tok@github.com/a/b" },
		"bad scheme":         func(s *machines.EnvironmentSpec) { s.Repositories[0].URL = "ftp://github.com/a/b" },
		"duplicate repo": func(s *machines.EnvironmentSpec) {
			s.Repositories = append(s.Repositories, machines.EnvironmentRepo{URL: "git@github.com:acme/app.git", Path: "other"})
		},
		"path escape":          func(s *machines.EnvironmentSpec) { s.Repositories[0].Path = "../etc" },
		"path in .galaxia":      func(s *machines.EnvironmentSpec) { s.Repositories[0].Path = ".galaxia/x" },
		"branch":               func(s *machines.EnvironmentSpec) { s.Repositories[0].Branch = "-x" },
		"initialize too short": func(s *machines.EnvironmentSpec) { s.Repositories[0].Timeouts.Initialize = 59 },
		"initialize too long":  func(s *machines.EnvironmentSpec) { s.Repositories[0].Timeouts.Initialize = 3601 },
		"refresh too long":     func(s *machines.EnvironmentSpec) { s.Repositories[0].Timeouts.Refresh = 4000 },
		"startup timeout 0..":  func(s *machines.EnvironmentSpec) { s.Startup[0].Timeout = 3601 },
		"startup name":         func(s *machines.EnvironmentSpec) { s.Startup[0].Name = "bad name" },
		"startup dup":          func(s *machines.EnvironmentSpec) { s.Startup[1].Name = "db" },
		"startup no command":   func(s *machines.EnvironmentSpec) { s.Startup[0].Command = " " },
		"startup port":         func(s *machines.EnvironmentSpec) { s.Startup[1].Port = 70000 },
		"startup cwd":          func(s *machines.EnvironmentSpec) { s.Startup[0].Cwd = "/etc" },
		"command dup":          func(s *machines.EnvironmentSpec) { s.Commands = append(s.Commands, s.Commands[0]) },
		"env key":              func(s *machines.EnvironmentSpec) { s.EnvVars["1BAD"] = "x" },
		"env reserved":         func(s *machines.EnvironmentSpec) { s.EnvVars["GALAXIA_NODE_TOKEN"] = "x" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := validSpec()
			mutate(&s)
			err := envs.Validate(s)
			if err == nil || !errors.Is(err, envs.ErrInvalidSpec) {
				t.Fatalf("want ErrInvalidSpec, got %v", err)
			}
		})
	}
	// Boundaries are inclusive.
	s := validSpec()
	s.Repositories[0].Timeouts = machines.SetupTimeouts{Initialize: 60, Refresh: 3600}
	s.Startup[0].Timeout = 1
	s.Startup[1].Timeout = 3600
	if err := envs.Validate(s); err != nil {
		t.Fatalf("boundaries: %v", err)
	}
}

func TestParseSetupFile(t *testing.T) {
	f, err := envs.ParseSetupFile([]byte(`{
		"$schema": "https://api.ton618.dev/schemas/setup.v1.json",
		"format_version": 1,
		"scripts": {"initialize": "pnpm install --frozen-lockfile", "refresh": "pnpm install --frozen-lockfile"},
		"timeouts": {"initialize": 900},
		"startup": [{"name": "db", "command": "docker compose up -d --wait postgres"}, {"name": "web", "command": "pnpm dev", "port": 3000}],
		"commands": [{"name": "test", "command": "pnpm test", "icon": "task"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if f.Scripts.Initialize == "" || f.Timeouts.Initialize != 900 || len(f.Startup) != 2 || f.Startup[1].Port != 3000 || len(f.Commands) != 1 {
		t.Fatalf("parsed %+v", f)
	}
	bad := map[string]string{
		"not json":        `{`,
		"missing version": `{"scripts": {}}`,
		"wrong version":   `{"format_version": 2}`,
		"unknown field":   `{"format_version": 1, "scripts": {"initialise": "x"}}`,
		"vm_size in file": `{"format_version": 1, "vm_size": "large"}`,
		"timeout range":   `{"format_version": 1, "timeouts": {"initialize": 10}}`,
		"startup range":   `{"format_version": 1, "startup": [{"name": "a", "command": "x", "timeout": 0.5}]}`,
		"startup missing": `{"format_version": 1, "startup": [{"name": "a"}]}`,
		"too big":         `{"format_version": 1, "scripts": {"initialize": "` + strings.Repeat("x", envs.MaxSetupFileBytes) + `"}}`,
	}
	for name, body := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := envs.ParseSetupFile([]byte(body)); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestApplyAndEnforceRepoOwnedSetup(t *testing.T) {
	spec := validSpec()
	spec.Repositories = append(spec.Repositories, machines.EnvironmentRepo{URL: "https://github.com/acme/api"})
	file, err := envs.ParseSetupFile([]byte(`{"format_version":1,"scripts":{"initialize":"make deps"},"startup":[{"name":"api","command":"make run","port":8080}],"commands":[{"name":"lint","command":"make lint"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	owned, err := envs.ApplySetupFile(spec, "git@github.com:acme/api.git", file, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	api := owned.Repositories[1]
	if api.Source != "repo" || api.SourceRef != "abc123" || api.Scripts.Initialize != "make deps" {
		t.Fatalf("api repo = %+v", api)
	}
	if len(owned.Startup) != 3 || owned.Startup[2].Repo != "https://github.com/acme/api" || owned.Startup[2].Cwd != "/workspace/api" {
		t.Fatalf("startup = %+v", owned.Startup)
	}
	if envs.SpecSource(owned) != "repo" || envs.SpecSource(spec) != "app" {
		t.Fatal("spec source")
	}
	// Re-applying replaces (not duplicates) the file's entries.
	again, _ := envs.ApplySetupFile(owned, "https://github.com/acme/api", file, "def456")
	if len(again.Startup) != 3 || len(again.Commands) != 2 {
		t.Fatalf("re-apply duplicated entries: %+v %+v", again.Startup, again.Commands)
	}

	// Editing a repo-owned script is rejected; editing app entries is fine.
	edit := owned
	edit.Repositories = append([]machines.EnvironmentRepo(nil), owned.Repositories...)
	edit.Repositories[1].Scripts.Initialize = "hacked"
	if _, err := envs.EnforceRepoOwned(owned, edit); err == nil {
		t.Fatal("editing a repo-owned script must fail")
	}
	appEdit := owned
	appEdit.Repositories = append([]machines.EnvironmentRepo(nil), owned.Repositories...)
	appEdit.Repositories[0].Scripts.Initialize = "npm ci"
	appEdit.Startup = append([]machines.StartupTask(nil), owned.Startup[:2]...) // drops the file entry
	appEdit.Startup[0].Command = "true"
	out, err := envs.EnforceRepoOwned(owned, appEdit)
	if err != nil {
		t.Fatalf("app edit rejected: %v", err)
	}
	if out.Repositories[0].Scripts.Initialize != "npm ci" || len(out.Startup) != 3 || out.Startup[2].Name != "api" || out.Repositories[1].Source != "repo" {
		t.Fatalf("repo-owned entries must be carried over: %+v", out)
	}
	// A client can't claim repo ownership itself.
	claim := validSpec()
	claim.Repositories[0].Source = "repo"
	out, err = envs.EnforceRepoOwned(validSpec(), claim)
	if err != nil || out.Repositories[0].Source != "" {
		t.Fatalf("claim: %+v %v", out.Repositories[0], err)
	}
	// Removing the file releases the repo with its last values.
	rel := envs.ReleaseSetupFile(owned, "https://github.com/acme/api")
	if rel.Repositories[1].Source != "" || rel.Repositories[1].Scripts.Initialize != "make deps" || rel.Startup[2].Repo != "" {
		t.Fatalf("release: %+v", rel)
	}
}

func TestBuildKeyStability(t *testing.T) {
	in := machines.PrebuildInputs{
		BaseImage: "galaxia/machine:latest", BaseImageID: "sha256:aaa",
		Repos:      []machines.PrebuildRepoInput{{URL: "https://github.com/acme/app", Branch: "main", Commit: "c1", Path: "/workspace/app"}},
		EnvVersion: 3, DiskTier: "64", Size: "small", Provider: machines.ProviderDocker,
	}
	k := envs.BuildKey(in)
	if len(k) != 64 || k != envs.BuildKey(in) {
		t.Fatal("key must be a stable sha256")
	}
	same := in
	same.Test = true
	same.BaseImage = "renamed:tag" // the image id is what counts
	if envs.BuildKey(same) != k {
		t.Fatal("test lane flag and image tag must not change the key")
	}
	for name, mutate := range map[string]func(*machines.PrebuildInputs){
		"image id": func(p *machines.PrebuildInputs) { p.BaseImageID = "sha256:bbb" },
		"commit": func(p *machines.PrebuildInputs) {
			p.Repos = []machines.PrebuildRepoInput{{URL: "https://github.com/acme/app", Branch: "main", Commit: "c2", Path: "/workspace/app"}}
		},
		"env ver":    func(p *machines.PrebuildInputs) { p.EnvVersion = 4 },
		"disk tier":  func(p *machines.PrebuildInputs) { p.DiskTier = "128" },
		"build size": func(p *machines.PrebuildInputs) { p.Size = "large" },
		"provider":   func(p *machines.PrebuildInputs) { p.Provider = machines.ProviderCloudflare },
	} {
		c := in
		mutate(&c)
		if envs.BuildKey(c) == k {
			t.Fatalf("%s must change the key", name)
		}
	}
}

func TestBuildTargets(t *testing.T) {
	s := validSpec()
	s.Size = "hyper"
	if got := envs.BuildTargets(s); len(got) != 1 || got[0].ID != "hyper" {
		t.Fatalf("targets %+v", got)
	}
	s.Prebuild.SmallerSizes = true
	got := envs.BuildTargets(s)
	if len(got) != 2 || got[0].ID != "hyper" || got[1].ID != "ultra" || got[1].DiskTier != "64" {
		t.Fatalf("smaller tiers must be built at their largest size: %+v", got)
	}
	s.Size = "bigguy"
	if got := envs.BuildTargets(s); len(got) != 3 || got[1].ID != "ultra" || got[2].ID != "hyper" {
		t.Fatalf("bigguy targets %+v", got)
	}
}

func TestParseLsRemote(t *testing.T) {
	b, c, err := envs.ParseLsRemote("ref: refs/heads/trunk\tHEAD\nabc\tHEAD\n", "")
	if err != nil || b != "trunk" || c != "abc" {
		t.Fatalf("%q %q %v", b, c, err)
	}
	b, c, err = envs.ParseLsRemote("def\trefs/heads/dev\n", "dev")
	if err != nil || b != "dev" || c != "def" {
		t.Fatalf("%q %q %v", b, c, err)
	}
	if _, _, err := envs.ParseLsRemote("", "nope"); err == nil {
		t.Fatal("missing branch")
	}
}

func TestBootReportNote(t *testing.T) {
	r := envs.BootReport{
		Startup: []envs.StartupBootResult{
			{Name: "db", Status: "ready"}, {Name: "web", Port: 3000, Status: "listening"},
			{Name: "worker", Status: "not_ready", Detail: "not ready after 5s"}, {Name: "bad", Status: "failed", Detail: "exit 2"},
		},
		Warnings: []string{"app: initialize failed (exit 1)"},
	}
	n := r.Note()
	for _, want := range []string{"db: ready", "web: listening on port 3000", "worker: not ready", "bad: failed (exit 2)", "Warning: app: initialize failed"} {
		if !strings.Contains(n, want) {
			t.Fatalf("note missing %q:\n%s", want, n)
		}
	}
}
