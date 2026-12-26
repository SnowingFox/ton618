// Package gitwatch notices git changes made outside ton618 (an agent running `git switch -c`,
// `git worktree add`, a user committing in a terminal) and reflects them on threads.
//
// For every distinct (target, effective cwd) of recently active threads it polls a cheap
// fingerprint of the repository's git metadata. Local targets stat files directly; remote
// targets (ssh, docker, daemon) run one combined shell exec per poll. Only when the
// fingerprint changes does it re-read the head with git, update the threads' branch /
// worktreePath, and broadcast `thread.updated` and `git.changed`.
package gitwatch

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Store is the slice of *db.DB the watcher needs.
type Store interface {
	ListThreads(ctx context.Context, f db.ThreadFilter) ([]protocol.Thread, error)
	GetThread(ctx context.Context, id string) (protocol.Thread, error)
	UpdateThread(ctx context.Context, t protocol.Thread) (protocol.Thread, error)
	GetTarget(ctx context.Context, id string) (protocol.ExecutionTarget, error)
	GetProject(ctx context.Context, id string) (protocol.Project, error)
}

// Nodes resolves the node that hosts a target (satisfied by *node.NodeHub).
type Nodes interface {
	GetNode(id string) (node.NodeRuntime, bool)
}

// Broadcaster pushes workspace events (satisfied by *realtime.Hub).
type Broadcaster interface {
	BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent)
}

// TurnActivity reports whether a thread has a running turn (satisfied by *turn.Coordinator).
type TurnActivity interface {
	IsTurnActive(threadID string) bool
	// ProjectFolderFor is the project's folder for the thread on its computer. here is false when it has none there: the
	// same path on another computer is another folder.
	ProjectFolderFor(ctx context.Context, thread protocol.Thread, project protocol.Project) (folder string, here bool, err error)
}

// Config tunes the watcher. Zero values get sensible defaults.
type Config struct {
	WorkspaceID    string
	LocalInterval  time.Duration // poll interval for local targets (default 2s)
	RemoteInterval time.Duration // poll interval for ssh/docker/daemon targets (default 10s)
	RefreshEvery   time.Duration // how often the watch set is rebuilt from the DB (default 15s)
	ActiveWithin   time.Duration // only threads active within this window are watched (default 24h)
	MaxWatches     int           // cap on distinct (target, cwd) pairs (default 200)
	Debounce       time.Duration // coalesce bursts of changes (default 250ms)
	Logger         *log.Logger
}

func (c *Config) defaults() {
	if c.WorkspaceID == "" {
		c.WorkspaceID = db.DefaultWorkspaceID
	}
	if c.LocalInterval <= 0 {
		c.LocalInterval = 2 * time.Second
	}
	if c.RemoteInterval <= 0 {
		c.RemoteInterval = 10 * time.Second
	}
	if c.RefreshEvery <= 0 {
		c.RefreshEvery = 15 * time.Second
	}
	if c.ActiveWithin <= 0 {
		c.ActiveWithin = 24 * time.Hour
	}
	if c.MaxWatches <= 0 {
		c.MaxWatches = 200
	}
	if c.Debounce <= 0 {
		c.Debounce = 250 * time.Millisecond
	}
}

type watchKey struct {
	targetID string
	cwd      string
}

type watch struct {
	key       watchKey
	threadIDs []string
	local     bool

	lastPoll    time.Time
	fingerprint string
	// gitDirs is learned from the last head read; local fingerprints stat these directly.
	commonDir string
	gitDir    string
	head      *protocol.GitHeadInfo
}

