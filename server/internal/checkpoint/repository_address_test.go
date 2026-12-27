package checkpoint_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/checkpoint"
)

// A checkpoint is restored on another machine, which clones the repository itself, not what a rule of the first one made of its
// address (TON-572).
func TestACheckpointKeepsTheRepositorysOwnAddress(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || exec.Command(bash, "-c", "mapfile -t x </dev/null && stat -c %s / && tar --warning=no-file-changed --version").Run() != nil {
		t.Skip("the script needs bash 4 and GNU tar and stat")
	}
	for name, c := range map[string]struct{ remote, address, from, to, want string }{
		"no rule":                {"origin", "https://github.com/acme/app.git", "https://none.example.com/", "https://other.example.com/", "https://github.com/acme/app.git"},
		"through another server": {"origin", "https://github.com/acme/app.git", "https://github.com/", "https://ton618.example.com/git/", "https://github.com/acme/app.git"},
		"a short form":           {"origin", "gh:acme/app", "gh:", "https://github.com/", "https://github.com/acme/app"},
		"no origin":              {"upstream", "https://github.com/acme/app.git", "https://github.com/", "https://ton618.example.com/git/", "https://github.com/acme/app.git"},
		"no remote":              {want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			ws, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			env := append(os.Environ(), "TON618_WORKSPACE="+ws, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com",
				"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
			if c.from != "" {
				env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url."+c.to+".insteadOf", "GIT_CONFIG_VALUE_0="+c.from)
			}
			app := filepath.Join(ws, "app")
			steps := [][]string{{"init", "-q", "-b", "main", app}, {"-C", app, "commit", "-q", "--allow-empty", "-m", "one"}}
			if c.remote != "" {
				steps = append(steps, []string{"-C", app, "remote", "add", c.remote, c.address})
			}
			for _, args := range steps {
				cmd := exec.Command("git", args...)
				cmd.Env = env
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			var out, said bytes.Buffer
			cmd := exec.Command(bash, "-c", checkpoint.CaptureScript())
			cmd.Env, cmd.Stdout, cmd.Stderr = env, &out, &said
			if err := cmd.Run(); err != nil {
				t.Fatalf("capture: %v %s", err, said.String())
			}
			m, err := checkpoint.ParseCaptureTar(context.Background(), &out, newBlobs(t), ws, checkpoint.DefaultLimits())
			if err != nil || len(m.Repos) != 1 || m.Repos[0].Remote != c.want {
				t.Errorf("%+v, %v", m.Repos, err)
			}
		})
	}
}
