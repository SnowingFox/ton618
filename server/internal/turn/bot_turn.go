package turn

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// BotSetupStore is an optional Store extension (implemented by *db.DB) for the "Your setup"
// block: the project's repository (from its environment) and crew machine names.
type BotSetupStore interface {
	GetEnvironmentByProject(ctx context.Context, projectID string) (machines.Environment, error)
	GetMachine(ctx context.Context, id string) (machines.Machine, error)
}

// BotHomeStore is an optional Store extension (implemented by *db.DB) that records a bot's
// home folder without rewriting the rest of the thread row.
type BotHomeStore interface {
	SetThreadBotHome(ctx context.Context, threadID, home string) error
}

// BotConnectorStore is an optional Store extension (implemented by *db.DB) used to check
// whether a bot has any enabled external connector so connector guidance is injected only when needed.
type BotConnectorStore interface {
	ListConnectors(ctx context.Context, workspaceID string) ([]protocol.Connector, error)
}

// botFileHashes are the SOUL.md / MEMORY.md / CREW.md / NOTES.md hashes a bot's live session last saw.
type botFileHashes struct {
	soul      string
	memory    string
	crewRules string
	notes     string
	// ownerEdit is set when someone other than the bot wrote the files during its turn, so the
	// turn-end snapshot must not swallow the edit.
	ownerEdit bool
}

// botFileChanges reports which of a bot's core workspace files changed since its previous turn.
type botFileChanges struct {
	soul      bool
	memory    bool
	crewRules bool
	notes     bool
}

// botFileTracker remembers, per bot thread and for this server process only, what SOUL.md,
// MEMORY.md, CREW.md and NOTES.md held when the bot's session last saw them.
type botFileTracker struct {
	mu   sync.Mutex
	seen map[string]botFileHashes
}

