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

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// CLIBundleEnv overrides where the server finds the `galaxia` CLI bundle it syncs to cloud machines.
const CLIBundleEnv = "GALAXIA_CLI_BUNDLE"

// Machine-side layout of the synced CLI. It lives under $HOME because the machine user does
// not own /opt (the image bakes the CLI there at build time, which goes stale).
//
//	$HOME/.galaxia/cli/cli.js        the server's bundle
//	$HOME/.galaxia/cli/.sha256       its sha256 (the marker the next sync compares)
//	$HOME/.galaxia/cli/package.json  {"type":"module"} so node loads the bundle as ESM
//	$HOME/.galaxia/cli/node_modules  -> /opt/ton618/cli/node_modules (the image's external deps)
//	$HOME/.galaxia/bin/galaxia           wrapper: node $HOME/.galaxia/cli/cli.js "$@"
//	$HOME/.local/bin/galaxia            -> the wrapper, for login shells (~/.profile adds ~/.local/bin)
const (
	machineCLIBinSuffix = "/.galaxia/bin"
	machineImageCLIDir  = "/opt/ton618/cli"
)

const (
	cliProbeTimeout    = 5 * time.Second
	cliInstallTimeout  = 30 * time.Second
	cliSyncRetryAfter  = 10 * time.Minute
	maxCLIBundleBytes  = 16 << 20
	cliWrapperHeredocE = "GALAXIA_WRAPPER_EOF"
)

// LocateCLIBundle returns the `galaxia` CLI bundle the server syncs to cloud machines: $GALAXIA_CLI_BUNDLE,
// else apps/cli/dist/cli.js of the repository the server binary was built in
// (server/bin/galaxia-server → ../../apps/cli/dist/cli.js). The bundle may not be built yet: the
// path is returned whenever the repository layout is found and is stat'ed again on every machine
// turn. It returns "" when no bundle location is known.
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
	cliDir := filepath.Join(filepath.Dir(execPath), "..", "..", "apps", "cli")
	if _, err := os.Stat(filepath.Join(cliDir, "package.json")); err != nil {
		return ""
	}
	return filepath.Clean(filepath.Join(cliDir, "dist", "cli.js"))
}

// SetCLIBundlePath sets the `galaxia` CLI bundle synced to cloud machines at turn start ("" disables the sync).
func (c *Coordinator) SetCLIBundlePath(path string) {
	c.cliBundle.setPath(strings.TrimSpace(path))
}

type cliBundle struct {
	data []byte
	sha  string
}

// cliBundleSource reads the CLI bundle from disk: one stat per call, re-read and re-hashed only
// when the file changed, so a `make build-cli` reaches machines without a server restart.
type cliBundleSource struct {
	mu      sync.Mutex
	path    string
	modTime time.Time
	size    int64
	bundle  cliBundle
}

