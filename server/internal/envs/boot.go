package envs

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// Boot paths inside a machine.
const (
	LogDir      = WorkspaceRoot + "/.ton618/logs"
	BootLogFile = LogDir + "/boot.log"
	// EventBootWarning is the telemetry event for a degraded boot (failed phase, startup entry
	// not ready); the machine still comes up.
	EventBootWarning = "boot.warning"
	// initMarker marks a checkout whose initialize succeeded (lives in .git, so it travels
	// with prebuild snapshots and never shows up in git status).
	initMarker = ".git/ton618-initialized"
	// cloneTimeout bounds a clone; fetchTimeout a fetch + fast-forward.
	cloneTimeout = 30 * time.Minute
	fetchTimeout = 10 * time.Minute
	quickTimeout = 30 * time.Second
)

// BootReport is what RunBoot did, per repository and startup entry.
type BootReport struct {
	Repos    []RepoBootResult    `json:"repos"`
	Startup  []StartupBootResult `json:"startup"`
	Warnings []string            `json:"warnings"`
}

// RepoBootResult is one repository's setup phase.
type RepoBootResult struct {
	URL        string `json:"url"`
	Path       string `json:"path"`
	Phase      string `json:"phase"`  // clone+initialize | initialize | refresh | none | lazy
	Status     string `json:"status"` // ok | failed | timeout | skipped
	HeadMoved  bool   `json:"headMoved,omitempty"`
	Detail     string `json:"detail,omitempty"`
	DurationMS int64  `json:"durationMs"`
}

// StartupBootResult is one startup entry.
type StartupBootResult struct {
	Name       string `json:"name"`
	Port       int    `json:"port,omitempty"`
	Status     string `json:"status"` // ready | listening | failed | not_ready
	Detail     string `json:"detail,omitempty"`
	DurationMS int64  `json:"durationMs"`
}

// Note is the workspace note an agent gets after boot (which startup entries came up,
// which are listening, which never became ready, and failed setup phases).
func (r BootReport) Note() string {
	var b strings.Builder
	for _, s := range r.Startup {
		switch s.Status {
		case "listening":
			fmt.Fprintf(&b, "- %s: listening on port %d\n", s.Name, s.Port)
		case "ready":
			fmt.Fprintf(&b, "- %s: ready\n", s.Name)
		case "failed":
			fmt.Fprintf(&b, "- %s: failed (%s); log %s/%s.log\n", s.Name, s.Detail, LogDir, s.Name)
		default:
			fmt.Fprintf(&b, "- %s: not ready (%s); still running, log %s/%s.log\n", s.Name, s.Detail, LogDir, s.Name)
		}
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(&b, "Warning: %s\n", w)
	}
	return strings.TrimSpace(b.String())
}

// RunBoot runs the environment's boot hooks inside a running machine. See Boot.
func (s *Service) RunBoot(ctx context.Context, m machines.Machine, plan machines.BootPlan, fresh bool, progress machines.ProgressFunc) error {
	_, err := s.Boot(ctx, m, plan, fresh, progress)
	return err
}

