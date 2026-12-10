package envs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// NodeTokenIssuer mints the node token a build machine's daemon registers with
// (auth.Authenticator.IssueNodeToken / RevokeNodeTokens).
type NodeTokenIssuer interface {
	IssueNodeToken(ctx context.Context, workspaceID, nodeID, kind, machineID string, generation int64, ttl time.Duration) (string, error)
	RevokeNodeTokens(ctx context.Context, nodeID string) error
}

// ProviderBuildRunner builds prebuilds on a machines.Provider: it creates a temporary build
// machine from the base image, waits for its daemon, runs the environment's setup through
// the same boot hooks machines use (clone + initialize), scrubs secrets, takes a provider
// snapshot and destroys the build machine (volume included). Builds are not billed and never
// appear as machines.
type ProviderBuildRunner struct {
	Providers   *machines.Registry
	Exec        machineexec.MachineExec
	Tokens      NodeTokenIssuer // nil: no token (servers without node auth)
	WorkspaceID string
	BaseImage   string
	// ServerWS is the /ws/nodes URL the build machine's daemon dials (cfg.Machines.ServerWSURL
	// or derived from the public URL).
	ServerWS string
	// NodeWait bounds waiting for the daemon to connect (default 3m).
	NodeWait time.Duration
	// Labels are added to the build instance (tests scope cleanup with them).
	Labels map[string]string
}

// BuildMachineIDPrefix marks build machines (never rows in machines; orphan GC skips them).
const BuildMachineIDPrefix = "prebuild-"

// RunBuild implements BuildRunner.
func (r *ProviderBuildRunner) RunBuild(ctx context.Context, spec machines.EnvironmentSpec, size machines.Size, providerID machines.ProviderID, log func(string)) (string, error) {
	if log == nil {
		log = func(string) {}
	}
	if r.Providers == nil {
		return "", ErrPrebuildUnavailable
	}
	prov, err := r.Providers.Get(providerID)
	if err != nil {
		return "", err
	}
	if !prov.Capabilities().NativeSnapshot {
		return "", fmt.Errorf("provider %s cannot take snapshots", providerID)
	}
	image := strings.TrimSpace(spec.Image)
	if image == "" {
		image = r.BaseImage
	}
	if image == "" {
		image = DefaultBaseImage
	}
	id := BuildMachineIDPrefix + uuid.NewString()[:12]
	m := machines.Machine{
		ID: id, WorkspaceID: r.WorkspaceID, NodeID: machines.NodeIDFor(id), Name: "prebuild " + id,
		Provider: providerID, Size: size.ID, Image: image, Generation: 1,
	}
	env := map[string]string{"TON618_NODE_NAME": m.Name}
	if r.ServerWS != "" {
		env["TON618_SERVER_WS"] = r.ServerWS
	}
	if r.Tokens != nil {
		tok, err := r.Tokens.IssueNodeToken(ctx, r.WorkspaceID, m.NodeID, "machine", id, 1, 2*time.Hour)
		if err != nil {
			return "", fmt.Errorf("issue build machine token: %w", err)
		}
		if tok != "" {
			env["TON618_NODE_TOKEN"] = tok
		}
		defer func() { _ = r.Tokens.RevokeNodeTokens(context.WithoutCancel(ctx), m.NodeID) }()
	}
	labels := map[string]string{"ton618.prebuild": "true"}
	for k, v := range r.Labels {
		labels[k] = v
	}

	log(fmt.Sprintf("creating build machine %s (%s, %s)", id, size.ID, image))
	st, err := prov.Create(ctx, machines.CreateRequest{
		MachineID: id, WorkspaceID: r.WorkspaceID, Generation: 1, IdempotencyKey: id + "/1",
		Size: size, Image: image, Env: env, Labels: labels,
	})
	inst := machines.Instance{ID: id, MachineID: id, Generation: 1, Provider: providerID, ProviderRef: st.ProviderRef, VolumeRef: st.VolumeRef}
	defer func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if derr := prov.Destroy(dctx, inst, false); derr != nil {
			log("warning: destroying build machine: " + derr.Error())
		} else {
			log("build machine destroyed")
		}
	}()
	if err != nil {
		return "", fmt.Errorf("create build machine: %w", err)
	}

	tgt, err := r.waitNode(ctx, m, log)
	if err != nil {
		return "", err
	}
	b := &booter{tgt: tgt, env: spec.EnvVars, poll: time.Second, log: log}
	b.mkdirLogs(ctx)
	for _, repo := range spec.Repositories {
		log(fmt.Sprintf("== %s", RepoName(repo.URL)))
		res := b.setupRepo(ctx, repo)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if res.Status != "ok" {
			return "", fmt.Errorf("%s: %s %s: %s", RepoName(repo.URL), res.Phase, res.Status, res.Detail)
		}
		log(fmt.Sprintf("%s: %s ok in %s", RepoName(repo.URL), res.Phase, time.Duration(res.DurationMS)*time.Millisecond))
	}

	log("scrubbing secrets")
	if err := scrubAndVerify(ctx, tgt, log); err != nil {
		return "", err
	}
	log("taking snapshot")
	ref, err := prov.Snapshot(ctx, inst, "env-"+id)
	if err != nil {
		return "", fmt.Errorf("snapshot: %w", err)
	}
	return ref.Ref, nil
}

