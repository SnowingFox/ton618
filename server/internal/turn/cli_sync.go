package turn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// CLIBundleEnv overrides where the server finds the `ton` CLI bundle it syncs to cloud machines.
const CLIBundleEnv = "TON618_CLI_BUNDLE"

// PackagedCLIBundleRel is where a packaged server ships the `ton` CLI bundle, relative to the
// directory of its binary: /usr/local/bin/ton618-server → /usr/local/share/ton618/cli.js (the
// container image), /opt/ton618/bin/ton618-server → /opt/ton618/share/ton618/cli.js (Lighthouse).
// `make release-server` lays out dist/server the same way.
var PackagedCLIBundleRel = filepath.Join("..", "share", "ton618", "cli.js")

// Machine-side layout of the synced CLI. It lives under $HOME because the machine user does
// not own /opt (the image bakes the CLI there at build time, which goes stale).
//
//	$HOME/.ton618/cli/cli.js        the server's bundle (self-contained: no node_modules)
//	$HOME/.ton618/cli/.sha256       its sha256 (the marker the next sync compares)
//	$HOME/.ton618/cli/package.json  {"type":"module"} so node loads the bundle as ESM
//	$HOME/.ton618/bin/ton           wrapper: node $HOME/.ton618/cli/cli.js "$@"
//	$HOME/.local/bin/ton            -> the wrapper, for login shells (~/.profile adds ~/.local/bin)
const (
	machineCLIBinSuffix = "/.ton618/bin"
	machineImageCLIDir  = "/opt/ton618/cli"
)

const (
	cliProbeTimeout    = 5 * time.Second
	cliInstallTimeout  = 30 * time.Second
	cliSyncRetryAfter  = 10 * time.Minute
	maxCLIBundleBytes  = 16 << 20
	cliWrapperHeredocE = "TON618_WRAPPER_EOF"
)

// LocateCLIBundle returns the `ton` CLI bundle the server syncs to cloud machines, first match:
//
//  1. $TON618_CLI_BUNDLE;
//  2. the packaged layout, <binary dir>/../share/ton618/cli.js, when that file exists
//     (container image, Lighthouse, `make release-server`). A link there is resolved now:
//     Lighthouse points it at the bundle inside each release, and a server keeps syncing its own
//     release's CLI while a newer release is rolled out or rolled back (TON-347);
//  3. apps/cli/dist/cli.js of the repository the server binary was built in
//     (server/bin/ton618-server → ../../apps/cli/dist/cli.js). That bundle may not be built yet:
//     the path is returned whenever the repository layout is found, and is stat'ed again on every
//     machine turn.
//
// It returns "" when no bundle location is known.
func LocateCLIBundle(execPath string) string {
	if p := strings.TrimSpace(os.Getenv(CLIBundleEnv)); p != "" {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	if strings.TrimSpace(execPath) == "" {
		return ""
	}
	dir := filepath.Dir(execPath)
	if p := filepath.Clean(filepath.Join(dir, PackagedCLIBundleRel)); regularFile(p) {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return resolved
		}
		return p
	}
	cliDir := filepath.Join(dir, "..", "..", "apps", "cli")
	if _, err := os.Stat(filepath.Join(cliDir, "package.json")); err != nil {
		return ""
	}
	return filepath.Clean(filepath.Join(cliDir, "dist", "cli.js"))
}

func regularFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}

// DescribeCLIBundle is the boot log line about the `ton` CLI cloud machines get: the bundle's
// path, size and sha256, or why there is none (no `ton` in sandboxes until there is one).
func DescribeCLIBundle(path string) string {
	if strings.TrimSpace(path) == "" {
		return fmt.Sprintf("ton CLI bundle: none (no %s, no %s beside the binary, no source checkout); cloud sandboxes and machines get no `ton` unless their image has one, and agents on other computers use the `ton` installed there", CLIBundleEnv, PackagedCLIBundleRel)
	}
	var src cliBundleSource
	src.setPath(path)
	b, ok := src.current()
	if !ok {
		return fmt.Sprintf("ton CLI bundle: %s is not built yet (make build-cli); agents get no current `ton` until it is", path)
	}
	return fmt.Sprintf("ton CLI bundle: %s (%d bytes, sha256 %s); given to agents on every runtime at turn start", path, len(b.data), shortSHA(b.sha))
}