// observeAll records all four file hashes at turn start and reports which changed since the
// session last saw them. A thread's first turn in this process, or a fresh session (which gets
// the full preamble), reports no changes.
func (t *botFileTracker) observeAll(threadID, soul, memory, crewRules, notes string, freshSession bool) botFileChanges {
	next := botFileHashes{
		soul:      bothome.Hash(soul),
		memory:    bothome.Hash(memory),
		crewRules: bothome.Hash(crewRules),
		notes:     bothome.Hash(notes),
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.seen == nil {
		t.seen = make(map[string]botFileHashes)
	}
	prev, ok := t.seen[threadID]
	t.seen[threadID] = next
	if !ok || freshSession {
		return botFileChanges{}
	}
	return botFileChanges{
		soul:      prev.soul != next.soul,
		memory:    prev.memory != next.memory,
		crewRules: prev.crewRules != next.crewRules,
		notes:     prev.notes != next.notes,
	}
}

// observe is called at turn start (2-file helper retained for existing callers/tests).
func (t *botFileTracker) observe(threadID, soul, memory string, freshSession bool) (soulChanged, memoryChanged bool) {
	ch := t.observeAll(threadID, soul, memory, "", "", freshSession)
	return ch.soul, ch.memory
}

// absorbAll is called at turn end with all four files as the bot left them: its own edits are
// not news to it. Skipped when an owner edit landed during the turn.
func (t *botFileTracker) absorbAll(threadID, soul, memory, crewRules, notes string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	prev, ok := t.seen[threadID]
	if !ok || prev.ownerEdit {
		return
	}
	t.seen[threadID] = botFileHashes{
		soul:      bothome.Hash(soul),
		memory:    bothome.Hash(memory),
		crewRules: bothome.Hash(crewRules),
		notes:     bothome.Hash(notes),
	}
}

// absorb is the 2-file helper retained for existing callers/tests.
func (t *botFileTracker) absorb(threadID, soul, memory string) {
	t.absorbAll(threadID, soul, memory, "", "")
}

func (t *botFileTracker) markOwnerEdit(threadID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if prev, ok := t.seen[threadID]; ok {
		prev.ownerEdit = true
		t.seen[threadID] = prev
	}
}

// NoteBotFilesEdited tells the coordinator that someone other than the bot itself (the owner in
// the UI, another thread) changed the bot's workspace files (SOUL.md, MEMORY.md, CREW.md, NOTES.md),
// so its next turn carries the new text even when the edit lands while the bot is mid-turn.
func (c *Coordinator) NoteBotFilesEdited(threadID string) {
	c.botFiles.markOwnerEdit(threadID)
}

// absorbBotFiles re-reads a bot's workspace files after its turn so the bot's own edits
// aren't repeated back to it on the next turn.
func (c *Coordinator) absorbBotFiles(thread protocol.Thread, execTarget target.ExecutionTarget) {
	home := strings.TrimSpace(thread.BotHome)
	if home == "" {
		if latest, err := c.store.GetThread(context.Background(), thread.ID); err == nil {
			home = strings.TrimSpace(latest.BotHome)
		}
	}
	if home == "" || execTarget == nil {
		return
	}
	// Runs before the turn is marked finished, so keep it short: a slow target only means the
	// bot may hear about its own edit once.
	ctx, cancel := context.WithTimeout(context.Background(), botAbsorbTimeout)
	defer cancel()
	files, err := c.ensureBotHome(ctx, thread, execTarget, bothome.Spec{ID: thread.ID, Name: thread.Title, Dir: home, Description: thread.CaptainDescription})
	if err != nil {
		return
	}
	memoryText := files.Memory
	if dbMem, ok := c.loadCaptainMemoryText(ctx, thread, &files.Memory); ok {
		memoryText = dbMem
	}
	c.botFiles.absorbAll(thread.ID, files.Soul, memoryText, files.CrewRules, files.Notes)
	// A cloud captain's sandbox is reclaimed when idle: keep its home text (TON-228).
	c.snapshotCloudBotHome(thread, files)
}

// botTurn is what a bot (captain) turn gets on top of a regular turn.
type botTurn struct {
	brief        string
	promptPrefix string
}

const (
	botHomeTimeout   = 20 * time.Second
	botAbsorbTimeout = 5 * time.Second
)

// prepareBotTurn makes sure the bot's home exists on its target (existing captains get theirs
// lazily here), reads SOUL.md, MEMORY.md, CREW.md and NOTES.md, and builds the bot preamble.
// When the bot resumes a session and any of those files changed since its last turn, it also
// returns a prompt prefix with the new text, since a resumed session may not see refreshed
// system instructions. It never fails the turn: an unreachable home just leaves the files out
// of the preamble.
func (c *Coordinator) prepareBotTurn(
	ctx context.Context,
	thread protocol.Thread,
	execTarget target.ExecutionTarget,
	cwd string,
	turnIndex int,
	fleet *protocol.FleetSummary,
	apiURL string,
	userMessage string,
	checkout projectCheckoutInfo,
	people []WorkstreamPerson,
	senderName string,
) botTurn {
	out := botTurn{}
	freshSession := strings.TrimSpace(thread.HarnessSessionID) == ""
	in := BotPreambleInput{
		Bot:           thread,
		Cwd:           cwd,
		Fleet:         fleet,
		APIURL:        apiURL,
		HasConnectors: c.botHasConnectors(ctx, thread, userMessage),
		Members:       people,
		Sender:        senderName,
	}
	if protocol.IsWorkstream(thread) {
		if store, ok := c.store.(interface {
			WorkstreamIssueCode(context.Context, string, string) (string, error)
		}); ok {
			issueCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			in.WorkstreamIssueCode, _ = store.WorkstreamIssueCode(issueCtx, thread.WorkspaceID, thread.ID)
			cancel()
		}
	}
	if svc, _ := c.cloudService(); svc != nil {
		in.SharesSandboxes, in.MostSandboxes = svc.SharesCrew(), svc.MostRunning(thread.CreatedByUserID)
	}
	in.Setup = c.loadBotSetup(ctx, thread)
	checkout.applyTo(&in.Setup)

	c.cfgMu.RLock()
	issuesFn := c.openIssuesProvider
	outcomesFn := c.outcomesProvider
	flowsFn := c.activeFlowsProvider
	c.cfgMu.RUnlock()

	var (
		wg          sync.WaitGroup
		outcomes    []protocol.Outcome
		openIssues  []protocol.Issue
		activeFlows []protocol.Flow
		flowsTotal  int
	)
	if outcomesFn != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ocCtx, cancelOc := context.WithTimeout(ctx, 3*time.Second)
			defer cancelOc()
			list, err := outcomesFn(ocCtx, thread.ID)
			if err != nil {
				log.Printf("bot preamble: load outcomes for %s: %s", thread.ID, errkind.Of(err))
				return
			}
			outcomes = list
		}()
	}
	if issuesFn != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			issCtx, cancelIss := context.WithTimeout(ctx, 4*time.Second)
			defer cancelIss()
			list, err := issuesFn(issCtx, thread.WorkspaceID, thread.ProjectID, thread.ID)
			if err != nil {
				log.Printf("bot preamble: load open issues for %s: %s", thread.ID, errkind.Of(err))
				return
			}
			openIssues = list
		}()
	}
	if flowsFn != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			flCtx, cancelFl := context.WithTimeout(ctx, 3*time.Second)
			defer cancelFl()
			list, total, err := flowsFn(flCtx, thread.WorkspaceID, thread.ID)
			if err != nil {
				log.Printf("bot preamble: load active flows for %s: %s", thread.ID, errkind.Of(err))
				return
			}
			activeFlows = list
			flowsTotal = total
		}()
	}
	wg.Wait()
	if len(outcomes) > 0 {
		in.Outcomes = outcomes
	}
	if len(openIssues) > 0 {
		in.OpenIssues = openIssues
	}
	if len(activeFlows) > 0 {
		in.ActiveFlows = activeFlows
		in.ActiveFlowsTotal = flowsTotal
	}

	homeCtx, cancel := context.WithTimeout(ctx, botHomeTimeout)
	files, err := c.ensureBotHome(homeCtx, thread, execTarget, bothome.Spec{
		ID:          thread.ID,
		Name:        thread.Title,
		Dir:         thread.BotHome,
		Description: thread.CaptainDescription,
	})
	cancel()
	if err != nil {
		in.Home = thread.BotHome
		in.FilesErr = err.Error()
		if dbMem, ok := c.loadCaptainMemoryText(ctx, thread, nil); ok {
			in.Memory = dbMem
			in.HasStructuredMemory = true
		}
		out.brief = BuildBotPreamble(in)
		return out
	}

	if files.Dir != thread.BotHome {
		// Existing captains get their home here and keep their cwd: a Claude session is tied to it.
		c.recordBotHome(ctx, thread.ID, files.Dir)
	}

	in.Home = files.Dir
	in.Soul = files.Soul
	in.Memory = files.Memory
	if dbMem, ok := c.loadCaptainMemoryText(ctx, thread, &files.Memory); ok {
		in.Memory = dbMem
		in.HasStructuredMemory = true
	}
	in.CrewRules = files.CrewRules
	in.Notes = files.Notes
	in.FirstRun = freshSession && turnIndex <= 1
	out.brief = BuildBotPreamble(in)

	ch := c.botFiles.observeAll(thread.ID, files.Soul, in.Memory, files.CrewRules, files.Notes, freshSession)
	out.promptPrefix = botFilesChangedPrefixAllMode(ch, files.Soul, in.Memory, files.CrewRules, files.Notes, in.HasStructuredMemory)
	return out
}

