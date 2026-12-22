package turn

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Agents on someone's own computer (an own or shared device, an SSH host, the local runtime)
// run the server's `ton`, not whatever is installed there (TON-370). The copy lives in a folder
// ton618 owns and is on PATH only for the agent's process. Cloud sandboxes and machines are
// ton618's own and keep cli_sync.go.

const (
	runtimeCLIPrepareTimeout = 20 * time.Second
	runtimeCLIInstallTimeout = 90 * time.Second
	loginPathTimeout         = 6 * time.Second
	loginPathCachedFor       = 10 * time.Minute
)

// runtimeCLIEnv is what an agent's process needs to run the copy. Zero = leave its environment
// alone.
type runtimeCLIEnv struct {
	path    machineCLIPath
	zshDir  string // set when the person has a .zshenv, which every zsh reads
	zdotdir string // the person's own ZDOTDIR
	login   string // PATH of the person's own shell (Codex)
}

// apply puts the copy first on env's PATH and returns the variables the harness must also hold
// on to in the shells it starts (harness.TurnRequest.ShellEnv).
//
// Checked with the real CLIs: Claude Code runs commands with the PATH we give it. OpenCode does
// too, except that zsh reads the person's .zshenv, so ours runs after it. Codex starts the
// person's login shell or restores a snapshot of it, so its shells need the values themselves.
func (e runtimeCLIEnv) apply(h protocol.HarnessID, env map[string]string) map[string]string {
	if e.path.bin == "" || env == nil {
		return nil
	}
	// A PATH set for the target or the captain, not the one the launch already took from e.path.
	explicit := env["PATH"] != "" && env["PATH"] != joinPaths(e.path.bin, e.path.path)
	e.path.apply(env)
	if h == protocol.HarnessCodex && e.login != "" {
		if explicit {
			env["PATH"] = joinPaths(env["PATH"], e.login)
		} else {
			env["PATH"] = joinPaths(e.path.bin, e.login, e.path.path)
		}
	}
	if h == protocol.HarnessClaudeCode {
		return nil
	}
	if e.zshDir != "" {
		env["TON618_CLI_BIN"] = e.path.bin
		env["TON618_USER_ZDOTDIR"] = firstNonEmptyStr(env["ZDOTDIR"], e.zdotdir, e.path.home)
		env["ZDOTDIR"] = e.zshDir
	}
	if h != protocol.HarnessCodex {
		return nil
	}
	shell := map[string]string{}
	for _, k := range []string{"PATH", "TON618_CLI_BIN", "TON618_USER_ZDOTDIR", "ZDOTDIR"} {
		if v := env[k]; v != "" {
			shell[k] = v
		}
	}
	return shell
}

type loginPathEntry struct {
	epoch, path string
	at          time.Time
}

type runtimeCLIUse struct {
	epoch string
	key   string // "" = the last attempt failed
	env   runtimeCLIEnv
	// An upload that timed out isn't tried again before cliSyncRetryAfter: every turn would wait
	// for it.
	slow   *runtimeCLIError
	slowAt time.Time
}

// runtimeCLIs remembers, per target, the copy its last turn used and its login shell's PATH.
type runtimeCLIs struct {
	mu    sync.Mutex
	used  map[string]runtimeCLIUse
	login map[string]loginPathEntry
	told  map[string]string // per thread: the reason its transcript already gives
}

// tell reports whether threadID still has to hear reason ("" = its agent has the CLI again).
func (r *runtimeCLIs) tell(threadID, reason string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.told[threadID] == reason {
		return false
	}
	if r.told == nil {
		r.told = make(map[string]string)
	}
	r.told[threadID] = reason
	return reason != ""
}

func (r *runtimeCLIs) last(targetID string) runtimeCLIUse {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.used[targetID]
}

// note records the last outcome and reports whether it changed.
func (r *runtimeCLIs) note(targetID string, u runtimeCLIUse) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.used == nil {
		r.used = make(map[string]runtimeCLIUse)
	}
	prev, seen := r.used[targetID]
	r.used[targetID] = u
	return !seen || prev.key != u.key
}