// Boot runs the boot hooks and returns what happened. Per repository the checkout decides:
//
//   - no checkout (fresh instance without a prebuild of it): `git clone` + branch, then
//     `initialize` under its timeout;
//   - a checkout whose initialize never succeeded: retry initialize;
//   - an initialized checkout (prebuild snapshot, kept volume, restored machine): `git fetch`
//   - `git merge --ff-only`, and `refresh` only when HEAD moved.
//
// Then every startup entry runs in order in its own named background session. Failures never
// fail the boot: they become warnings (boot.warning telemetry + a "setup" progress message).
// fresh is reported in telemetry only; the checkout state is what decides, so a wrong flag can
// never re-clone over work or skip initialize. Boot returns an error only when the machine
// cannot be reached or ctx ends.
func (s *Service) Boot(ctx context.Context, m machines.Machine, plan machines.BootPlan, fresh bool, progress machines.ProgressFunc) (BootReport, error) {
	report := BootReport{Repos: []RepoBootResult{}, Startup: []StartupBootResult{}, Warnings: []string{}}
	if progress == nil {
		progress = func(string, string) {}
	}
	env, ok, err := s.environmentFor(ctx, m)
	if err != nil {
		report.Warnings = append(report.Warnings, "environment unavailable: "+err.Error())
		s.emitBootWarning(m, report, fresh)
		progress("setup", "Environment unavailable; the workspace was not set up")
		return report, nil
	}
	if !ok || (len(env.Spec.Repositories) == 0 && len(env.Spec.Startup) == 0) {
		return report, nil
	}
	if s.exec == nil {
		return report, fmt.Errorf("boot %s: no machine executor configured", m.ID)
	}
	tgt, err := s.exec.Target(ctx, m)
	if err != nil {
		return report, fmt.Errorf("boot %s: %w", m.ID, err)
	}
	ctx, end := s.tracer.StartSpan(ctx, "machine.boot_hooks")
	defer func() {
		end(ctx.Err(), map[string]any{"machineId": m.ID, "fresh": fresh, "warnings": len(report.Warnings), "prebuildId": plan.PrebuildID})
	}()

	envVars := map[string]string{}
	for k, v := range env.Spec.EnvVars {
		envVars[k] = v
	}
	for k, v := range plan.Env {
		envVars[k] = v
	}
	b := &booter{tgt: tgt, env: envVars, poll: s.readinessPoll}
	b.mkdirLogs(ctx)

	for _, r := range env.Spec.Repositories {
		if r.Lazy {
			report.Repos = append(report.Repos, RepoBootResult{URL: r.URL, Path: RepoPath(r), Phase: "lazy", Status: "skipped"})
			continue
		}
		name := RepoName(r.URL)
		progress("setup", "Setting up "+name+"…")
		res := b.setupRepo(ctx, r)
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		report.Repos = append(report.Repos, res)
		if res.Status != "ok" {
			w := fmt.Sprintf("%s: %s %s", name, res.Phase, res.Status)
			if res.Detail != "" {
				w += " (" + res.Detail + ")"
			}
			report.Warnings = append(report.Warnings, w)
			progress("setup", "Setup of "+name+" failed; continuing in a degraded workspace")
		}
	}

	for _, t := range env.Spec.Startup {
		progress("setup", "Starting "+t.Name+"…")
		res := b.startTask(ctx, env.Spec, t)
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		report.Startup = append(report.Startup, res)
		switch res.Status {
		case "failed":
			report.Warnings = append(report.Warnings, fmt.Sprintf("startup %s failed (%s)", t.Name, res.Detail))
		case "not_ready":
			report.Warnings = append(report.Warnings, fmt.Sprintf("startup %s not ready (%s)", t.Name, res.Detail))
		}
	}
	if len(report.Warnings) > 0 {
		s.emitBootWarning(m, report, fresh)
		progress("setup", fmt.Sprintf("Workspace set up with %d warning(s)", len(report.Warnings)))
	} else {
		progress("setup", "Workspace ready")
	}
	return report, nil
}

func (s *Service) emitBootWarning(m machines.Machine, r BootReport, fresh bool) {
	s.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: EventBootWarning, Source: "envs", Time: s.now(),
		WorkspaceID: m.WorkspaceID, MachineID: m.ID, Severity: "warn",
		Data: map[string]any{"warnings": r.Warnings, "note": r.Note(), "environmentId": m.EnvironmentID,
			"generation": m.Generation, "fresh": fresh},
	})
}

// booter runs boot steps on one machine target. Every command goes through ExecStream and
// is bounded inside the machine by coreutils `timeout`, so a dropped connection or a killed
// `docker exec` client never leaves a setup script running past its limit.
type booter struct {
	tgt  target.ExecutionTarget
	env  map[string]string
	poll time.Duration
	// log receives every output line (prebuild build logs); nil = drop.
	log func(string)
}

// runResult is a finished command with its combined output tail.
type runResult struct {
	ExitCode int
	TimedOut bool
	Output   string // last outputTail bytes of stdout+stderr
	Err      error  // transport error (machine unreachable, ctx ended)
}

const outputTail = 16 << 10

// run executes a bash script under timeout; output is appended to boot.log and the build log.
func (b *booter) run(ctx context.Context, cwd, script string, timeout time.Duration) runResult {
	return b.exec(ctx, cwd, script, timeout, true)
}

// probe runs an internal state query whose output never goes to the logs.
func (b *booter) probe(ctx context.Context, cwd, script string, timeout time.Duration) runResult {
	return b.exec(ctx, cwd, script, timeout, false)
}