// Watcher polls git fingerprints and reconciles threads with what's on disk.
type Watcher struct {
	cfg    Config
	store  Store
	nodes  Nodes
	bc     Broadcaster
	turns  TurnActivity
	now    func() time.Time
	logger *log.Logger

	asleep      func(ctx context.Context, targetID string) bool
	mu          sync.Mutex
	watches     map[watchKey]*watch
	lastRefresh time.Time
	kick        map[string]bool // thread ids to re-check immediately
	kickCh      chan struct{}

	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

// New builds a Watcher. turns may be nil.
// SetAsleepChecker installs a check that skips targets belonging to sleeping cloud machines,
// so polling never touches (or wakes) a machine that is not awake.
func (w *Watcher) SetAsleepChecker(fn func(ctx context.Context, targetID string) bool) {
	w.mu.Lock()
	w.asleep = fn
	w.mu.Unlock()
}

func New(cfg Config, store Store, nodes Nodes, bc Broadcaster, turns TurnActivity) *Watcher {
	cfg.defaults()
	logger := cfg.Logger
	if logger == nil {
		logger = log.New(os.Stderr, "[gitwatch] ", log.LstdFlags)
	}
	return &Watcher{
		cfg:     cfg,
		store:   store,
		nodes:   nodes,
		bc:      bc,
		turns:   turns,
		now:     time.Now,
		logger:  logger,
		watches: make(map[watchKey]*watch),
		kick:    make(map[string]bool),
		kickCh:  make(chan struct{}, 1),
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
}

// Start runs the poll loop in the background until Stop or ctx is done.
func (w *Watcher) Start(ctx context.Context) {
	go w.loop(ctx)
}

// Stop ends the loop and waits for the in-flight poll to finish (bounded by ctx).
func (w *Watcher) Stop(ctx context.Context) {
	w.stopOnce.Do(func() { close(w.stopCh) })
	select {
	case <-w.doneCh:
	case <-ctx.Done():
	}
}

// CheckThread asks for an immediate re-check of a thread's checkout (e.g. after a turn ends).
// Never blocks.
func (w *Watcher) CheckThread(threadID string) {
	if strings.TrimSpace(threadID) == "" {
		return
	}
	w.mu.Lock()
	w.kick[threadID] = true
	w.mu.Unlock()
	select {
	case w.kickCh <- struct{}{}:
	default:
	}
}

func (w *Watcher) loop(ctx context.Context) {
	defer close(w.doneCh)
	tick := time.NewTicker(w.tickInterval())
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.stopCh:
			return
		case <-tick.C:
			w.Poll(ctx, false)
		case <-w.kickCh:
			// Debounce: let a burst of turn-ends / git operations settle.
			select {
			case <-time.After(w.cfg.Debounce):
			case <-ctx.Done():
				return
			case <-w.stopCh:
				return
			}
			w.Poll(ctx, false)
		}
	}
}

func (w *Watcher) tickInterval() time.Duration {
	iv := w.cfg.LocalInterval
	if w.cfg.RemoteInterval < iv {
		iv = w.cfg.RemoteInterval
	}
	return iv
}

// Poll runs one reconciliation pass. force ignores per-watch intervals (used by tests).
func (w *Watcher) Poll(ctx context.Context, force bool) {
	now := w.now()
	w.mu.Lock()
	needRefresh := force || now.Sub(w.lastRefresh) >= w.cfg.RefreshEvery || len(w.kick) > 0
	w.mu.Unlock()
	if needRefresh {
		if err := w.refresh(ctx); err != nil && !errors.Is(err, context.Canceled) {
			w.logger.Printf("refresh watch set: %s", errkind.Of(err))
		}
	}

	w.mu.Lock()
	kicked := w.kick
	w.kick = make(map[string]bool)
	due := make([]*watch, 0, len(w.watches))
	for _, wt := range w.watches {
		interval := w.cfg.RemoteInterval
		if wt.local {
			interval = w.cfg.LocalInterval
		}
		isKicked := false
		for _, id := range wt.threadIDs {
			if kicked[id] {
				isKicked = true
				break
			}
		}
		if force || isKicked || now.Sub(wt.lastPoll) >= interval {
			wt.lastPoll = now
			due = append(due, wt)
		}
	}
	w.mu.Unlock()

	// Group by target so one target's slow ssh never delays the others, but a target's own
	// checks run sequentially (one connection's worth of load).
	byTarget := make(map[string][]*watch)
	for _, wt := range due {
		byTarget[wt.key.targetID] = append(byTarget[wt.key.targetID], wt)
	}
	var wg sync.WaitGroup
	for targetID, list := range byTarget {
		wg.Add(1)
		go func(targetID string, list []*watch) {
			defer wg.Done()
			w.pollTarget(ctx, targetID, list)
		}(targetID, list)
	}
	wg.Wait()
}

