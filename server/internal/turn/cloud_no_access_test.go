package turn_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// What a sandbox costs a person who can't push (TON-419): the warning they read, and the end at its date. Nothing goes
// without a warning that they saw, also when it seems that nothing was made, and what only the checkout hides from git
// is named like any other work.
func TestSandboxOfAPersonWhoCannotPush(t *testing.T) {
	const (
		connect  = "octo/app is public, so it can be cloned. To push, connect GitHub: Settings"
		onlyHere = "Until then, everything that changed is only in this sandbox"
		noRepo   = "Not saved: this thread has no repository, so its files exist only in this sandbox. Download them or connect one"
		helper   = "ton618: no credential for github.com/octo/app: "
	)
	write := func(name string) func(cwd, root string) error {
		return func(cwd, _ string) error { return os.WriteFile(filepath.Join(cwd, name), []byte("work"), 0o600) }
	}
	forDrive := func(_, root string) error {
		return errors.Join(os.MkdirAll(filepath.Join(root, ".drive"), 0o700), os.WriteFile(filepath.Join(root, ".drive", "report.md"), []byte("work"), 0o600))
	}
	nothing := func(string, string) error { return nil }
	about := func(repoURL string) githost.Integration { i, _ := githost.AboutAddress(repoURL); return i }
	hidden := func(cwd, _ string) error { // a tracked file with a local change that git status doesn't show
		file := filepath.Join(cwd, "settings.toml")
		if err := os.WriteFile(file, []byte("default"), 0o600); err != nil {
			return err
		}
		gitT(t, cwd, "add", "settings.toml")
		gitT(t, cwd, "commit", "-qm", "settings")
		gitT(t, cwd, "update-index", "--skip-worktree", "settings.toml")
		return os.WriteFile(file, []byte("only here"), 0o600)
	}
	locked := func(cwd, _ string) error {
		dir := filepath.Join(cwd, "generated")
		return errors.Join(os.Mkdir(dir, 0o700), os.WriteFile(filepath.Join(dir, "report.csv"), []byte("work"), 0o600), os.Chmod(dir, 0))
	}
	for name, tc := range map[string]struct {
		agent   func(cwd, root string) error
		noRepo  bool
		branch  string // "" = the thread's own
		git     string // what the push prints ("" = it works)
		access  turn.GitAccess
		down    bool // the server can't ask the Git host either
		outcome db.CloudSaveOutcome
		texts   []string // of the warning after the save
	}{
		"no account, a file":               {agent: write("work.txt"), git: helper + "connect GitHub", access: turn.GitAccess{Message: connect}, outcome: db.CloudSaveRefused, texts: []string{"Not pushed: " + connect, onlyHere}},
		"no account, a secret file":        {agent: write(".env"), git: helper + "connect GitHub", access: turn.GitAccess{Message: connect}, outcome: db.CloudSaveRefused, texts: []string{connect, onlyHere}},
		"no account, a file for Drive":     {agent: forDrive, git: helper + "connect GitHub", access: turn.GitAccess{Message: connect}, outcome: db.CloudSaveRefused, texts: []string{"report.md"}},
		"no account, nothing made":         {agent: nothing, git: helper + "connect GitHub", access: turn.GitAccess{Message: connect}, outcome: db.CloudSaveRefused, texts: []string{connect}},
		"not enough rights":                {agent: write("work.txt"), git: "remote: Permission to octo/app.git denied to ada.", access: turn.GitAccess{Usable: true}, outcome: db.CloudSaveRefused, texts: []string{"needs write access", onlyHere}},
		"not enough rights, another host":  {agent: write("work.txt"), git: "remote: Permission to octo/app.git denied to ada.", access: turn.GitAccess{Usable: true, About: about("https://gitlab.com/octo/app.git")}, outcome: db.CloudSaveRefused, texts: []string{"It needs write access on gitlab.com", onlyHere}},
		"no such repository":               {agent: write("work.txt"), git: "remote: Repository not found.", access: turn.GitAccess{Usable: true}, outcome: db.CloudSaveRefused, texts: []string{"doesn't exist any more", onlyHere}},
		"the Git host doesn't answer":      {agent: write("work.txt"), git: helper + "github.com didn't answer. Try again", down: true, outcome: db.CloudSaveNoResult, texts: []string{"github.com didn't answer"}},
		"403, and the host is limiting":    {agent: write("work.txt"), git: "The requested URL returned error: 403", down: true, outcome: db.CloudSaveNoResult, texts: []string{"github.com didn't answer"}},
		"the default branch, a file":       {agent: write("work.txt"), branch: "main", outcome: db.CloudSaveRefused, texts: []string{"default branch"}},
		"the default branch, nothing made": {agent: nothing, branch: "main", outcome: db.CloudSaveRefused, texts: []string{"default branch"}},
		"no repository, a file":            {agent: write("work.txt"), noRepo: true, outcome: db.CloudSaveRefused, texts: []string{noRepo}},
		"no repository, nothing made":      {agent: nothing, noRepo: true, outcome: db.CloudSaveRefused, texts: []string{noRepo}},
		"an account, a file":               {agent: write("work.txt"), access: turn.GitAccess{Usable: true}, outcome: db.CloudSaveSaved},
		"an account, a hidden change":      {agent: hidden, access: turn.GitAccess{Usable: true}, outcome: db.CloudSaveRefused, texts: []string{"settings.toml"}},
		"an account, nothing made":         {agent: nothing, access: turn.GitAccess{Usable: true}, outcome: db.CloudSaveSaved},
		"an account, a locked folder":      {agent: locked, access: turn.GitAccess{Usable: true}, outcome: db.CloudSaveUnproven, texts: []string{"Maybe not everything is saved: not everything can be read", "generated"}},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "an account, a locked folder" && os.Geteuid() == 0 {
				t.Skip("root can read every folder")
			}
			ctx, remote := context.Background(), ""
			if !tc.noRepo {
				remote = bareRemote(t)
			}
			root, checkout := "", ""
			e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				checkout = req.Cwd
				return &harness.TurnOutcome{SessionID: "s"}, tc.agent(req.Cwd, root)
			})
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(checkout, "generated"), 0o700) }) // before the folders of this test are removed
			root, e.f.mach.python = e.f.mach.home, true
			th := e.f.store.threads["th-cloud"]
			if tc.noRepo || tc.branch != "" {
				th.Branch = tc.branch
			}
			e.f.store.threads["th-cloud"] = th
			asked := 0
			e.coord.SetGitAccessSource(func(_ context.Context, in turn.GitAccessInput) (turn.GitAccess, error) {
				if !in.Write {
					return turn.GitAccess{OwnComputer: true, Usable: true}, nil // the clone works
				}
				asked++
				if tc.down {
					return turn.GitAccess{}, &turn.GitHostProblem{Message: "github.com didn't answer. Try again", Err: errors.New("timeout")}
				}
				return tc.access, nil
			})
			if tc.git != "" {
				e.f.mach.fail = func(r target.ExecRequest) *target.ExecResult {
					if r.Shell && strings.Contains(r.Command, "push.followTags=false") {
						return &target.ExecResult{ExitCode: 128, Stderr: tc.git}
					}
					return nil
				}
			}
			if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
				t.Fatal(err)
			}
			if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
				t.Fatal(err)
			}
			live, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
			if err != nil {
				t.Fatal(err)
			}
			read := func() db.CloudSandboxRow {
				t.Helper()
				r, err := e.pg.GetCloudSandbox(ctx, live.ID)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			e.svc.EndThread(ctx, "th-cloud", protocol.CloudEndMoved)
			r := read()
			if r.SaveOutcome != tc.outcome || (r.Error == "") != (len(tc.texts) == 0) {
				t.Fatalf("after the save: outcome %q, warning %q, want %q", r.SaveOutcome, r.Error, tc.outcome)
			}
			for _, text := range tc.texts {
				if !strings.Contains(r.Error, text) {
					t.Errorf("the warning %q doesn't say %q", r.Error, text)
				}
			}
			later := func(set string) db.CloudSandboxRow {
				t.Helper()
				if _, err := e.pg.Pool().Exec(ctx, "UPDATE cloud_sandboxes SET "+set+" WHERE id = $1", live.ID); err != nil {
					t.Fatal(err)
				}
				for range 3 {
					e.svc.Reconcile(ctx)
				}
				return read()
			}
			gone := func() bool { return e.drv.State(live.ProviderRef) == "" }
			r = later("last_used_at = NOW() - keep_for - interval '1 day'")
			if gone() != (tc.outcome == db.CloudSaveSaved) {
				t.Fatalf("after its date, nobody saw a warning: sandbox %s, permit %q", r.State, r.EndPermit)
			}
			if tc.outcome == db.CloudSaveSaved {
				return
			}
			// What nothing proves never ends by itself, so no warning about it starts a clock.
			if ok, err := e.svc.PersonWarned(ctx, r.Disk()); err != nil || ok == (tc.outcome == db.CloudSaveUnproven) {
				t.Fatalf("the warning counts: %v, %v", ok, err)
			}
			r = later("warned_at = warned_at - interval '73 hours', save_until = NOW() - interval '4 days'")
			if gone() != (tc.outcome == db.CloudSaveRefused) {
				t.Errorf("73 hours after the warning: sandbox %s, outcome %q, permit %q, %q", r.State, r.SaveOutcome, r.EndPermit, r.Error)
			}
			if files := ""; remote != "" {
				if files = gitT(t, remote, "for-each-ref", "refs/heads/ton/fix"); files != "" && tc.git != "" {
					t.Errorf("something was pushed: %s", files)
				}
			}
		})
	}
}