// SetCLIBundlePath sets the `ton` CLI bundle synced to cloud machines at turn start ("" disables
// the sync). It reads the bundle right away, so a server whose release directory is pruned later
// still has the CLI it booted with.
func (c *Coordinator) SetCLIBundlePath(path string) {
	c.cliBundle.setPath(strings.TrimSpace(path))
	_, _ = c.cliBundle.current()
}

type cliBundle struct {
	data []byte
	sha  string
}

// cliBundleSource reads the CLI bundle from disk: one stat per call, re-read and re-hashed only
// when the file changed, so a `make build-cli` reaches machines without a server restart.
type cliBundleSource struct {
	mu      sync.Mutex
	sought  bool // the server looked for a bundle at boot (SetCLIBundlePath)
	path    string
	modTime time.Time
	size    int64
	bundle  cliBundle
}

func (s *cliBundleSource) setPath(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path, s.sought = p, true
	s.modTime, s.size, s.bundle = time.Time{}, 0, cliBundle{}
}

// wasSought is false for a coordinator nobody gave a bundle path.
func (s *cliBundleSource) wasSought() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sought
}

// current returns the bundle to sync. While the file is missing or unreadable (a rebuild
// deletes dist/ first) the last bundle read stays current.
func (s *cliBundleSource) current() (cliBundle, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return cliBundle{}, false
	}
	last := s.bundle
	fi, err := os.Stat(s.path)
	if err != nil || fi.IsDir() || fi.Size() == 0 || fi.Size() > maxCLIBundleBytes {
		return last, last.sha != ""
	}
	if last.sha != "" && fi.ModTime().Equal(s.modTime) && fi.Size() == s.size {
		return last, true
	}
	data, err := os.ReadFile(s.path)
	if err != nil || len(data) == 0 {
		return last, last.sha != ""
	}
	sum := sha256.Sum256(data)
	s.bundle = cliBundle{data: data, sha: hex.EncodeToString(sum[:])}
	s.modTime, s.size = fi.ModTime(), fi.Size()
	return s.bundle, true
}

// keyedLocks serializes work per key (one machine, one checkout) without blocking other keys.
type keyedLocks struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