// projectFolderFor is where a thread that names no folder works, "" when that isn't known.
func (w *Watcher) projectFolderFor(ctx context.Context, t protocol.Thread, p protocol.Project) string {
	if w.turns == nil {
		if p.TargetID != t.TargetID {
			return ""
		}
		return strings.TrimSpace(p.Cwd)
	}
	folder, here, err := w.turns.ProjectFolderFor(ctx, t, p)
	if err != nil || !here {
		return ""
	}
	return strings.TrimSpace(folder)
}

// refresh rebuilds the (target, cwd) -> threads map from the DB.
func (w *Watcher) refresh(ctx context.Context) error {
	threads, err := w.store.ListThreads(ctx, db.ThreadFilter{WorkspaceID: w.cfg.WorkspaceID, AllVisibility: true, Limit: 500})
	if err != nil {
		return err
	}
	cutoff := w.now().Add(-w.cfg.ActiveWithin)
	w.mu.Lock()
	kicked := make(map[string]bool, len(w.kick))
	for id := range w.kick {
		kicked[id] = true
	}
	w.mu.Unlock()

	projects := map[string]protocol.Project{}
	targetKinds := map[string]protocol.TargetKind{}
	type cand struct {
		key    watchKey
		ids    []string
		latest time.Time
	}
	cands := map[watchKey]*cand{}
	for _, t := range threads {
		if t.Archived {
			continue
		}
		active := kicked[t.ID] || (w.turns != nil && w.turns.IsTurnActive(t.ID))
		last, _ := time.Parse(time.RFC3339Nano, t.LastActivityAt)
		if !active && last.Before(cutoff) {
			continue
		}
		cwd := strings.TrimSpace(t.WorktreePath)
		if cwd == "" {
			cwd = strings.TrimSpace(t.Cwd)
		}
		if cwd == "" && t.ProjectID != "" {
			p, known := projects[t.ProjectID]
			if !known {
				p, _ = w.store.GetProject(ctx, t.ProjectID)
				projects[t.ProjectID] = p
			}
			cwd = w.projectFolderFor(ctx, t, p)
		}
		if cwd == "" {
			continue
		}
		key := watchKey{targetID: t.TargetID, cwd: cwd}
		c := cands[key]
		if c == nil {
			c = &cand{key: key}
			cands[key] = c
		}
		c.ids = append(c.ids, t.ID)
		if active {
			last = w.now()
		}
		if last.After(c.latest) {
			c.latest = last
		}
		if _, ok := targetKinds[t.TargetID]; !ok {
			if tgt, err := w.store.GetTarget(ctx, t.TargetID); err == nil {
				targetKinds[t.TargetID] = tgt.Kind
			}
		}
	}

	list := make([]*cand, 0, len(cands))
	for _, c := range cands {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].latest.After(list[j].latest) })
	if len(list) > w.cfg.MaxWatches {
		list = list[:w.cfg.MaxWatches]
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	next := make(map[watchKey]*watch, len(list))
	for _, c := range list {
		wt := w.watches[c.key]
		if wt == nil {
			kind := targetKinds[c.key.targetID]
			wt = &watch{key: c.key, local: kind == protocol.TargetKindLocal || kind == ""}
		}
		sort.Strings(c.ids)
		wt.threadIDs = c.ids
		next[c.key] = wt
	}
	w.watches = next
	w.lastRefresh = w.now()
	return nil
}

