package sandbox

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Injection (docs/cloud/CONTRACT.md "Injection"): a sandbox is stateless, so every start, from
// a snapshot or from the template, runs the same ordered steps. The order is fixed here; what
// each step does comes from the Injector the API layer provides (it knows projects,
// environments, secrets and harness config).

// InjectStep is one ordered injection step.
type InjectStep string

const (
	StepAgentBootstrap InjectStep = InjectStep(protocol.CheckoutStepAgentBootstrap)
	StepGitFetch       InjectStep = InjectStep(protocol.CheckoutStepGitFetch)
	StepGitCheckout    InjectStep = InjectStep(protocol.CheckoutStepGitCheckout)
	StepLocalChanges   InjectStep = InjectStep(protocol.CheckoutStepLocalChanges)
	StepRestoreFiles   InjectStep = InjectStep(protocol.CheckoutStepRestoreFiles)
	StepEnvInject      InjectStep = InjectStep(protocol.CheckoutStepEnvInject)
	StepHarnessConfig  InjectStep = InjectStep(protocol.CheckoutStepHarnessConfig)
	StepRefresh        InjectStep = InjectStep(protocol.CheckoutStepRefresh)
	StepStartup        InjectStep = InjectStep(protocol.CheckoutStepStartup)
)

// InjectionOrder is the fixed order of injection steps after the daemon is up.
var InjectionOrder = []InjectStep{StepGitFetch, StepGitCheckout, StepLocalChanges, StepRestoreFiles, StepEnvInject, StepHarnessConfig, StepRefresh, StepStartup}

// StepReport is what a step reports for the Setup environment block.
type StepReport struct {
	ID       string // step id (startup steps: "startup:<name>")
	Label    string
	Status   string // pending | running | completed | error
	Detail   string
	Command  string
	Duration time.Duration
}

// InjectContext is what a step knows about the start.
type InjectContext struct {
	Started  *Started
	ThreadID string
	TurnID   string
	// Snapshot is the snapshot the sandbox started from (nil = template: full setup).
	Snapshot *db.CloudSnapshotRow
	// Report updates the step's row in the Setup environment block.
	Report func(StepReport)
}

// Injector does each injection step. Steps that don't apply (no project, no secrets) return
// nil after reporting "skipped".
type Injector interface {
	Inject(ctx context.Context, step InjectStep, ic *InjectContext) error
}

// Inject runs the ordered injection steps after a start. A failing step stops the sequence
// for steps that need it (git), others report a warning and continue (setup failures warn,
// never block: TON-140).
func (s *Service) Inject(ctx context.Context, inj Injector, ic *InjectContext) error {
	if inj == nil {
		return nil
	}
	if ic.Report == nil {
		ic.Report = func(StepReport) {}
	}
	for _, step := range InjectionOrder {
		err := inj.Inject(ctx, step, ic)
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch step {
		case StepGitFetch, StepGitCheckout, StepLocalChanges, StepRestoreFiles, StepHarnessConfig:
			// No checkout or failed local handoff means nothing safe to work on; fail the start.
			return fmt.Errorf("%s: %w", step, err)
		default:
			s.logSandbox(ic.Started.Row, "inject %s: %v (continuing)", step, err)
		}
	}
	return nil
}

// --- nothing may live only in a sandbox ---

// WIPScript saves a git checkout: uncommitted work becomes "WIP: <msg>" on the current branch, which
// is pushed, but only when that is the expected thread branch and not the default branch. It prints
// "pushed <sha>" or "clean" (nothing here that isn't on the remote). Exit 3 = there is unsaved work
// on another branch, exit 4 = commits or stashes remain that this may not push.
func WIPScript(expectBranch, defaultBranch, message string) string {
	q := func(v string) string { return "'" + strings.ReplaceAll(v, "'", `'"'"'`) + "'" }
	return `set -eu
left() { [ -n "$(git log --branches --not --remotes --oneline -1)" ] || git rev-parse --verify -q refs/stash >/dev/null; }
cur=$(git rev-parse --abbrev-ref HEAD)
dirty=$(git status --porcelain)
if [ -z "$dirty" ] && ! left && [ -z "$(git log HEAD --not --remotes --oneline -1)" ]; then echo clean; exit 0; fi
if [ "$cur" != ` + q(expectBranch) + ` ] || [ "$cur" = ` + q(defaultBranch) + ` ] || [ "$cur" = HEAD ]; then
  echo "unsaved work on $cur" >&2; exit 3
fi
if [ -n "$dirty" ]; then
  # A repository made inside the checkout can't be committed (at best as an empty link): leave it
  # out, its files are saved with the workspace.
  set --
  while IFS= read -r p; do set -- "$@" ":(exclude,literal)${p%/}"; done < <(git -c core.quotepath=off ls-files --others --exclude-standard | grep '/$' || true)
  git add -A -- . "$@"
  git diff --cached --quiet || git -c user.name="ton618" -c user.email="noreply@ton618.dev" commit -q --no-verify -m ` + q("WIP: "+message) + `
fi
if [ -n "$(git log HEAD --not --remotes --oneline -1)" ]; then
  git push -q --recurse-submodules=check -u origin "HEAD:refs/heads/$cur"
  out="pushed $(git rev-parse HEAD)"
else
  out=clean
fi
if left; then echo "commits on other branches, or a stash, are not pushed" >&2; exit 4; fi
if git status --porcelain | grep -qv '^??'; then echo "changes inside a submodule are not committed" >&2; exit 4; fi
echo "$out"`
}