const botSetupTimeout = 4 * time.Second

// botHasConnectors reports whether connector tool/reply guidance should be injected for this
// bot turn: true when the incoming message arrived via a connector or when the bot has at least
// one enabled connector bound to it.
func (c *Coordinator) botHasConnectors(ctx context.Context, thread protocol.Thread, userMessage string) bool {
	if strings.HasPrefix(strings.TrimSpace(userMessage), "[via ") {
		return true
	}
	cs, ok := c.store.(BotConnectorStore)
	if !ok {
		return false
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	list, err := cs.ListConnectors(checkCtx, thread.WorkspaceID)
	if err != nil {
		return false
	}
	for _, conn := range list {
		if conn.Enabled && strings.TrimSpace(conn.BotID) == thread.ID {
			return true
		}
	}
	return false
}

// loadBotSetup reads what "Your setup" says: the bot's project and repository, the target it
// runs on, and the names of crew placement overrides. Lookups that fail are left out.
func (c *Coordinator) loadBotSetup(ctx context.Context, thread protocol.Thread) BotSetup {
	ctx, cancel := context.WithTimeout(ctx, botSetupTimeout)
	defer cancel()

	tgt, _ := c.store.GetTarget(ctx, thread.TargetID)
	var proj *protocol.Project
	if pid := strings.TrimSpace(thread.ProjectID); pid != "" {
		if p, err := c.store.GetProject(ctx, pid); err == nil {
			proj = &p
		}
	}
	setup := ResolveBotSetup(thread, proj, tgt)

	extra, _ := c.store.(BotSetupStore)
	if extra != nil && proj != nil {
		if env, err := extra.GetEnvironmentByProject(ctx, proj.ID); err == nil && len(env.Spec.Repositories) > 0 {
			repo := env.Spec.Repositories[0]
			setup.RepoURL = strings.TrimSpace(repo.URL)
			if setup.DefaultBranch == "" {
				setup.DefaultBranch = strings.TrimSpace(repo.Branch)
			}
		}
	}
	switch {
	case setup.CrewMachineID != "":
		if extra != nil {
			if m, err := extra.GetMachine(ctx, setup.CrewMachineID); err == nil {
				setup.CrewWhereName = strings.TrimSpace(m.Name)
			}
		}
	case setup.CrewTargetID != "":
		if t, err := c.store.GetTarget(ctx, setup.CrewTargetID); err == nil {
			setup.CrewWhereName = strings.TrimSpace(t.Name)
		}
	}
	return setup
}

func (c *Coordinator) recordBotHome(ctx context.Context, threadID, home string) {
	if s, ok := c.store.(BotHomeStore); ok {
		_ = s.SetThreadBotHome(ctx, threadID, home)
		return
	}
	if latest, err := c.store.GetThread(ctx, threadID); err == nil {
		latest.BotHome = home
		_, _ = c.store.UpdateThread(ctx, latest)
	}
}
