package turn_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-347: a cloud sandbox gets the server's `ton` CLI at turn start. The harness here runs
// `command -v ton` and `ton --version` with the turn's own env (PATH, HOME), the way the agent's
// shell does, and the turn's Setup block says the CLI was installed. A server without a bundle
// says so in one quiet skipped step and the turn still runs.

// cloudAgentShell runs script with the env an agent process in the sandbox gets: the sandbox
// HOME, the machine PATH, then the turn's ExtraEnv on top (PATH, TON618_*).
func cloudAgentShell(t *testing.T, home string, req harness.TurnRequest, script string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	for k, v := range req.ExtraEnv {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func tonCLIStep(st *protocol.ThreadCheckoutStatus) *protocol.CheckoutStep {
	if st == nil {
		return nil
	}
	for i := range st.Steps {
		if st.Steps[i].ID == protocol.CheckoutStepTonCLI {
			return &st.Steps[i]
		}
	}
	return nil
}

func TestCloudTurnInstallsTheServersTonCLIOnTheAgentPath(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	ctx := context.Background()
	e := newCloudTurnEnv(t, bareRemote(t), nil)
	home := e.f.mach.home

	// The server: a stand-in for /api/threads/<id> so the synced CLI can talk to it with the
	// turn's token, the way `ton threads whoami` does from a sandbox.
	var mu sync.Mutex
	var seenAuth []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"th-cloud","title":"Skills"}`))
	}))
	t.Cleanup(api.Close)

	// The bundle a packaged server ships at <bin>/../share/ton618/cli.js: a tiny self-contained
	// stand-in that prints its version and calls the API with the turn's token.
	bundle := filepath.Join(t.TempDir(), "share", "ton618", "cli.js")
	if err := os.MkdirAll(filepath.Dir(bundle), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundle, []byte(`#!/usr/bin/env node
const [cmd, sub] = process.argv.slice(2);
if (cmd === '--version') { console.log('ton v-test'); process.exit(0); }
if (cmd === 'threads' && sub === 'whoami') {
  const res = await fetch(process.env.TON618_API_URL + '/api/threads/' + process.env.TON618_THREAD_ID,
    { headers: { Authorization: 'Bearer ' + process.env.TON618_TOKEN } });
  const th = await res.json();
  console.log('thread ' + th.id + ' (' + th.title + ')');
  process.exit(res.ok ? 0 : 1);
}
process.exit(2);
`), 0o644); err != nil {
		t.Fatal(err)
	}
	e.coord.SetCLIBundlePath(bundle)

	var runs []string
	var runErr error
	*e.onRun = func(req harness.TurnRequest) {
		// The test API stands in for TON618_CLOUD_SERVER_URL; everything else is the turn's.
		env := harness.TurnRequest{ExtraEnv: map[string]string{}}
		for k, v := range req.ExtraEnv {
			env.ExtraEnv[k] = v
		}
		env.ExtraEnv["TON618_API_URL"] = api.URL
		out, err := cloudAgentShell(t, home, env, `command -v ton && ton --version && ton threads whoami`)
		runs, runErr = append(runs, out), err
	}

	rec, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "use ton"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		tr := e.f.store.turns[rec.ID]
		t.Fatalf("harness runs = %d (turn %s %s: %s)", len(runs), tr.Status, tr.ErrorCode, tr.ErrorMessage)
	}
	want := filepath.Join(home, ".ton618", "bin", "ton")
	if runErr != nil || !strings.HasPrefix(runs[0], want+"\nton v-test\nthread th-cloud (Skills)") {
		t.Fatalf("agent shell = %q (%v), want `ton` at %s, its version and whoami", runs[0], runErr, want)
	}
	req := (*e.reqs)[0]
	if tok := req.ExtraEnv["TON618_TOKEN"]; tok == "" || len(seenAuth) != 1 || seenAuth[0] != "Bearer "+tok {
		t.Fatalf("ton called the API with %v, want the turn token %q", seenAuth, tok)
	}
	if !strings.HasPrefix(req.ExtraEnv["PATH"], filepath.Join(home, ".ton618", "bin")+":") {
		t.Fatalf("agent PATH = %q, want the synced CLI first", req.ExtraEnv["PATH"])
	}
	st := e.lastCheckout()
	if s := tonCLIStep(st); s == nil || s.Status != protocol.CheckoutStepCompleted || s.Label != "Install ton CLI" {
		t.Fatalf("ton CLI step = %+v in %+v", s, st)
	}
	if st.Phase != protocol.CheckoutPhaseReady {
		t.Fatalf("setup phase = %q, want ready", st.Phase)
	}
	if saved := e.cs.setup[rec.ID]; tonCLIStep(saved) == nil {
		t.Fatalf("the turn's saved Setup block lacks the ton CLI step: %+v", saved)
	}

	// The next turn on the same sandbox: CLI unchanged, nothing to say, `ton` still there.
	rec2, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "again"})
	if err != nil {
		t.Fatal(err)
	}
	_ = e.coord.WaitThreadIdle(ctx, "th-cloud")
	if len(runs) != 2 || !strings.HasPrefix(runs[1], want+"\n") {
		t.Fatalf("second turn agent shell = %v", runs)
	}
	if saved := e.cs.setup[rec2.ID]; tonCLIStep(saved) != nil {
		t.Fatalf("an up-to-date CLI must not add a step: %+v", tonCLIStep(saved))
	}
}

func TestCloudTurnWithoutABundleSaysSoAndStillRuns(t *testing.T) {
	ctx := context.Background()
	e := newCloudTurnEnv(t, bareRemote(t), nil)
	rec, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	if len(*e.reqs) != 1 {
		tr := e.f.store.turns[rec.ID]
		t.Fatalf("harness runs = %d (turn %s %s: %s)", len(*e.reqs), tr.Status, tr.ErrorCode, tr.ErrorMessage)
	}
	st := e.lastCheckout()
	s := tonCLIStep(st)
	if s == nil || s.Status != protocol.CheckoutStepSkipped || s.Detail != "skipped: this server has no ton CLI bundle" {
		t.Fatalf("ton CLI step = %+v, want a quiet skipped note", s)
	}
	if st.Phase != protocol.CheckoutPhaseReady {
		t.Fatalf("setup phase = %q, want ready (a missing CLI never fails the setup)", st.Phase)
	}
	// Said once per sandbox: the next turn on it stays quiet.
	rec2, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "again"})
	if err != nil {
		t.Fatal(err)
	}
	_ = e.coord.WaitThreadIdle(ctx, "th-cloud")
	if saved := e.cs.setup[rec2.ID]; tonCLIStep(saved) != nil {
		t.Fatalf("reused sandbox repeats the no-bundle note: %+v", tonCLIStep(saved))
	}
}