func (w *Watcher) pollTarget(ctx context.Context, targetID string, list []*watch) {
	tgtCfg, err := w.store.GetTarget(ctx, targetID)
	if err != nil {
		return
	}
	w.mu.Lock()
	asleep := w.asleep
	w.mu.Unlock()
	if tgtCfg.MachineID != "" && asleep != nil && asleep(ctx, tgtCfg.ID) {
		return // sleeping cloud machine: nothing to poll, and polling must not wake it
	}
	rt, ok := w.nodes.GetNode(tgtCfg.NodeID)
	if !ok {
		return // node offline: never probe the wrong machine
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return
	}
	// The server only reads the filesystem itself for its own local target.
	localFS := tgtCfg.Kind == protocol.TargetKindLocal && rt.Info().Embedded
	for _, wt := range list {
		if ctx.Err() != nil {
			return
		}
		w.check(ctx, tgtCfg, execTarget, localFS, wt)
	}
}

func (w *Watcher) check(ctx context.Context, tgtCfg protocol.ExecutionTarget, execTarget target.ExecutionTarget, localFS bool, wt *watch) {
	w.mu.Lock()
	commonDir, gitDir, prevFP := wt.commonDir, wt.gitDir, wt.fingerprint
	w.mu.Unlock()

	var fp string
	if localFS && commonDir != "" {
		fp = LocalFingerprint(commonDir, gitDir)
	} else if !localFS {
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		f, err := RemoteFingerprint(cctx, execTarget, wt.key.cwd)
		cancel()
		if err != nil {
			return
		}
		fp = f
	}
	if fp != "" && fp == prevFP {
		return
	}

	hctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	head, err := target.Git(execTarget).GitHead(hctx, wt.key.cwd)
	cancel()
	if err != nil {
		return
	}
	if localFS && head.IsRepo && fp == "" {
		fp = LocalFingerprint(head.CommonDir, head.GitDir)
	}

	w.mu.Lock()
	first := wt.head == nil
	prevHead := wt.head
	wt.fingerprint = fp
	wt.commonDir, wt.gitDir = head.CommonDir, head.GitDir
	wt.head = head
	ids := append([]string(nil), wt.threadIDs...)
	w.mu.Unlock()

	changedThreads := w.reconcileThreads(ctx, tgtCfg, ids, head)
	if (!first && headChanged(prevHead, head)) || len(changedThreads) > 0 {
		w.bc.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:      "git.changed",
			TargetID:  tgtCfg.ID,
			Cwd:       wt.key.cwd,
			Head:      head,
			ThreadIDs: ids,
		})
	}
}

func headChanged(a, b *protocol.GitHeadInfo) bool {
	if a == nil || b == nil {
		return a != b
	}
	return a.IsRepo != b.IsRepo || a.Branch != b.Branch || a.Head != b.Head || a.WorktreeRoot != b.WorktreeRoot
}

// reconcileThreads updates threads whose persisted branch / worktree no longer match the
// checkout's live head, and broadcasts thread.updated for each.
func (w *Watcher) reconcileThreads(ctx context.Context, tgtCfg protocol.ExecutionTarget, ids []string, head *protocol.GitHeadInfo) []string {
	var changed []string
	for _, id := range ids {
		t, err := w.store.GetThread(ctx, id)
		if err != nil || t.Archived {
			continue
		}
		next, ok := ApplyHead(t, head)
		if !ok {
			continue
		}
		// Re-read right before writing so a concurrent PATCH / status change isn't clobbered.
		fresh, err := w.store.GetThread(ctx, id)
		if err != nil {
			continue
		}
		fresh.Branch, fresh.Cwd, fresh.WorktreePath = next.Branch, next.Cwd, next.WorktreePath
		if w.turns != nil && w.turns.IsTurnActive(id) && fresh.Status == protocol.ThreadStatusIdle {
			fresh.Status = protocol.ThreadStatusRunning
		}
		updated, err := w.store.UpdateThread(ctx, fresh)
		if err != nil {
			w.logger.Printf("update thread %s after git change: %s", id, errkind.Of(err))
			continue
		}
		cp := updated
		w.bc.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: "thread.updated", ThreadID: id, Thread: &cp})
		changed = append(changed, id)
	}
	return changed
}