func (s *cliBundleSource) setPath(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path = p
	s.modTime, s.size, s.bundle = time.Time{}, 0, cliBundle{}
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
// (the wrapper lives in $HOME/.galaxia/bin) and the PATH its commands run with. Zero value =
// leave PATH alone (no synced CLI on the machine).
type machineCLIPath struct {
	home, path string
}

// apply puts $HOME/.galaxia/bin first on env's PATH (an explicit PATH in env, else the
// machine's own).
func (p machineCLIPath) apply(env map[string]string) {
	if p.home == "" || env == nil {
		return
	}
	base := strings.TrimSpace(env["PATH"])
	if base == "" {
		base = p.path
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

const cliProbeScript = `d="$HOME/.galaxia/cli"
printf 'home=%s\n' "$HOME"
printf 'path=%s\n' "$PATH"
printf 'sha=%s\n' "$(cat "$d/.sha256" 2>/dev/null)"
if [ -x "$HOME/.galaxia/bin/galaxia" ] && [ -s "$d/cli.js" ]; then printf 'wrapper=ok\n'; fi
`

func probeMachineCLI(ctx context.Context, tgt target.ExecutionTarget) (machineCLIProbe, error) {
	pctx, cancel := context.WithTimeout(ctx, cliProbeTimeout)
	defer cancel()
	res, err := tgt.ExecOnce(pctx, target.ExecRequest{Command: cliProbeScript, Shell: true, Timeout: cliProbeTimeout})
	if err != nil {
		return machineCLIProbe{}, fmt.Errorf("probe galaxia CLI: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return machineCLIProbe{}, fmt.Errorf("probe galaxia CLI: %s", execFailure(res))
	}
	kv := parseKeyValues(res.Stdout)
	p := machineCLIProbe{home: kv["home"], path: kv["path"], sha: kv["sha"], wrapperOK: kv["wrapper"] == "ok"}
	if strings.TrimSpace(p.home) == "" {
		return p, errors.New("probe galaxia CLI: $HOME is empty on the machine")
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
		return machineCLIProbe{}, fmt.Errorf("install galaxia CLI: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return machineCLIProbe{}, fmt.Errorf("install galaxia CLI: %s", execFailure(res))
	}
	kv := parseKeyValues(res.Stdout)
	return machineCLIProbe{home: kv["home"], path: kv["path"], sha: b.sha, wrapperOK: true}, nil
}

// machineCLIWrapper is $HOME/.galaxia/bin/galaxia: it runs the synced bundle with the machine's
// node, falling back to the CLI baked into the image if the synced copy is gone.
func machineCLIWrapper(home string) string {
	cli := strings.TrimRight(strings.TrimSpace(home), "/") + "/.galaxia/cli/cli.js"
	return "#!/bin/sh\n" +
		"# galaxia: the server's current `galaxia` CLI, synced to this machine at turn start.\n" +
		"# Falls back to the CLI baked into the machine image when the synced copy is missing.\n" +
		"cli=" + target.ShellQuote(cli) + "\n" +
		"[ -f \"$cli\" ] || cli=" + machineImageCLIDir + "/cli.js\n" +
		"exec node \"$cli\" \"$@\"\n"
}

// cliInstallScript reads the bundle from stdin, verifies it, checks that it starts (a bundle
// that needs a dependency the image lacks is never installed), then swaps it in atomically and
// writes the marker last. Temp names carry the shell pid so concurrent installs (a draining and
// a new server during hot reload) don't clobber each other.
func cliInstallScript(sha, wrapper string) string {
	q := target.ShellQuote(sha)
	return `set -e
d="$HOME/.galaxia/cli"; b="$HOME/.galaxia/bin"
mkdir -p "$d" "$b"
next="$d/.cli-next-$$.js"
cat > "$next"
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$next" | cut -d' ' -f1)
  if [ "$got" != ` + q + ` ]; then rm -f "$next"; echo "galaxia CLI upload is corrupt (sha256 $got)" >&2; exit 4; fi
fi
[ -f "$d/package.json" ] || printf '{"private":true,"type":"module"}\n' > "$d/package.json"
if [ ! -e "$d/node_modules" ] && [ -d ` + machineImageCLIDir + `/node_modules ]; then ln -sfn ` + machineImageCLIDir + `/node_modules "$d/node_modules"; fi
chmod 0755 "$next"
if command -v node >/dev/null 2>&1; then
  if ! node "$next" --version >/dev/null 2>"$d/.smoke.log"; then rm -f "$next"; echo "new galaxia CLI does not start: $(head -c 300 "$d/.smoke.log")" >&2; exit 3; fi
fi
mv -f "$next" "$d/cli.js"
cat > "$b/.galaxia-next-$$" <<'` + cliWrapperHeredocE + `'
` + wrapper + cliWrapperHeredocE + `
chmod 0755 "$b/.galaxia-next-$$"
mv -f "$b/.galaxia-next-$$" "$b/galaxia"
mkdir -p "$HOME/.local/bin"
if [ -L "$HOME/.local/bin/galaxia" ] || [ ! -e "$HOME/.local/bin/galaxia" ]; then ln -sfn "$b/galaxia" "$HOME/.local/bin/galaxia"; fi
printf '%s\n' ` + q + ` > "$d/.sha256"
printf 'home=%s\n' "$HOME"
printf 'path=%s\n' "$PATH"
`
}

// machineAgentPath is remotePath with $HOME/.galaxia/bin first, so `galaxia` in an agent's shell is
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

// syncCLIToMachine keeps the `galaxia` CLI on a cloud machine identical to the server's bundle and
// returns what agent processes' PATH there needs (zero = leave PATH alone). Best effort: a
// failure keeps the image's CLI and never fails the turn. nodeEpoch identifies the machine's
// daemon connection, so a restarted or recreated machine (fresh $HOME) is checked again.
func (c *Coordinator) syncCLIToMachine(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, nodeEpoch string) (machineCLIPath, error) {
	if execTarget == nil {
		return machineCLIPath{}, nil
	}
	b, ok := c.cliBundle.current()
	if !ok {
		return machineCLIPath{}, nil
	}
	cliPath, uploaded, err := c.cliSync.ensure(ctx, tgtCfg.ID, nodeEpoch, execTarget, b)
	if uploaded {
		c.galaxiaProbe.invalidate(tgtCfg.ID)
		log.Printf("machine %s: synced galaxia CLI %s", firstNonEmptyStr(tgtCfg.MachineID, tgtCfg.ID), shortSHA(b.sha))
	}
	if err != nil {
		log.Printf("machine %s: galaxia CLI sync failed (keeping the image CLI): %v", firstNonEmptyStr(tgtCfg.MachineID, tgtCfg.ID), err)
	}
	return cliPath, err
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
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return fmt.Sprintf("exit %d: %s", res.ExitCode, msg)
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
