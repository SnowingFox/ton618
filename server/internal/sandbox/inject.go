package sandbox

import (
	"context"
	"errors"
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
	StepEnvInject      InjectStep = InjectStep(protocol.CheckoutStepEnvInject)
	StepHarnessConfig  InjectStep = InjectStep(protocol.CheckoutStepHarnessConfig)
	StepRefresh        InjectStep = InjectStep(protocol.CheckoutStepRefresh)
	StepStartup        InjectStep = InjectStep(protocol.CheckoutStepStartup)
)

// InjectionOrder is the fixed order of injection steps after the daemon is up.
var InjectionOrder = []InjectStep{StepGitFetch, StepGitCheckout, StepLocalChanges, StepEnvInject, StepHarnessConfig, StepRefresh, StepStartup}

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
		case StepGitFetch, StepGitCheckout, StepLocalChanges, StepHarnessConfig:
			// No checkout or failed local handoff means nothing safe to work on; fail the start.
			return fmt.Errorf("%s: %w", step, err)
		default:
			s.logSandbox(ic.Started.Row, "inject %s: %v (continuing)", step, err)
		}
	}
	return nil
}

// --- nothing may live only in a sandbox ---

// WorkSaver saves a thread's uncommitted work before its sandbox is killed: commit as WIP on
// the thread's own branch and push. It must never touch the default branch or another branch.
type WorkSaver interface {
	SaveWork(ctx context.Context, st *Started, threadID string) (branch, commit string, err error)
}

type checkoutHintKey struct{}

// WithCheckoutHint carries the pre-move sandbox checkout path into EndThread / WorkSaver so
// moving a cloud thread or captain off Cloud still commits and pushes uncommitted sandbox work
// after UpdateThread clears Cwd and WorktreePath.
func WithCheckoutHint(ctx context.Context, cwd string) context.Context {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ctx
	}
	return context.WithValue(ctx, checkoutHintKey{}, cwd)
}

// CheckoutHint returns the checkout path attached via WithCheckoutHint ("" if none).
func CheckoutHint(ctx context.Context) string {
	v, _ := ctx.Value(checkoutHintKey{}).(string)
	return strings.TrimSpace(v)
}

// SetWorkSaver wires the WIP saver used before timeout/idle kills.
func (s *Service) SetWorkSaver(w WorkSaver) {
	s.mu.Lock()
	s.saver = w
	s.mu.Unlock()
}

func (s *Service) workSaver() WorkSaver {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saver
}

// ErrProtectedBranch is returned by a WorkSaver asked to commit on a branch it must not touch.
var ErrProtectedBranch = errors.New("refusing to commit work on the default branch or another person's branch")

// saveWorkBeforeKill runs the WorkSaver for a running thread sandbox before a policy kill and
// records the outcome as an event. It never blocks the kill on failure.
func (s *Service) saveWorkBeforeKill(ctx context.Context, r db.CloudSandboxRow) {
	if r.Kind != string(protocol.CloudSandboxKindThread) || r.ThreadID == "" || r.State != protocol.CloudSandboxRunning {
		return
	}
	saver := s.workSaver()
	if saver == nil {
		return
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil || !s.reachable(e, s.now()) {
		return
	}
	st := &Started{Row: r, Conn: s.conn(r), NodeID: NodeIDFor(r.ID)}
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	branch, commit, err := saver.SaveWork(cctx, st, r.ThreadID)
	switch {
	case err != nil:
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventWIPFailed, ActorKind: protocol.CloudActorPolicy,
			Data: map[string]any{"branch": branch, "error": err.Error()}})
		s.logSandbox(r, "save work before kill: %v", err)
	case commit != "":
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventWIPPushed, ActorKind: protocol.CloudActorPolicy,
			Data: map[string]any{"branch": branch, "commit": commit}})
		s.logSandbox(r, "saved work as %s on %s", shortSHA(commit), branch)
	}
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

// WIPScript commits uncommitted work on the current branch as "WIP: <msg>" and pushes it, but
// only when the current branch is the expected thread branch and not the default branch. It
// prints "pushed <sha>" or "clean". Exit 3 = refused (wrong branch).
func WIPScript(expectBranch, defaultBranch, message string) []string {
	q := func(v string) string { return "'" + strings.ReplaceAll(v, "'", `'"'"'`) + "'" }
	script := `set -eu
cur=$(git rev-parse --abbrev-ref HEAD)
if [ "$cur" != ` + q(expectBranch) + ` ] || [ "$cur" = ` + q(defaultBranch) + ` ] || [ "$cur" = HEAD ]; then
  echo "refused: on $cur" >&2; exit 3
fi
if [ -z "$(git status --porcelain)" ]; then
  if git rev-parse --verify -q "@{u}" >/dev/null && [ -z "$(git log @{u}.. --oneline)" ]; then echo clean; exit 0; fi
else
  git add -A
  git -c user.name="galaxia" -c user.email="noreply@ton618.dev" commit -q --no-verify -m ` + q("WIP: "+message) + `
fi
git push -q -u origin "HEAD:refs/heads/$cur"
echo "pushed $(git rev-parse HEAD)"`
	return []string{"/bin/bash", "-c", script}
}