// ApplyHead returns t updated to match head, and whether anything changed.
//
//   - Branch follows the checkout (a detached HEAD or plain folder keeps the last branch
//     name, since that is still the most useful grouping for the sidebar).
//   - If the thread's cwd turned out to be inside a linked worktree (an agent ran
//     `git worktree add` and the thread was re-pointed there, or it was created there),
//     worktreePath is set to that worktree's root.
func ApplyHead(t protocol.Thread, head *protocol.GitHeadInfo) (protocol.Thread, bool) {
	if head == nil || !head.IsRepo {
		return t, false
	}
	changed := false
	if head.Branch != "" && head.Branch != t.Branch {
		t.Branch = head.Branch
		changed = true
	}
	if head.IsWorktree && head.WorktreeRoot != "" && strings.TrimSpace(t.WorktreePath) == "" {
		t.WorktreePath = head.WorktreeRoot
		if head.RepoRoot != "" && strings.TrimSpace(t.Cwd) != "" && isWithin(t.Cwd, head.WorktreeRoot) {
			// The thread pointed straight into the worktree; keep cwd at the repo for grouping.
			t.Cwd = head.RepoRoot
		}
		changed = true
	}
	return t, changed
}

func isWithin(p, dir string) bool {
	p, dir = filepath.Clean(p), filepath.Clean(dir)
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

// --- fingerprints -----------------------------------------------------------

// LocalFingerprint summarizes the git metadata that moves when branches, commits or
// worktrees change, using only stat/read on the local filesystem (no git process).
func LocalFingerprint(commonDir, gitDir string) string {
	if commonDir == "" {
		return ""
	}
	var sb strings.Builder
	stamp := func(p string) {
		st, err := os.Stat(p)
		if err != nil {
			sb.WriteString(p + ":-;")
			return
		}
		sb.WriteString(p + ":" + strconv.FormatInt(st.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(st.Size(), 10) + ";")
	}
	readHead := func(p string) {
		b, err := os.ReadFile(p)
		if err != nil {
			sb.WriteString(p + "=-;")
			return
		}
		sb.WriteString(p + "=" + strings.TrimSpace(string(b)) + ";")
	}
	if gitDir != "" && filepath.Clean(gitDir) != filepath.Clean(commonDir) {
		readHead(filepath.Join(gitDir, "HEAD"))
	}
	readHead(filepath.Join(commonDir, "HEAD"))
	stamp(filepath.Join(commonDir, "packed-refs"))
	stamp(filepath.Join(commonDir, "logs", "HEAD"))
	if gitDir != "" {
		stamp(filepath.Join(gitDir, "logs", "HEAD"))
	}
	wtDir := filepath.Join(commonDir, "worktrees")
	stamp(wtDir)
	if entries, err := os.ReadDir(wtDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				readHead(filepath.Join(wtDir, e.Name(), "HEAD"))
			}
		}
	}
	return sb.String()
}

// remoteFingerprintScript prints the same signals as LocalFingerprint in one exec.
const remoteFingerprintScript = `case "$1" in "~") set -- "$HOME" ;; "~/"*) set -- "$HOME/${1#??}" ;; esac
cd "$1" 2>/dev/null || { echo nodir; exit 0; }
c=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null) || { echo norepo; exit 0; }
g=$(git rev-parse --path-format=absolute --git-dir 2>/dev/null)
cat "$g/HEAD" "$c/HEAD" 2>/dev/null
for f in "$c/packed-refs" "$c/logs/HEAD" "$g/logs/HEAD" "$c/worktrees"; do
  [ -e "$f" ] && { stat -c '%Y.%s' "$f" 2>/dev/null || stat -f '%m.%z' "$f" 2>/dev/null; }
done
for h in "$c"/worktrees/*/HEAD; do [ -f "$h" ] && { echo "$h"; cat "$h"; }; done
true`

// RemoteFingerprint computes a fingerprint for cwd on any target with one exec.
func RemoteFingerprint(ctx context.Context, execTarget target.ExecutionTarget, cwd string) (string, error) {
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "sh -c " + target.ShellQuote(remoteFingerprintScript) + " sh " + target.ShellQuote(cwd),
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", errors.New("empty exec result")
	}
	return strings.TrimSpace(res.Stdout), nil
}