func (r *ProviderBuildRunner) waitNode(ctx context.Context, m machines.Machine, log func(string)) (target.ExecutionTarget, error) {
	wait := r.NodeWait
	if wait <= 0 {
		wait = 3 * time.Minute
	}
	deadline := time.Now().Add(wait)
	log("waiting for the build machine's daemon")
	for {
		tgt, err := r.Exec.Target(ctx, m)
		if err == nil {
			if res, rerr := machineexec.Run(ctx, tgt, target.ExecRequest{Command: "true"}, 20*time.Second, nil); rerr == nil && res.ExitCode == 0 {
				return tgt, nil
			}
		}
		if time.Now().After(deadline) {
			if err == nil {
				err = fmt.Errorf("daemon not responding")
			}
			return nil, fmt.Errorf("build machine %s did not come up within %s: %w", m.ID, wait, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// ScrubScript removes platform-managed secrets and session state before a snapshot, then
// verifies they are gone (a build that cannot prove the scrub fails).
const ScrubScript = `set -u
paths="/workspace/.ton618/claude /workspace/.ton618/logs /workspace/.ton618/worktrees $HOME/.git-credentials $HOME/.config/gh /root/.git-credentials /var/lib/ton618/daemon.json /var/lib/ton618/daemon.sock"
for p in $paths; do sudo -n rm -rf -- "$p" 2>/dev/null || rm -rf -- "$p" 2>/dev/null || true; done
for f in /var/lib/ton618/*.env /var/lib/ton618/env /var/lib/ton618/token /var/lib/ton618/*token*; do
	[ -e "$f" ] && { sudo -n rm -f -- "$f" 2>/dev/null || rm -f -- "$f"; }
done
git config --global --unset-all credential.helper.store >/dev/null 2>&1 || true
left=""
for p in $paths /var/lib/ton618/*.env /var/lib/ton618/*token*; do
	[ -e "$p" ] && left="$left $p"
done
if grep -rIl --exclude-dir=.git --exclude-dir=node_modules -e 'ton_nt_[A-Za-z0-9]' -e 'ton_tt_[A-Za-z0-9]' -e 'ton_sk_[A-Za-z0-9]' /workspace 2>/dev/null | head -n 5 | grep -q .; then
	left="$left (ton618 tokens under /workspace)"
fi
if [ -n "$left" ]; then echo "scrub failed:$left" >&2; exit 1; fi
echo scrubbed`

func scrubAndVerify(ctx context.Context, tgt target.ExecutionTarget, log func(string)) error {
	res, err := machineexec.Run(ctx, tgt, target.ExecRequest{Command: "bash", Args: []string{"-c", ScrubScript}}, 2*time.Minute, func(_ string, line string) { log(line) })
	if err != nil {
		return fmt.Errorf("scrub: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("scrub could not be verified: %s", lastLines(res.Stderr, 2))
	}
	return nil
}

// MachineServerWS is the /ws/nodes URL a daemon inside a local docker machine dials:
// configured (TON618_MACHINE_SERVER_WS) wins; otherwise the server base URL with loopback
// rewritten to host.docker.internal and http(s) → ws(s).
func MachineServerWS(configured, serverBaseURL string) string {
	if c := strings.TrimSpace(configured); c != "" {
		return c
	}
	base := strings.TrimRight(turn.ResolveWorkspaceAPIURL(serverBaseURL, protocol.TargetKindDocker), "/")
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	return base + "/ws/nodes"
}
