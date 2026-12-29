package turn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

func scrubHome(t *testing.T, files map[string]string) (home string, run func() (string, error)) {
	t.Helper()
	home = t.TempDir()
	for f, text := range files {
		p := filepath.Join(home, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, func() (string, error) {
		cmd := exec.Command("sh", "-c", cloudScrubScript())
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

func fakeToken(prefix string) string { return prefix + strings.Repeat("Ab1", 15) }

// The scrub removes every place where a sign-in can lie (TON-209, TON-614), and keeps what the setup installed.
func TestTheScrubRemovesSignIns(t *testing.T) {
	gone := []string{
		".ton618/env", ".git-credentials", ".netrc", ".config/gh/hosts.yml", ".config/glab-cli/config.yml", ".claude/.credentials.json", ".codex/auth.json",
		".local/share/opencode/auth.json", ".config/opencode/auth.json", ".ton618/codex-subscriptions/conn1/auth.json", ".claude/projects/x/session.jsonl",
		".codex/sessions/s.json", ".docker/config.json", ".aws/credentials", ".bash_history", ".npm/_logs/1.log", ".ssh/id_ed25519",
	}
	files := map[string]string{
		".claude/settings.json": "{}", ".ssh/known_hosts": "example.com ssh-ed25519 AAAA", ".cache/pip/x": "x",
		".npmrc":                  "registry=https://npm.example.com/\n//npm.example.com/:_authToken=" + fakeToken("x") + "\n",
		".gitconfig":              "[user]\n\tname = Ada\n\temail = ada@example.com\n[credential]\n\thelper = store\n[credential \"https://example.com\"]\n\tusername = ada\n[http \"https://example.com/\"]\n\textraheader = Authorization: Basic x\n[core]\n\teditor = vi\n",
		"code/node_modules/a.js":  "// a key in a package's test: " + fakeToken("ghp_"),
		"work/setup/installed.md": "all fine",
	}
	for _, f := range gone {
		files[f] = "secret"
	}
	home, run := scrubHome(t, files)
	repo := filepath.Join(home, "work", "web")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "config", "http.https://example.com/.extraheader", "Authorization: Basic x"}, {"-C", repo, "config", "user.email", "ada@example.com"},
		{"-C", repo, "remote", "add", "origin", "https://example.com/acme/web"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "fixture.txt"), []byte(fakeToken("ghp_")), 0o600); err != nil { // what the repository holds is its own matter
		t.Fatal(err)
	}
	out, err := run()
	if err != nil || !strings.Contains(out, "scrubbed") {
		t.Fatalf("scrub: %v %s", err, out)
	}
	for _, f := range gone {
		if _, err := os.Lstat(filepath.Join(home, f)); err == nil {
			t.Errorf("%s is still there", f)
		}
	}
	read := func(f string) string { b, _ := os.ReadFile(filepath.Join(home, f)); return string(b) }
	if got := read(".npmrc"); got != "registry=https://npm.example.com/\n" {
		t.Errorf(".npmrc: %q", got)
	}
	if got := read(".gitconfig"); strings.Contains(got, "ada") || strings.Contains(got, "helper") || strings.Contains(got, "Basic") || !strings.Contains(got, "editor = vi") {
		t.Errorf(".gitconfig: %q", got)
	}
	if got := read("work/web/.git/config"); strings.Contains(got, "Basic") || strings.Contains(got, "ada@") || !strings.Contains(got, "acme/web") {
		t.Errorf("the repository's settings: %q", got)
	}
	for _, f := range []string{".claude/settings.json", ".ssh/known_hosts", "work/setup/installed.md", "work/web/fixture.txt", "code/node_modules/a.js"} {
		if read(f) == "" {
			t.Errorf("%s is gone", f)
		}
	}
}

// One that is left anywhere means no snapshot. The message names the file and never what is in it.
func TestTheScrubFailsWhenASignInIsLeft(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"a GitHub token in a tool's folder": {".some-tool/state.json": fakeToken("ghp_")},
		"a token of ton618":                 {"notes.txt": fakeToken(auth.TurnTokenPrefix)},
		"a private key":                     {"deploy.pem": "-----BEGIN OPENSSH " + "PRIVATE KEY-----"},
		"a JWT":                             {".x/jwt": "eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0NTY3"},
		"a login in an address":             {".config/pip/pip.conf": "index-url = https://ada:pw@pypi.example.com/simple"},
		"a login in git's settings":         {".gitconfig": "[url \"https://ada:pw@example.com/\"]\n\tinsteadOf = https://example.com/\n"},
	} {
		t.Run(name, func(t *testing.T) {
			_, run := scrubHome(t, files)
			out, err := run()
			if err == nil || !strings.Contains(out, "still present") || strings.Contains(out, "Ab1") || strings.Contains(out, "ada:pw") {
				t.Errorf("%v %s", err, out)
			}
		})
	}
	t.Run("the origin of a repository", func(t *testing.T) {
		home, run := scrubHome(t, nil)
		repo := filepath.Join(home, "web")
		for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "https://ada:pw@example.com/acme/web"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %s", args, out)
			}
		}
		if out, err := run(); err == nil || !strings.Contains(out, "still present") || strings.Contains(out, "ada:pw") {
			t.Errorf("%v %s", err, out)
		}
	})
	t.Run("a place that can't be deleted", func(t *testing.T) {
		home, run := scrubHome(t, map[string]string{".codex/auth.json/x": "x"})
		if err := os.Chmod(filepath.Join(home, ".codex", "auth.json"), 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(home, ".codex", "auth.json"), 0o700) })
		if out, err := run(); err == nil || !strings.Contains(out, "still present: ~/.codex/auth.json") {
			t.Errorf("%v %s", err, out)
		}
	})
}

// A build of ton618 that puts more into a sandbox adds its places.
func TestAddScrubbedPlaces(t *testing.T) {
	before := scrubbedPlaces
	t.Cleanup(func() { scrubbedPlaces = before })
	AddScrubbedPlaces(".config/own cli")
	home, run := scrubHome(t, map[string]string{".config/own cli/token": "x"})
	if out, err := run(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "own cli")); err == nil {
		t.Error("it is still there")
	}
}