func (b *booter) exec(ctx context.Context, cwd, script string, timeout time.Duration, logged bool) runResult {
	secs := int(timeout / time.Second)
	if secs < 1 {
		secs = 1
	}
	wrapped := script
	if logged {
		wrapped = "{\n" + script + "\n} 2>&1 | { tee -a " + target.ShellQuote(BootLogFile) + " 2>/dev/null || cat; }\nexit \"${PIPESTATUS[0]}\""
	}
	var mu sync.Mutex
	var out []byte
	res, err := machineexec.Run(ctx, b.tgt, target.ExecRequest{
		Command: "timeout",
		// Non-login bash: a login shell resets PATH from /etc/profile and would drop the
		// image's PATH (/opt/ton618/bin, ~/.local/bin).
		Args: []string{"-k", "10", strconv.Itoa(secs), "bash", "-c", wrapped},
		Cwd:  cwd,
		Env:  b.env,
	}, timeout+time.Minute, func(_ string, line string) {
		mu.Lock()
		out = append(out, line...)
		out = append(out, '\n')
		if len(out) > outputTail {
			out = append([]byte(nil), textcut.End(out, outputTail)...)
		}
		mu.Unlock()
		if logged && b.log != nil {
			b.log(line)
		}
	})
	mu.Lock()
	rr := runResult{ExitCode: res.ExitCode, TimedOut: res.TimedOut || res.ExitCode == 124 || res.ExitCode == 137, Output: string(out), Err: err}
	mu.Unlock()
	if err != nil && rr.ExitCode == 0 {
		rr.ExitCode = -1
	}
	return rr
}

func (r runResult) status(timeout time.Duration) (status, detail string) {
	switch {
	case r.Err != nil:
		return "failed", r.Err.Error()
	case r.TimedOut:
		return "timeout", fmt.Sprintf("timed out after %s", timeout)
	case r.ExitCode != 0:
		d := fmt.Sprintf("exit %d", r.ExitCode)
		if tail := lastLines(r.Output, 3); tail != "" {
			d += ": " + tail
		}
		return "failed", d
	}
	return "ok", ""
}

// value returns the last "KEY=value" line for key in the output.
func (r runResult) value(key string) string {
	lines := strings.Split(r.Output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), key+"="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.TrimSpace(strings.Join(lines, " | "))
}

func (b *booter) mkdirLogs(ctx context.Context) {
	_, _ = machineexec.Run(ctx, b.tgt, target.ExecRequest{Command: "mkdir", Args: []string{"-p", LogDir}}, quickTimeout, nil)
}

// setupRepo brings one repository to a usable state (see Service.Boot).
func (b *booter) setupRepo(ctx context.Context, r machines.EnvironmentRepo) RepoBootResult {
	start := time.Now()
	p := RepoPath(r)
	q := target.ShellQuote
	res := RepoBootResult{URL: r.URL, Path: p}
	done := func(status, detail string) RepoBootResult {
		res.Status, res.Detail, res.DurationMS = status, detail, time.Since(start).Milliseconds()
		return res
	}

	cur := b.probe(ctx, "/", fmt.Sprintf(
		`if [ -d %[1]s/.git ]; then if [ -e %[1]s/%[2]s ]; then echo STATE=initialized; else echo STATE=present; fi; echo "HEAD=$(git -C %[1]s rev-parse -q --verify HEAD || true)"; else echo STATE=missing; fi`,
		q(p), initMarker), quickTimeout)
	if cur.Err != nil {
		res.Phase = "probe"
		return done("failed", cur.Err.Error())
	}
	state, head := cur.value("STATE"), cur.value("HEAD")

	switch state {
	case "missing":
		res.Phase = "clone+initialize"
		branch := ""
		if r.Branch != "" {
			branch = "--branch " + q(r.Branch) + " "
		}
		clone := b.run(ctx, WorkspaceRoot, fmt.Sprintf("export GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=%s\nmkdir -p -- %s && git clone %s-- %s %s",
			target.GitAllowProtocol, q(path.Dir(p)), branch, q(CloneURL(r.URL)), q(p)), cloneTimeout)
		if st, d := clone.status(cloneTimeout); st != "ok" {
			return done(st, "clone: "+d)
		}
		return done(b.initialize(ctx, r, p))
	case "present":
		// A failed initialize is retried on the existing checkout until a run succeeds.
		res.Phase = "initialize"
		b.fastForward(ctx, p)
		return done(b.initialize(ctx, r, p))
	}

	newHead := b.fastForward(ctx, p)
	res.HeadMoved = newHead != "" && newHead != head
	if !res.HeadMoved || strings.TrimSpace(r.Scripts.Refresh) == "" {
		res.Phase = "none"
		if res.HeadMoved {
			res.Phase = "refresh"
		}
		return done("ok", "")
	}
	res.Phase = "refresh"
	timeout := time.Duration(RefreshTimeout(r)) * time.Second
	return done(b.run(ctx, p, r.Scripts.Refresh, timeout).status(timeout))
}

// initialize runs the initialize script and marks the checkout initialized on success.
func (b *booter) initialize(ctx context.Context, r machines.EnvironmentRepo, p string) (string, string) {
	if strings.TrimSpace(r.Scripts.Initialize) != "" {
		timeout := time.Duration(InitializeTimeout(r)) * time.Second
		if st, d := b.run(ctx, p, r.Scripts.Initialize, timeout).status(timeout); st != "ok" {
			return st, d
		}
	}
	mark := b.probe(ctx, p, ": > "+target.ShellQuote(p+"/"+initMarker), quickTimeout)
	if st, d := mark.status(quickTimeout); st != "ok" {
		return st, "mark initialized: " + d
	}
	return "ok", ""
}

