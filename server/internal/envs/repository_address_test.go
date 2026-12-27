package envs_test

import (
	"context"
	"os/exec"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type laptop struct {
	node.NodeRuntime
	tgt target.ExecutionTarget
}

func (laptop) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "laptop", Status: protocol.NodeStatusOnline}
}
func (l laptop) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) { return l.tgt, nil }

// A new environment names the repository of the project's folder, not the server that a rule of the computer sends git to
// (TON-572). Without an origin it is the first remote.
func TestANewEnvironmentNamesTheRepositoryItself(t *testing.T) {
	const app = "https://github.com/acme/app.git"
	for name, remotes := range map[string][][2]string{
		"origin": {{"origin", app}}, "another remote": {{"upstream", app}}, "both": {{"fork", "https://github.com/acme/api.git"}, {"origin", app}}, "a dash in its name": {{"up--stream", app}},
	} {
		t.Run(name, func(t *testing.T) {
			h, dir := newHarness(t), t.TempDir()
			git := func(args ...string) {
				t.Helper()
				if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			git("init", "-q", "-b", "main")
			for _, r := range remotes {
				git("remote", "add", r[0], r[1])
			}
			hub := node.NewNodeHub("default", nil)
			hub.RegisterRuntime(laptop{tgt: target.NewLocalTarget("", "", map[string]string{"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_COUNT": "1",
				"GIT_CONFIG_KEY_0": "url.https://ton618.example.com/git/.insteadOf", "GIT_CONFIG_VALUE_0": "https://github.com/"})})
			h.store.targets = map[string]protocol.ExecutionTarget{"t": {ID: "t", NodeID: "laptop", Kind: protocol.TargetKindLocal}}
			h.store.projects["p"] = db.ProjectRepoInfo{ProjectID: "p", WorkspaceID: "default", Name: "p", TargetID: "t", Cwd: dir}
			svc := envs.NewService(h.store, envs.Options{Nodes: hub, Repos: h.repos, Images: fakeImages{id: "i"}, Builder: h.builder})
			env, err := svc.GetForProject(context.Background(), "p")
			if err != nil || len(env.Spec.Repositories) != 1 || envs.RepoKey(env.Spec.Repositories[0].URL) != envs.RepoKey(app) {
				t.Errorf("%+v, %v", env.Spec.Repositories, err)
			}
		})
	}
}
