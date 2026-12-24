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
// the thread's own branch and push. It must never touch the default branch or another branch,
// and never publish a file on the cloud secret deny list.
type WorkSaver interface {
	SaveWork(ctx context.Context, st *Started, threadID string) (SavedWork, error)
}

// SavedWork is what a WorkSaver did. Nothing pushed and nothing left out = there was nothing to save.
type SavedWork struct {
	Branch string
	Commit string // the pushed commit ("" = nothing was pushed)
	// NotSaved names the secret files that stayed behind. Names only, never content.
	NotSaved []string
	// Complete: there is a proof that the remote has exactly this branch, and that nothing that a person or an agent made
	// exists only in the sandbox, except NotSaved. Doubt says what is missing for it.
	Complete bool
	Doubt    string
	// Pulls: the pull requests on GitHub that have the work, where no branch has it any more (TON-469).
	Pulls []int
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

type ownWorkKey struct{}

// WithOwnWorkOnly asks a WorkSaver for the proof of one thread's work, beside the threads others that work or worked in the
// same sandbox (TON-430). Such a proof says nothing about the disk as a whole.
func WithOwnWorkOnly(ctx context.Context, others []db.CloudMember) context.Context {
	return context.WithValue(ctx, ownWorkKey{}, others)
}

// OwnWorkOnly returns the others of WithOwnWorkOnly. ok: it was used.
func OwnWorkOnly(ctx context.Context) (others []db.CloudMember, ok bool) {
	others, ok = ctx.Value(ownWorkKey{}).([]db.CloudMember)
	return others, ok
}

type sharedDiskKey struct{}

// withSharedDisk tells a WorkSaver that several threads work or worked on this disk. The thread whose work it saves may no
// longer be one of them, so the save does not depend on what a command in the sandbox may do.
func withSharedDisk(ctx context.Context) context.Context {
	return context.WithValue(ctx, sharedDiskKey{}, true)
}

// OnSharedDisk: see withSharedDisk.
func OnSharedDisk(ctx context.Context) bool {
	shared, _ := ctx.Value(sharedDiskKey{}).(bool)
	return shared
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

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}