// prepareRuntimeCLI makes the server's `ton` ready for one turn. When it can't, the turn still
// runs and its transcript says why.
func (c *Coordinator) prepareRuntimeCLI(ctx context.Context, l turnLaunch, h protocol.HarnessID, res *turnResources) runtimeCLIEnv {
	start := time.Now()
	b, ok := c.cliBundle.current()
	if !ok {
		if c.cliBundle.wasSought() {
			c.noteNoCLI(ctx, l, "this server has no copy to hand out", true)
		}
		return runtimeCLIEnv{}
	}
	env, installed, cerr := c.ensureRuntimeCLI(ctx, l.execTarget, l.tgtCfg, b)
	if ctx.Err() != nil {
		return env
	}
	var err error
	reason := ""
	if cerr != nil {
		err, reason = cerr, cerr.reason
		log.Printf("target %s: ton CLI for agents: %s", l.tgtCfg.ID, sanitizeSetupDetail(firstNonEmptyStr(cerr.detail, cerr.reason)))
	}
	c.noteNoCLI(ctx, l, reason, env.path.bin == "")
	res.addSpan("runtime.cli", start, err, map[string]any{"installed": installed})
	if h == protocol.HarnessCodex && env.path.bin != "" {
		env.login = c.loginShellPath(ctx, l.execTarget, l.tgtCfg)
	}
	return env
}

// ensureRuntimeCLI checks the copy and installs it when it is missing or damaged. The computer
// isn't ours, so it is checked at every turn start; an intact copy is never uploaded again.
func (c *Coordinator) ensureRuntimeCLI(ctx context.Context, tgt target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, b cliBundle) (env runtimeCLIEnv, installed bool, err *runtimeCLIError) {
	key, device := runtimeCLIKey(b), deviceName(tgtCfg)
	facts, err := runRuntimeCLIScript(ctx, tgt, device, runtimeCLIPrepareScript(key), nil, runtimeCLIPrepareTimeout)
	use := runtimeCLIUse{epoch: c.nodeEpoch(tgtCfg.NodeID)}
	if err == nil && facts["state"] == "missing" {
		if last := c.runtimeCLI.last(tgtCfg.ID); last.slow != nil && last.epoch == use.epoch && time.Since(last.slowAt) < cliSyncRetryAfter {
			return runtimeCLIEnv{}, false, last.slow
		}
		if facts, err = runRuntimeCLIScript(ctx, tgt, device, runtimeCLIInstallScript(key), b.data, runtimeCLIInstallTimeout); err == nil {
			installed = true
			log.Printf("target %s: installed ton CLI %s for agents", tgtCfg.ID, shortSHA(b.sha))
		} else if reTimedOut.MatchString(err.detail) {
			use.slow, use.slowAt = err, time.Now()
		}
	}
	if err == nil {
		// Without Node.js the folder still goes on PATH: its `ton` says why it can't run.
		home := strings.TrimRight(facts["home"], "/")
		dir := home + "/.ton618/agent-cli/" + key
		env = runtimeCLIEnv{path: machineCLIPath{home: home, path: facts["path"], bin: dir + "/bin"}, zdotdir: facts["zdotdir"]}
		if facts["zshenv"] == "1" {
			env.zshDir = dir + "/zsh"
		}
		if facts["state"] == "ready" {
			use.key, use.env = key, env
		} else {
			err = nodeReason(device, facts["tried"])
		}
	}
	if ctx.Err() == nil && c.runtimeCLI.note(tgtCfg.ID, use) {
		c.tonProbe.invalidate(tgtCfg.ID)
		c.gitCredProbe.invalidate(tgtCfg.ID)
	}
	return env, installed, err
}

func runRuntimeCLIScript(ctx context.Context, tgt target.ExecutionTarget, device, script string, stdin []byte, timeout time.Duration) (map[string]string, *runtimeCLIError) {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Stdin: stdin, Cwd: "/", Timeout: timeout})
	if err != nil {
		return nil, copyReason(device, err.Error())
	}
	if res == nil || res.ExitCode != 0 {
		return nil, copyReason(device, execFailure(res))
	}
	facts := parseKeyValues(res.Stdout)
	if facts["state"] != "missing" && (facts["state"] == "" || !strings.HasPrefix(facts["home"], "/")) {
		return nil, copyReason(device, "unexpected answer from "+device)
	}
	return facts, nil
}

// runtimeCLIError is a reason the person can act on; detail is for the log.
type runtimeCLIError struct{ reason, detail string }

func (e *runtimeCLIError) Error() string { return e.reason }

var reNoWrite = regexp.MustCompile(`(?i)permission denied|read-only file system|operation not permitted`)