func (k *keyedLocks) lock(key string) func() {
	k.mu.Lock()
	if k.m == nil {
		k.m = make(map[string]*sync.Mutex)
	}
	l := k.m[key]
	if l == nil {
		l = &sync.Mutex{}
		k.m[key] = l
	}
	k.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// machineCLIPath is what an agent's PATH needs for the synced CLI to win: the machine's HOME
// (the wrapper lives in $HOME/.ton618/bin) and the PATH its commands run with. Zero value =
// leave PATH alone (no synced CLI on the machine).
type machineCLIPath struct {
	home, path string
	bin        string // the folder to put first ("" = $HOME/.ton618/bin); set on personal computers
}

// apply puts $HOME/.ton618/bin first on env's PATH (an explicit PATH in env, else the
// machine's own).
func (p machineCLIPath) apply(env map[string]string) {
	if p.home == "" || env == nil {
		return
	}
	base := strings.TrimSpace(env["PATH"])
	if base == "" {
		base = p.path
	}
	if p.bin != "" {
		env["PATH"] = joinPaths(p.bin, base)
		return
	}
	if v := machineAgentPath(p.home, base); v != "" {
		env["PATH"] = v
	}
}

// cliSyncState is what the server knows about the CLI on one machine connection.
type cliSyncState struct {
	epoch     string         // daemon connection the state was observed on
	sha       string         // bundle installed on the machine ("" = not the current one / unknown)
	cliPath   machineCLIPath // zero = no synced wrapper on the machine; leave PATH alone
	failedSha string         // bundle whose sync last failed; not retried before cliSyncRetryAfter
	failedAt  time.Time
}

// cliSyncer caches, per machine target, which CLI bundle is installed there and on which daemon
// connection (epoch) that was seen. When the hash matches, a turn pays one map lookup and no
// remote exec; a reconnected (restarted, recreated) machine is probed again.
type cliSyncer struct {
	mu    sync.Mutex
	state map[string]cliSyncState
	locks keyedLocks
}

func (s *cliSyncer) get(key string) (cliSyncState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.state[key]
	return st, ok
}

func (s *cliSyncer) put(key string, st cliSyncState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == nil {
		s.state = make(map[string]cliSyncState)
	}
	s.state[key] = st
}

func (st cliSyncState) settled(epoch, sha string) bool {
	if st.epoch != epoch {
		return false
	}
	if st.sha == sha {
		return true
	}
	return st.failedSha == sha && time.Since(st.failedAt) < cliSyncRetryAfter
}

// ensure makes the machine behind key run bundle b and returns what its agents' PATH needs.
// uploaded reports whether the bundle was (re)installed by this call. When the cached hash
// matches it costs one map lookup and no remote exec.
func (s *cliSyncer) ensure(ctx context.Context, key, epoch string, tgt target.ExecutionTarget, b cliBundle) (cliPath machineCLIPath, uploaded bool, err error) {
	if st, ok := s.get(key); ok && st.settled(epoch, b.sha) {
		return st.cliPath, false, nil
	}
	unlock := s.locks.lock(key)
	defer unlock()
	prev, ok := s.get(key)
	if ok && prev.settled(epoch, b.sha) {
		return prev.cliPath, false, nil
	}
	if prev.epoch != epoch {
		prev = cliSyncState{}
	}
	fail := func(st cliSyncState, err error) (machineCLIPath, bool, error) {
		if ctx.Err() == nil { // a cancelled turn says nothing about the machine
			st.epoch, st.sha, st.failedSha, st.failedAt = epoch, "", b.sha, time.Now()
			s.put(key, st)
		}
		return st.cliPath, false, err
	}

	probe, err := probeMachineCLI(ctx, tgt)
	if err != nil {
		return fail(prev, err)
	}
	st := cliSyncState{epoch: epoch}
	if probe.wrapperOK {
		st.cliPath = machineCLIPath{home: probe.home, path: probe.path}
	}
	if probe.wrapperOK && probe.sha == b.sha {
		st.sha = b.sha
		s.put(key, st)
		return st.cliPath, false, nil
	}

	inst, err := installMachineCLI(ctx, tgt, b, probe.home)
	if err != nil {
		return fail(st, err)
	}
	st.sha = b.sha
	st.cliPath = machineCLIPath{home: inst.home, path: inst.path}
	s.put(key, st)
	return st.cliPath, true, nil
}

type machineCLIProbe struct {
	home, path, sha string
	wrapperOK       bool
}

const cliProbeScript = `d="$HOME/.ton618/cli"
printf 'home=%s\n' "$HOME"
printf 'path=%s\n' "$PATH"
printf 'sha=%s\n' "$(cat "$d/.sha256" 2>/dev/null)"
if [ -x "$HOME/.ton618/bin/ton" ] && [ -s "$d/cli.js" ]; then printf 'wrapper=ok\n'; fi
`

func probeMachineCLI(ctx context.Context, tgt target.ExecutionTarget) (machineCLIProbe, error) {
	pctx, cancel := context.WithTimeout(ctx, cliProbeTimeout)
	defer cancel()
	res, err := tgt.ExecOnce(pctx, target.ExecRequest{Command: cliProbeScript, Shell: true, Timeout: cliProbeTimeout})
	if err != nil {
		return machineCLIProbe{}, fmt.Errorf("probe ton CLI: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return machineCLIProbe{}, fmt.Errorf("probe ton CLI: %s", execFailure(res))
	}
	kv := parseKeyValues(res.Stdout)
	p := machineCLIProbe{home: kv["home"], path: kv["path"], sha: kv["sha"], wrapperOK: kv["wrapper"] == "ok"}
	if strings.TrimSpace(p.home) == "" {
		return p, errors.New("probe ton CLI: $HOME is empty on the machine")
	}
	return p, nil
}

func installMachineCLI(ctx context.Context, tgt target.ExecutionTarget, b cliBundle, home string) (machineCLIProbe, error) {
	ictx, cancel := context.WithTimeout(ctx, cliInstallTimeout)
	defer cancel()
	res, err := tgt.ExecOnce(ictx, target.ExecRequest{
		Command: cliInstallScript(b.sha, machineCLIWrapper(home)),
		Stdin:   b.data,
		Shell:   true,
		Timeout: cliInstallTimeout,
	})
	if err != nil {
		return machineCLIProbe{}, fmt.Errorf("install ton CLI: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return machineCLIProbe{}, fmt.Errorf("install ton CLI: %s", execFailure(res))
	}
	kv := parseKeyValues(res.Stdout)
	return machineCLIProbe{home: kv["home"], path: kv["path"], sha: b.sha, wrapperOK: true}, nil
}

// machineCLIWrapper is $HOME/.ton618/bin/ton: it runs the synced bundle with the machine's
// node, falling back to the CLI baked into the image if the synced copy is gone.
func machineCLIWrapper(home string) string {
	cli := strings.TrimRight(strings.TrimSpace(home), "/") + "/.ton618/cli/cli.js"
	return "#!/bin/sh\n" +
		"# ton618: the server's current `ton` CLI, synced to this machine at turn start.\n" +
		"# Falls back to the CLI baked into the machine image when the synced copy is missing.\n" +
		"cli=" + target.ShellQuote(cli) + "\n" +
		"[ -f \"$cli\" ] || cli=" + machineImageCLIDir + "/cli.js\n" +
		"exec node \"$cli\" \"$@\"\n"
}

// cliInstallScript reads the bundle from stdin, verifies it, checks that it starts (the bundle
// is self-contained; one that still needs a package is never installed), then swaps it in atomically and
// writes the marker last. Temp names carry the shell pid so concurrent installs (a draining and
// a new server during hot reload) don't clobber each other.
func cliInstallScript(sha, wrapper string) string {
	q := target.ShellQuote(sha)
	return `set -e
d="$HOME/.ton618/cli"; b="$HOME/.ton618/bin"
mkdir -p "$d" "$b"
next="$d/.cli-next-$$.js"
cat > "$next"
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$next" | cut -d' ' -f1)
  if [ "$got" != ` + q + ` ]; then rm -f "$next"; echo "ton CLI upload is corrupt (sha256 $got)" >&2; exit 4; fi
fi
[ -f "$d/package.json" ] || printf '{"private":true,"type":"module"}\n' > "$d/package.json"
chmod 0755 "$next"
if command -v node >/dev/null 2>&1; then
  if ! node "$next" --version >/dev/null 2>"$d/.smoke.log"; then rm -f "$next"; echo "new ton CLI does not start: $(head -c 300 "$d/.smoke.log")" >&2; exit 3; fi
fi
mv -f "$next" "$d/cli.js"
cat > "$b/.ton-next-$$" <<'` + cliWrapperHeredocE + `'
` + wrapper + cliWrapperHeredocE + `
chmod 0755 "$b/.ton-next-$$"
mv -f "$b/.ton-next-$$" "$b/ton"
mkdir -p "$HOME/.local/bin"
if [ -L "$HOME/.local/bin/ton" ] || [ ! -e "$HOME/.local/bin/ton" ]; then ln -sfn "$b/ton" "$HOME/.local/bin/ton"; fi
printf '%s\n' ` + q + ` > "$d/.sha256"
printf 'home=%s\n' "$HOME"
printf 'path=%s\n' "$PATH"
`
}

// machineAgentPath is remotePath with $HOME/.ton618/bin first, so `ton` in an agent's shell is
// the synced CLI. "" when the machine's HOME or PATH is unknown.
func machineAgentPath(home, remotePath string) string {
	home = strings.TrimRight(strings.TrimSpace(home), "/")
	remotePath = strings.TrimSpace(remotePath)
	if home == "" || remotePath == "" {
		return ""
	}
	bin := home + machineCLIBinSuffix
	parts := []string{bin}
	for _, p := range strings.Split(remotePath, ":") {
		if p == "" || p == bin {
			continue
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ":")
}

// cliSyncReport is what one turn's CLI sync did on a machine or sandbox.
type cliSyncReport struct {
	path     machineCLIPath // what agent processes' PATH needs (zero = leave PATH alone)
	noBundle bool           // the server has no bundle: nothing was synced
	uploaded bool           // the bundle was (re)installed by this sync
	sha      string         // the server's bundle
	err      error          // the sync failed (the turn still runs)
}

// syncCLIToMachine keeps the `ton` CLI on a cloud machine identical to the server's bundle and
// returns what agent processes' PATH there needs (zero = leave PATH alone). Best effort: a
// failure keeps the image's CLI and never fails the turn. nodeEpoch identifies the machine's
// daemon connection, so a restarted or recreated machine (fresh $HOME) is checked again.
func (c *Coordinator) syncCLIToMachine(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, nodeEpoch string) (machineCLIPath, error) {
	r := c.syncCLI(ctx, execTarget, tgtCfg, nodeEpoch)
	return r.path, r.err
}

func (c *Coordinator) syncCLI(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, nodeEpoch string) cliSyncReport {
	if execTarget == nil {
		return cliSyncReport{}
	}
	b, ok := c.cliBundle.current()
	if !ok {
		return cliSyncReport{noBundle: true}
	}
	cliPath, uploaded, err := c.cliSync.ensure(ctx, tgtCfg.ID, nodeEpoch, execTarget, b)
	where := firstNonEmptyStr(tgtCfg.MachineID, tgtCfg.NodeID, tgtCfg.ID)
	if uploaded {
		c.tonProbe.invalidate(tgtCfg.ID)
		log.Printf("machine %s: synced ton CLI %s", where, shortSHA(b.sha))
	}
	if err != nil {
		log.Printf("machine %s: ton CLI sync failed (keeping the image CLI): %s", where, errkind.Of(err))
	}
	return cliSyncReport{path: cliPath, uploaded: uploaded, sha: b.sha, err: err}
}

// reportCLISyncStep adds the `ton` CLI line to a cloud turn's Setup block, only when there is
// news: installed (first turn on a sandbox, or a new bundle), failed (the turn still runs), or
// skipped because this server has no bundle (once per sandbox, on the turn that started it). An
// up-to-date CLI says nothing.
func reportCLISyncStep(rep *checkoutReporter, r cliSyncReport, reused bool) {
	const label = "Install ton CLI"
	switch {
	case r.noBundle && reused:
	case r.noBundle:
		rep.cloudStep(protocol.CheckoutStepTonCLI, label, protocol.CheckoutStepSkipped, "skipped: this server has no ton CLI bundle", "", "")
	case r.err != nil:
		detail := sanitizeSetupDetail(r.err.Error())
		if rs := []rune(detail); len(rs) > 160 {
			detail = string(rs[:160]) + "…"
		}
		rep.cloudStep(protocol.CheckoutStepTonCLI, label, protocol.CheckoutStepError, detail, "", "")
	case r.uploaded:
		rep.cloudStep(protocol.CheckoutStepTonCLI, label, protocol.CheckoutStepCompleted, shortSHA(r.sha), "", "")
	}
}

// cachedMachineCLIPath is what a machine's agent PATH needs for the CLI the last turn synced
// there, without any remote exec (out-of-band requests: /btw, titles, rewind).
func (c *Coordinator) cachedMachineCLIPath(tgtCfg protocol.ExecutionTarget) machineCLIPath {
	st, ok := c.cliSync.get(tgtCfg.ID)
	if !ok || st.epoch != c.nodeEpoch(tgtCfg.NodeID) {
		return machineCLIPath{}
	}
	return st.cliPath
}

func parseKeyValues(out string) map[string]string {
	kv := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimRight(line, "\r"), "=")
		if !ok {
			continue
		}
		if _, seen := kv[k]; !seen {
			kv[k] = strings.TrimSpace(v)
		}
	}
	return kv
}

func execFailure(res *target.ExecResult) string {
	if res == nil {
		return "no result"
	}
	if msg := strings.TrimSpace(res.Stderr); msg != "" {
		return fmt.Sprintf("exit %d: %s", res.ExitCode, textcut.Start(msg, 400))
	}
	return fmt.Sprintf("exit %d", res.ExitCode)
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