// fastForward fetches and fast-forwards the checked-out branch to its upstream (never
// discarding local work) and returns the resulting HEAD.
func (b *booter) fastForward(ctx context.Context, p string) string {
	res := b.run(ctx, p, `export GIT_TERMINAL_PROMPT=0
git fetch --quiet origin || echo "fetch failed; using the existing checkout"
if git symbolic-ref -q HEAD >/dev/null && git rev-parse -q --verify "@{u}" >/dev/null; then
	git merge --ff-only --quiet "@{u}" || echo "cannot fast-forward; keeping local commits"
fi
echo "HEAD=$(git rev-parse -q --verify HEAD || true)"`, fetchTimeout)
	return res.value("HEAD")
}

// startTask launches a startup entry in its named background session and waits for it:
// a port entry is ready once the port accepts connections (and keeps running), any entry is
// ready when it exits 0, failed when it exits non-zero, and not ready (left running) when its
// timeout elapses first.
func (b *booter) startTask(ctx context.Context, spec machines.EnvironmentSpec, t machines.StartupTask) StartupBootResult {
	start := time.Now()
	res := StartupBootResult{Name: t.Name, Port: t.Port}
	done := func(status, detail string) StartupBootResult {
		res.Status, res.Detail, res.DurationMS = status, detail, time.Since(start).Milliseconds()
		return res
	}
	q := target.ShellQuote
	base := LogDir + "/" + t.Name
	logf, pidf, exitf := base+".log", base+".pid", base+".exit"
	cwd := TaskCwd(spec, t.Cwd)
	// Relaunch: stop a previous session of this entry (same boot re-run), then start a new
	// session (setsid) so it outlives this exec and the daemon stream.
	launch := fmt.Sprintf(`mkdir -p %[1]s
if [ -f %[2]s ]; then old="$(cat %[2]s)"; [ -n "$old" ] && kill -TERM -- "-$old" 2>/dev/null || true; fi
rm -f %[3]s
cd %[4]s
setsid nohup bash -c 'bash -c "$1"; echo $? > "$2"' ton618-startup %[5]s %[3]s > %[6]s 2>&1 < /dev/null &
echo $! > %[2]s
echo PID=$!`, q(LogDir), q(pidf), q(exitf), q(cwd), q(t.Command), q(logf))
	lr := b.run(ctx, "/", launch, quickTimeout)
	if st, d := lr.status(quickTimeout); st != "ok" {
		return done("failed", "launch: "+d)
	}

	portCheck := "false"
	if t.Port > 0 {
		portCheck = fmt.Sprintf("(echo > /dev/tcp/127.0.0.1/%d) 2>/dev/null", t.Port)
	}
	stateCheck := fmt.Sprintf(`if %[1]s; then echo STATE=listening
elif [ -f %[2]s ]; then tail -n 3 %[4]s 2>/dev/null | sed 's/^/LOG: /'; echo "STATE=exited"; echo "CODE=$(cat %[2]s)"
elif kill -0 "$(cat %[3]s 2>/dev/null)" 2>/dev/null; then echo STATE=running
else echo STATE=exited; echo CODE=-1; fi`, portCheck, q(exitf), q(pidf), q(logf))

	timeout := time.Duration(StartupTimeout(t)) * time.Second
	deadline := time.Now().Add(timeout)
	poll := b.poll
	if poll <= 0 {
		poll = time.Second
	}
	for {
		pr := b.probe(ctx, "/", stateCheck, quickTimeout)
		if pr.Err != nil && ctx.Err() != nil {
			return done("not_ready", ctx.Err().Error())
		}
		switch pr.value("STATE") {
		case "listening":
			return done("listening", "")
		case "exited":
			code := pr.value("CODE")
			if code == "0" {
				return done("ready", "")
			}
			return done("failed", "exit "+code+tailHint(pr.logTail()))
		}
		if time.Now().After(deadline) {
			return done("not_ready", fmt.Sprintf("not ready after %s", timeout))
		}
		select {
		case <-ctx.Done():
			return done("not_ready", ctx.Err().Error())
		case <-time.After(poll):
		}
	}
}

// logTail joins the "LOG: " lines of the output.
func (r runResult) logTail() string {
	var out []string
	for _, l := range strings.Split(r.Output, "\n") {
		if v, ok := strings.CutPrefix(l, "LOG: "); ok && strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return strings.Join(out, " | ")
}

func tailHint(s string) string {
	if s == "" {
		return ""
	}
	return ": " + s
}