// The person connects their account after the warning. The save before the end takes the work.
func TestConnectingAnAccountSavesTheWorkBeforeTheEnd(t *testing.T) {
	ctx, remote := context.Background(), bareRemote(t)
	e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		return &harness.TurnOutcome{SessionID: "s"}, os.WriteFile(filepath.Join(req.Cwd, "work.txt"), []byte("work"), 0o600)
	})
	e.coord.SetGitAccessSource(func(_ context.Context, in turn.GitAccessInput) (turn.GitAccess, error) {
		return turn.GitAccess{OwnComputer: !in.Write, Usable: !in.Write, Message: "connect GitHub"}, nil
	})
	e.f.mach.fail = func(r target.ExecRequest) *target.ExecResult {
		if r.Shell && strings.Contains(r.Command, "push.followTags=false") {
			return &target.ExecResult{ExitCode: 128, Stderr: "ton618: no credential for github.com/octo/app: connect GitHub"}
		}
		return nil
	}
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	e.svc.EndThread(ctx, "th-cloud", protocol.CloudEndMoved)
	r, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil || r.SaveOutcome != db.CloudSaveRefused {
		t.Fatalf("outcome %q, %v", r.SaveOutcome, err)
	}
	if ok, err := e.svc.PersonWarned(ctx, r.Disk()); err != nil || !ok {
		t.Fatal(ok, err)
	}
	e.f.mach.mu.Lock()
	e.f.mach.fail = nil // connected
	e.f.mach.mu.Unlock()
	if _, err := e.pg.Pool().Exec(ctx, "UPDATE cloud_sandboxes SET last_used_at = NOW() - keep_for - interval '1 day', warned_at = warned_at - interval '73 hours', save_until = NOW() - interval '4 days' WHERE id = $1", r.ID); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		e.svc.Reconcile(ctx)
	}
	got, err := e.pg.GetCloudSandbox(ctx, r.ID)
	if err != nil || got.State != protocol.CloudSandboxKilled || got.SaveOutcome != db.CloudSaveSaved {
		t.Errorf("sandbox %s, outcome %q, %v", got.State, got.SaveOutcome, err)
	}
	if files := gitT(t, remote, "ls-tree", "-r", "--name-only", "ton/fix"); files != "work.txt" {
		t.Errorf("files on the remote: %q", files)
	}
}

// A full disk is named in plain words, whichever program in the sandbox says it.
func TestAFullDiskIsNamed(t *testing.T) {
	ctx := context.Background()
	e := newCloudSideEnv(t, bareRemote(t), func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		return &harness.TurnOutcome{SessionID: "s"}, os.WriteFile(filepath.Join(req.Cwd, "work.txt"), []byte("work"), 0o600)
	})
	e.f.mach.fail = func(r target.ExecRequest) *target.ExecResult {
		if r.Shell && strings.Contains(r.Command, "GIT_LITERAL_PATHSPECS=1") {
			return &target.ExecResult{ExitCode: 1, Stderr: "mktemp: failed to create directory via template '/tmp/tmp.XXXXXXXXXX': No space left on device"}
		}
		return nil
	}
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	r, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, sandbox.Actor{Kind: protocol.CloudActorUser}, protocol.CloudEndRequest)
	if err == nil || !strings.Contains(err.Error(), "the disk of this sandbox is full, so nothing can be saved") || e.drv.State(r.ProviderRef) == "" {
		t.Fatalf("End: %v", err)
	}
}