func copyReason(device, detail string) *runtimeCLIError {
	e := &runtimeCLIError{detail: detail}
	switch {
	case reDiskFull.MatchString(detail):
		e.reason = "no space left on " + device
	case reNoWrite.MatchString(detail):
		e.reason = "~/.ton618 on " + device + " can't be written to"
	case reOffline.MatchString(detail):
		e.reason = device + " went offline"
	case reTimedOut.MatchString(detail):
		e.reason = "copying it to " + device + " timed out"
	default:
		e.reason = shortCheckoutReason(sanitizeSetupDetail(detail))
	}
	return e
}

func nodeReason(device, tried string) *runtimeCLIError {
	need := "Node.js " + minCLINodeVersion + " or later"
	v := strings.TrimPrefix(strings.TrimSpace(tried), "v")
	switch {
	case v == "":
		return &runtimeCLIError{reason: need + " isn't installed on " + device}
	case olderThan(v, minCLINodeVersion):
		return &runtimeCLIError{reason: fmt.Sprintf("it needs %s, %s has %s", need, device, v)}
	}
	return &runtimeCLIError{reason: "it didn't start with Node.js " + v + " on " + device}
}

// olderThan compares major.minor.
func olderThan(v, min string) bool {
	var a, b [2]int
	_, _ = fmt.Sscanf(v, "%d.%d", &a[0], &a[1])
	_, _ = fmt.Sscanf(min, "%d.%d", &b[0], &b[1])
	return a[0] < b[0] || a[0] == b[0] && a[1] < b[1]
}

// noteNoCLI records why the agent has no current `ton`, as one line on the turn; a thread
// hears the same reason once. ownCLI: it falls back to the `ton` installed there, if any.
func (c *Coordinator) noteNoCLI(ctx context.Context, l turnLaunch, reason string, ownCLI bool) {
	norm, turnID := l.norm, l.turnRecord.ID
	if !c.runtimeCLI.tell(l.thread.ID, reason) || norm == nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	callID := "runtime-cli-" + turnID
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_started", TurnID: turnID, CallID: callID, ToolName: protocol.RuntimeCLIToolName,
		Input: map[string]any{"reason": reason, "ownCli": ownCLI}, StartedAt: now,
	})
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_completed", TurnID: turnID, CallID: callID, ToolName: protocol.RuntimeCLIToolName,
		Status: string(protocol.ToolCallCompleted), CompletedAt: now,
	})
}

// loginShellPath is the PATH of the person's own shell on the target ("" = unknown).
func (c *Coordinator) loginShellPath(ctx context.Context, tgt target.ExecutionTarget, tgtCfg protocol.ExecutionTarget) string {
	epoch, r := c.nodeEpoch(tgtCfg.NodeID), &c.runtimeCLI
	r.mu.Lock()
	e, ok := r.login[tgtCfg.ID]
	r.mu.Unlock()
	if ok && e.epoch == epoch && time.Since(e.at) < loginPathCachedFor {
		return e.path
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: loginPathScript, Shell: true, Cwd: "/", Timeout: loginPathTimeout})
	if ctx.Err() != nil {
		return ""
	}
	e = loginPathEntry{epoch: epoch, at: time.Now()}
	if err == nil && res != nil {
		e.path = parseKeyValues(res.Stdout)["ton618_login_path"]
	}
	r.mu.Lock()
	if r.login == nil {
		r.login = make(map[string]loginPathEntry)
	}
	r.login[tgtCfg.ID] = e
	r.mu.Unlock()
	return e.path
}

// lastRuntimeCLI is what the last turn on the target used, for side requests that start an agent
// without a turn (/btw, titles). Zero when that turn had none.
func (c *Coordinator) lastRuntimeCLI(tgtCfg protocol.ExecutionTarget) runtimeCLIEnv {
	u := c.runtimeCLI.last(tgtCfg.ID)
	c.runtimeCLI.mu.Lock()
	e := c.runtimeCLI.login[tgtCfg.ID]
	c.runtimeCLI.mu.Unlock()
	epoch := c.nodeEpoch(tgtCfg.NodeID)
	if u.key == "" || u.epoch != epoch {
		return runtimeCLIEnv{}
	}
	if e.epoch == epoch {
		u.env.login = e.path
	}
	return u.env
}

// joinPaths joins PATH lists in order, keeping the first of each absolute entry.
func joinPaths(lists ...string) string {
	seen := map[string]bool{}
	var out []string
	for _, p := range strings.Split(strings.Join(lists, ":"), ":") {
		if strings.HasPrefix(p, "/") && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return strings.Join(out, ":")
}
