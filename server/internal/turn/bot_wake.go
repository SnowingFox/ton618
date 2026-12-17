package turn

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	defaultCrewWakeDebounce    = 2 * time.Second
	maxConsecutiveAutoWakes    = 10
	maxIssueCommentWakeTargets = 2
	maxIssueCommentBodyRunes   = 1500
)

type crewWakeEvent struct {
	ThreadID string
	Code     string
	Title    string
	Status   string
	Branch   string
	Summary  string
	// IssueCode / IssueStatus are the crew thread's assigned issue, when it has one.
	IssueCode   string
	IssueStatus string
	// Stack: the crew branch's layer (parent and how far behind it is) and the branches
	// stacked on it that are behind it, read from git when the wake is queued.
	StackParent     string
	StackBehind     int
	RestackChildren []string
}

type botWakeBucket struct {
	events map[string]crewWakeEvent
	order  []string
	timer  *time.Timer
	gen    uint64
}

// crewWakeCoalescer batches crew completion and human-gate events per owning bot over a short
// debounce window and caps consecutive auto-wakes until a human interacts with the bot.
type crewWakeCoalescer struct {
	mu             sync.Mutex
	debounce       time.Duration
	maxConsecutive int
	stopped        bool
	pending        map[string]*botWakeBucket
	consecutive    map[string]int
	deliver        func(botID, message string, source *protocol.MessageSource)
}

func newCrewWakeCoalescer(debounce time.Duration, maxConsecutive int, deliver func(botID, message string, source *protocol.MessageSource)) *crewWakeCoalescer {
	if debounce <= 0 {
		debounce = defaultCrewWakeDebounce
	}
	if maxConsecutive <= 0 {
		maxConsecutive = maxConsecutiveAutoWakes
	}
	return &crewWakeCoalescer{
		debounce:       debounce,
		maxConsecutive: maxConsecutive,
		pending:        make(map[string]*botWakeBucket),
		consecutive:    make(map[string]int),
		deliver:        deliver,
	}
}

func (w *crewWakeCoalescer) SetDebounce(d time.Duration) {
	if w == nil || d <= 0 {
		return
	}
	w.mu.Lock()
	w.debounce = d
	w.mu.Unlock()
}

func (w *crewWakeCoalescer) Enqueue(botID string, ev crewWakeEvent) {
	botID = strings.TrimSpace(botID)
	ev.ThreadID = strings.TrimSpace(ev.ThreadID)
	if w == nil || botID == "" || ev.ThreadID == "" {
		return
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	if w.pending == nil {
		w.pending = make(map[string]*botWakeBucket)
	}
	b := w.pending[botID]
	if b == nil {
		b = &botWakeBucket{
			events: make(map[string]crewWakeEvent),
		}
		w.pending[botID] = b
	}
	if _, exists := b.events[ev.ThreadID]; !exists {
		b.order = append(b.order, ev.ThreadID)
	}
	b.events[ev.ThreadID] = ev

	if b.timer != nil {
		b.timer.Stop()
	}
	b.gen++
	gen := b.gen
	delay := w.debounce
	if delay <= 0 {
		delay = defaultCrewWakeDebounce
	}
	b.timer = time.AfterFunc(delay, func() {
		w.flushBucket(botID, b, gen)
	})
}

func (w *crewWakeCoalescer) flushBucket(botID string, expected *botWakeBucket, gen uint64) {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	cur := w.pending[botID]
	if cur != expected || cur.gen != gen {
		w.mu.Unlock()
		return
	}
	delete(w.pending, botID)

	limit := w.maxConsecutive
	if limit <= 0 {
		limit = maxConsecutiveAutoWakes
	}
	if w.consecutive == nil {
		w.consecutive = make(map[string]int)
	}
	if w.consecutive[botID] >= limit {
		w.mu.Unlock()
		return
	}
	w.consecutive[botID]++

	evs := make([]crewWakeEvent, 0, len(cur.order))
	for _, tid := range cur.order {
		if ev, ok := cur.events[tid]; ok {
			evs = append(evs, ev)
		}
	}
	deliver := w.deliver
	w.mu.Unlock()

	if len(evs) == 0 || deliver == nil {
		return
	}
	deliver(botID, formatCrewWakeMessage(evs), crewWakeSource(evs))
}

// crewWakeSource is the structured form of a [crew update] message for the UI.
func crewWakeSource(evs []crewWakeEvent) *protocol.MessageSource {
	src := &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate}
	for _, ev := range evs {
		src.Items = append(src.Items, protocol.MessageSourceItem{
			ThreadID:    ev.ThreadID,
			ThreadCode:  strings.TrimSpace(ev.Code),
			Title:       strings.TrimSpace(ev.Title),
			Status:      strings.TrimSpace(ev.Status),
			IssueCode:   strings.TrimSpace(ev.IssueCode),
			IssueStatus: strings.TrimSpace(ev.IssueStatus),
			Branch:      strings.TrimSpace(ev.Branch),
			Summary:     strings.TrimSpace(ev.Summary),

			StackParent:     strings.TrimSpace(ev.StackParent),
			StackBehind:     ev.StackBehind,
			RestackChildren: ev.RestackChildren,
		})
	}
	return src
}

// ResetBot clears the consecutive auto-wake counter when a human starts or steers a turn on botID.
func (w *crewWakeCoalescer) ResetBot(botID string) {
	if w == nil || strings.TrimSpace(botID) == "" {
		return
	}
	w.mu.Lock()
	delete(w.consecutive, strings.TrimSpace(botID))
	w.mu.Unlock()
}

// ConsecutiveCount returns how many consecutive auto-wakes have been delivered for botID.
func (w *crewWakeCoalescer) ConsecutiveCount(botID string) int {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.consecutive[strings.TrimSpace(botID)]
}

// Stop cancels all pending debounce timers and prevents further auto-wakes during shutdown.
func (w *crewWakeCoalescer) Stop() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.stopped = true
	for id, b := range w.pending {
		if b != nil && b.timer != nil {
			b.timer.Stop()
		}
		delete(w.pending, id)
	}
	w.mu.Unlock()
}

// FlushPending immediately drains and delivers every queued crew-to-bot wake without waiting
// for the debounce timer (used during hot-reload drain so the dying generation never exits
// before handing off its final `[crew update]` wake).
func (w *crewWakeCoalescer) FlushPending() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.stopped || len(w.pending) == 0 {
		w.mu.Unlock()
		return
	}
	limit := w.maxConsecutive
	if limit <= 0 {
		limit = maxConsecutiveAutoWakes
	}
	if w.consecutive == nil {
		w.consecutive = make(map[string]int)
	}
	type delivery struct {
		botID   string
		message string
		source  *protocol.MessageSource
	}
	var out []delivery
	for botID, b := range w.pending {
		if b != nil && b.timer != nil {
			b.timer.Stop()
		}
		delete(w.pending, botID)
		if b == nil || len(b.order) == 0 || w.consecutive[botID] >= limit {
			continue
		}
		evs := make([]crewWakeEvent, 0, len(b.order))
		for _, tid := range b.order {
			if ev, ok := b.events[tid]; ok {
				evs = append(evs, ev)
			}
		}
		if len(evs) == 0 {
			continue
		}
		w.consecutive[botID]++
		out = append(out, delivery{botID: botID, message: formatCrewWakeMessage(evs), source: crewWakeSource(evs)})
	}
	deliver := w.deliver
	w.mu.Unlock()

	if deliver == nil {
		return
	}
	for _, d := range out {
		deliver(d.botID, d.message, d.source)
	}
}

// Stopped reports whether the coalescer has been shut down.
func (w *crewWakeCoalescer) Stopped() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stopped
}

func shouldAutoWakeBot(bot protocol.Thread) bool {
	if !bot.IsCaptain || bot.Archived {
		return false
	}
	if bot.BotConfig == nil || bot.BotConfig.AutoWakeOnCrewDone == nil {
		return true
	}
	return *bot.BotConfig.AutoWakeOnCrewDone
}

func lastLineSummary(raw string, maxRunes int) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.Join(strings.Fields(strings.TrimSpace(lines[i])), " ")
		if line == "" {
			continue
		}
		runes := []rune(line)
		if maxRunes > 0 && len(runes) > maxRunes {
			return strings.TrimSpace(string(runes[:maxRunes])) + "..."
		}
		return line
	}
	return ""
}

func formatCrewWakeMessage(evs []crewWakeEvent) string {
	var sb strings.Builder
	sb.WriteString("[crew update]")
	for _, ev := range evs {
		ref := strings.TrimSpace(ev.Code)
		if ref == "" {
			ref = ev.ThreadID
		}
		sb.WriteString("\n- ")
		sb.WriteString(ref)
		if title := strings.TrimSpace(ev.Title); title != "" {
			sb.WriteString(fmt.Sprintf(" %q", title))
		}
		if st := strings.TrimSpace(ev.Status); st != "" {
			sb.WriteString(" [" + st + "]")
		}
		if ic := strings.TrimSpace(ev.IssueCode); ic != "" {
			sb.WriteString(" " + ic)
			if is := strings.TrimSpace(ev.IssueStatus); is != "" {
				sb.WriteString(" " + is)
			}
		}
		if br := strings.TrimSpace(ev.Branch); br != "" {
			sb.WriteString(" (branch: " + br + ")")
		}
		if sum := strings.TrimSpace(ev.Summary); sum != "" {
			sb.WriteString(" — " + sum)
		}
		if note := crewStackNote(ev); note != "" {
			// Indented, not a "- " line: older parsers of this message skip it.
			sb.WriteString("\n  " + note)
		}
	}
	return sb.String()
}

// crewStackNote is the parent-moved signal of a crew update: which stacked layers fell behind
// their parent and need a restack. Empty when the crew branch is not part of a stack or
// nothing is behind.
func crewStackNote(ev crewWakeEvent) string {
	var parts []string
	if p := strings.TrimSpace(ev.StackParent); p != "" && ev.StackBehind > 0 {
		parts = append(parts, fmt.Sprintf("this layer is %d behind its parent %s", ev.StackBehind, p))
	}
	if len(ev.RestackChildren) > 0 {
		parts = append(parts, "stacked on it and now behind: "+strings.Join(ev.RestackChildren, ", "))
	}
	if len(parts) == 0 {
		return ""
	}
	return "[stack] " + strings.Join(parts, "; ") + " (restack: `galaxia prs restack`)"
}

// SetCrewWakeDebounce overrides the coalescing debounce window for crew-to-bot auto-wakes.
func (c *Coordinator) SetCrewWakeDebounce(d time.Duration) {
	if c.crewWaker != nil {
		c.crewWaker.SetDebounce(d)
	}
}

// SetCrewWakeForwarder installs a relay callback (used during hot-reload drain) so crew
// completion wakes are handed off to the new active server generation instead of starting
// a new turn inside the draining process.
func (c *Coordinator) SetCrewWakeForwarder(fn func(botID, message string, source *protocol.MessageSource)) {
	c.cfgMu.Lock()
	c.crewWakeForward = fn
	c.cfgMu.Unlock()
}

// FlushPendingCrewWakes synchronously flushes any debounced crew-to-bot wake events before a
// draining process shuts down, ensuring a crew turn that finished right as WaitAllIdle returned
// still wakes its Captain.
func (c *Coordinator) FlushPendingCrewWakes() {
	if c.crewWaker != nil {
		c.crewWaker.FlushPending()
	}
}

// DeliverForwardedCrewWake receives a crew-to-bot wake forwarded from a draining older server
// generation and delivers it into the Captain thread on this active generation.
func (c *Coordinator) DeliverForwardedCrewWake(botID, message string, source *protocol.MessageSource) {
	c.deliverCrewWakeLocal(botID, message, source)
}

func (c *Coordinator) maybeNotifyCaptainCrewEvent(ctx context.Context, thread protocol.Thread, status, summary string) {
	if c.crewWaker == nil || thread.IsCaptain {
		return
	}
	botID := strings.TrimSpace(thread.CaptainID)
	if botID == "" {
		return
	}
	bot, err := c.store.GetThread(ctx, botID)
	if err != nil || !shouldAutoWakeBot(bot) {
		return
	}
	// Crew started by an integration thread (TON-75) report back to that thread, so the work
	// for a Lark conversation never lands in the captain's main chat.
	wakeID := bot.ID
	if origin := strings.TrimSpace(thread.OriginThreadID); origin != "" {
		if o, oErr := c.store.GetThread(ctx, origin); oErr == nil && !o.Archived && o.IntegrationBotID == bot.ID {
			wakeID = o.ID
		}
	}
	ev := crewWakeEvent{
		ThreadID: thread.ID,
		Code:     thread.Code,
		Title:    thread.Title,
		Status:   status,
		Branch:   thread.Branch,
		Summary:  lastLineSummary(summary, 180),
	}
	if iss, ok := c.crewAssignedIssue(ctx, thread); ok {
		ev.IssueCode = strings.TrimSpace(iss.Code)
		ev.IssueStatus = string(iss.Status)
	}
	ev.StackParent, ev.StackBehind, ev.RestackChildren = c.crewStackState(ctx, thread)
	c.crewWaker.Enqueue(wakeID, ev)
}

// crewStackState reads the crew branch's stacked-diff layer from git (branch.<b>.galaxia-parent):
// its parent and how far behind it is, and the stacked children that are behind the branch.
// Zero values when the branch isn't stacked or git can't be reached within a few seconds.
func (c *Coordinator) crewStackState(ctx context.Context, thread protocol.Thread) (string, int, []string) {
	branch := strings.TrimSpace(thread.Branch)
	cwd := strings.TrimSpace(thread.WorktreePath)
	if branch == "" || cwd == "" || c.store == nil {
		return "", 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return "", 0, nil
	}
	rt, err := c.resolveThreadNode(ctx, thread, tgtCfg.NodeID)
	if err != nil {
		return "", 0, nil
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil || execTarget == nil {
		return "", 0, nil
	}
	reader, ok := target.Git(execTarget).(interface {
		StackLayers(ctx context.Context, cwd string, branches []string) ([]protocol.BranchLayer, error)
	})
	if !ok {
		return "", 0, nil
	}
	layers, err := reader.StackLayers(ctx, cwd, nil)
	if err != nil {
		return "", 0, nil
	}
	return stackStateFor(branch, layers)
}

// isBranchInStack reports whether branch actually has a recorded parent layer or child layer in
// cwd, so stacked-diff hints are only injected into crew threads that are part of a stack.
func (c *Coordinator) isBranchInStack(ctx context.Context, execTarget target.ExecutionTarget, cwd, branch string) bool {
	branch = strings.TrimSpace(branch)
	cwd = strings.TrimSpace(cwd)
	if branch == "" || cwd == "" || execTarget == nil {
		return false
	}
	reader, ok := target.Git(execTarget).(interface {
		StackLayers(ctx context.Context, cwd string, branches []string) ([]protocol.BranchLayer, error)
	})
	if !ok {
		return false
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	layers, err := reader.StackLayers(checkCtx, cwd, nil)
	if err != nil {
		return false
	}
	for _, l := range layers {
		if l.LandedInto != "" {
			continue
		}
		if l.Branch == branch && l.Parent != "" {
			return true
		}
		if l.Parent == branch {
			return true
		}
	}
	return false
}

// stackStateFor picks branch's own layer and its behind children out of every recorded layer.
func stackStateFor(branch string, layers []protocol.BranchLayer) (string, int, []string) {
	var parent string
	var behind int
	var children []string
	for _, l := range layers {
		if l.LandedInto != "" {
			continue
		}
		if l.Branch == branch {
			parent, behind = l.Parent, l.Behind
		}
		if l.Parent == branch && l.Behind > 0 {
			children = append(children, fmt.Sprintf("%s (%d behind)", l.Branch, l.Behind))
		}
	}
	sort.Strings(children)
	return parent, behind, children
}

// crewAssignedIssue is the issue assigned to a crew thread (assigned_thread_id = its id), read
// through the optional IssueStore when the wake is queued, so the bot sees the issue's status.
func (c *Coordinator) crewAssignedIssue(ctx context.Context, thread protocol.Thread) (protocol.Issue, bool) {
	is, ok := c.store.(IssueStore)
	if !ok {
		return protocol.Issue{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	issues, err := is.ListIssuesForThread(ctx, thread.WorkspaceID, thread.ID)
	if err != nil {
		return protocol.Issue{}, false
	}
	for _, iss := range issues {
		if iss.AssignedThreadID == thread.ID && strings.TrimSpace(iss.Code) != "" {
			return iss, true
		}
	}
	return protocol.Issue{}, false
}

func (c *Coordinator) deliverCrewWake(botID, message string, source *protocol.MessageSource) {
	c.cfgMu.RLock()
	forward := c.crewWakeForward
	c.cfgMu.RUnlock()
	if forward != nil {
		forward(botID, message, source)
		return
	}
	c.deliverCrewWakeLocal(botID, message, source)
}

func (c *Coordinator) deliverCrewWakeLocal(botID, message string, source *protocol.MessageSource) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	bot, err := c.store.GetThread(ctx, botID)
	if err != nil {
		return
	}
	if bot.IntegrationBotID != "" && !bot.IsCaptain {
		// An integration thread: wake it while its captain auto-wakes on crew.
		if bot.Archived {
			return
		}
		cap, cErr := c.store.GetThread(ctx, bot.IntegrationBotID)
		if cErr != nil || !shouldAutoWakeBot(cap) {
			return
		}
	} else if !shouldAutoWakeBot(bot) {
		return
	}
	_, _ = c.SendOrSteer(ctx, botID, StartTurnInput{
		Message:  message,
		AutoWake: true,
		Source:   source,
	})
}

func canWakeThreadOnIssueComment(th protocol.Thread) bool {
	if strings.TrimSpace(th.ID) == "" || th.Archived {
		return false
	}
	if th.IsCaptain {
		return shouldAutoWakeBot(th)
	}
	return true
}

type mentionTokenCandidate struct {
	token    string
	runeLen  int
	threadID string
}

func isMentionPrevBlocked(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func isMentionNextBlocked(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
}

func matchMentionToken(after, tok string) (int, bool) {
	if tok == "" || len(after) == 0 {
		return 0, false
	}
	ai := 0
	for _, tr := range tok {
		if ai >= len(after) {
			return 0, false
		}
		ar, size := utf8.DecodeRuneInString(after[ai:])
		if unicode.ToLower(ar) != unicode.ToLower(tr) {
			return 0, false
		}
		ai += size
	}
	if ai < len(after) {
		nextR, _ := utf8.DecodeRuneInString(after[ai:])
		if isMentionNextBlocked(nextR) {
			return 0, false
		}
	}
	return ai, true
}

// ResolveIssueCommentWakeTargets chooses up to maxIssueCommentWakeTargets non-archived thread IDs
// to wake when comment is posted on issue, given the workspace captains and the issue's
// assigned/linked threads in candidates.
//
// Loop prevention: only human ("user") comments trigger wakes; bot and thread comments wake nobody.
// When comment.Body contains explicit @mentions (matching @<threadCode> for captains and the
// issue's assigned/linked threads, or @<captainTitle> for captains, case-insensitively with word
// boundaries), only those mentioned targets are returned (deduped, in order of appearance, max 2).
// Otherwise, the issue's non-archived AssignedThreadID is woken, falling back to its non-archived
// CaptainID.
func ResolveIssueCommentWakeTargets(issue protocol.Issue, comment protocol.IssueComment, candidates []protocol.Thread) []string {
	return resolveIssueCommentWakeTargets(issue, comment, candidates)
}

func resolveIssueCommentWakeTargets(issue protocol.Issue, comment protocol.IssueComment, candidates []protocol.Thread) []string {
	if !strings.EqualFold(strings.TrimSpace(comment.AuthorKind), string(protocol.IssueActorUser)) {
		return nil
	}

	byID := make(map[string]protocol.Thread, len(candidates))
	for _, th := range candidates {
		id := strings.TrimSpace(th.ID)
		if id != "" {
			th.ID = id
			byID[id] = th
		}
	}

	issueThreadIDs := make(map[string]bool, len(issue.Links)+2)
	if id := strings.TrimSpace(issue.AssignedThreadID); id != "" {
		issueThreadIDs[id] = true
	}
	if id := strings.TrimSpace(issue.CaptainID); id != "" {
		issueThreadIDs[id] = true
	}
	for _, lk := range issue.Links {
		if lk.Kind == protocol.IssueLinkThread {
			if id := strings.TrimSpace(lk.ThreadID); id != "" {
				issueThreadIDs[id] = true
			}
		}
	}

	seenTok := make(map[string]bool)
	var tokens []mentionTokenCandidate
	addToken := func(raw, threadID string) {
		tok := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if tok == "" {
			return
		}
		key := strings.ToLower(tok)
		if seenTok[key] {
			return
		}
		seenTok[key] = true
		tokens = append(tokens, mentionTokenCandidate{
			token:    tok,
			runeLen:  utf8.RuneCountInString(tok),
			threadID: threadID,
		})
	}
	registerCandidate := func(th protocol.Thread) {
		id := strings.TrimSpace(th.ID)
		if id == "" {
			return
		}
		th.ID = id
		if !canWakeThreadOnIssueComment(th) {
			return
		}
		if !th.IsCaptain && !issueThreadIDs[id] {
			return
		}
		if th.Code != "" {
			addToken(th.Code, id)
		}
		if th.IsCaptain && th.Title != "" {
			addToken(th.Title, id)
		}
	}

	// Prefer the issue's own captain / assigned thread if two captains share a title.
	if cid := strings.TrimSpace(issue.CaptainID); cid != "" {
		if th, ok := byID[cid]; ok {
			registerCandidate(th)
		}
	}
	if aid := strings.TrimSpace(issue.AssignedThreadID); aid != "" {
		if th, ok := byID[aid]; ok {
			registerCandidate(th)
		}
	}
	for _, th := range candidates {
		registerCandidate(th)
	}

	sort.Slice(tokens, func(i, j int) bool {
		if tokens[i].runeLen != tokens[j].runeLen {
			return tokens[i].runeLen > tokens[j].runeLen
		}
		return strings.ToLower(tokens[i].token) < strings.ToLower(tokens[j].token)
	})

	// 1. Scan for explicit @mentions in order of appearance (deduped, capped at maxIssueCommentWakeTargets).
	var targets []string
	seenTarget := make(map[string]bool, maxIssueCommentWakeTargets)
	body := comment.Body
	for pos := 0; pos < len(body) && len(targets) < maxIssueCommentWakeTargets; {
		rel := strings.IndexByte(body[pos:], '@')
		if rel < 0 {
			break
		}
		atIdx := pos + rel
		if atIdx > 0 {
			prevR, _ := utf8.DecodeLastRuneInString(body[:atIdx])
			if isMentionPrevBlocked(prevR) {
				pos = atIdx + 1
				continue
			}
		}
		after := body[atIdx+1:]
		matched := false
		for _, cand := range tokens {
			if matchedLen, ok := matchMentionToken(after, cand.token); ok {
				if !seenTarget[cand.threadID] {
					seenTarget[cand.threadID] = true
					targets = append(targets, cand.threadID)
				}
				pos = atIdx + 1 + matchedLen
				matched = true
				break
			}
		}
		if !matched {
			pos = atIdx + 1
		}
	}
	if len(targets) > 0 {
		return targets
	}

	// 2. Fallback when no explicit mention matched: assigned thread first, then owning captain.
	if aid := strings.TrimSpace(issue.AssignedThreadID); aid != "" {
		if th, ok := byID[aid]; ok && canWakeThreadOnIssueComment(th) {
			return []string{th.ID}
		}
	}
	if cid := strings.TrimSpace(issue.CaptainID); cid != "" {
		if th, ok := byID[cid]; ok && canWakeThreadOnIssueComment(th) {
			return []string{th.ID}
		}
	}
	return nil
}

func formatIssueCommentWakeMessage(issue protocol.Issue, comment protocol.IssueComment) string {
	ref := strings.TrimSpace(issue.Code)
	if ref == "" {
		ref = strings.TrimSpace(issue.ID)
	}
	title := collapseCaptainPreview(issue.Title, 140)
	status := strings.TrimSpace(string(issue.Status))
	author := strings.TrimSpace(comment.AuthorName)
	if author == "" {
		if strings.EqualFold(strings.TrimSpace(comment.AuthorKind), string(protocol.IssueActorUser)) {
			author = "the owner"
		} else {
			author = "someone"
		}
	}
	body := strings.TrimSpace(strings.ReplaceAll(comment.Body, "\r\n", "\n"))
	if runes := []rune(body); len(runes) > maxIssueCommentBodyRunes {
		body = strings.TrimSpace(string(runes[:maxIssueCommentBodyRunes])) + "..."
	}

	var sb strings.Builder
	sb.WriteString("[issue comment]")
	if ref != "" {
		sb.WriteString(" " + ref)
	}
	if title != "" {
		sb.WriteString(fmt.Sprintf(" %q", title))
	}
	if status != "" {
		sb.WriteString(" (status: " + status + ")")
	}
	sb.WriteString(" — " + author + " commented:\n")
	sb.WriteString(body)
	sb.WriteString("\n\nReply directly on the issue with `galaxia issues comment ")
	if ref != "" {
		sb.WriteString(ref)
	} else {
		sb.WriteString("<code>")
	}
	sb.WriteString(" \"...\"` (and update its status if needed).")
	return sb.String()
}

// NotifyIssueComment wakes or steers targetThreadID with a formatted [issue comment] message.
// Archived threads and captains with auto-wake disabled are skipped. Human ("user") comments
// reset the bot's consecutive crew auto-wake counter so owner feedback always gets through.
//
// senderUserID is the authenticated person who wrote the comment, and the woken turn runs as
// them (StartTurnInput.UserID): their identity, their routes, and never another member's
// subscription or personal key. It is never taken from comment.AuthorID (TON-125). A human
// comment without a sender wakes nobody: an empty UserID would make the turn run as the thread
// owner.
func (c *Coordinator) NotifyIssueComment(ctx context.Context, targetThreadID string, issue protocol.Issue, comment protocol.IssueComment, senderUserID string) error {
	if c == nil || c.store == nil {
		return nil
	}
	if c.crewWaker != nil && c.crewWaker.Stopped() {
		return nil
	}
	targetThreadID = strings.TrimSpace(targetThreadID)
	if targetThreadID == "" {
		return nil
	}
	isHuman := strings.EqualFold(strings.TrimSpace(comment.AuthorKind), string(protocol.IssueActorUser))
	senderUserID = strings.TrimSpace(senderUserID)
	if isHuman && senderUserID == "" {
		return nil
	}
	th, err := c.store.GetThread(ctx, targetThreadID)
	if err != nil {
		return err
	}
	if !canWakeThreadOnIssueComment(th) {
		return nil
	}

	if isHuman && c.crewWaker != nil {
		c.crewWaker.ResetBot(th.ID)
	}
	userID := ""
	if isHuman {
		userID = senderUserID
	}
	_, err = c.SendOrSteer(ctx, th.ID, StartTurnInput{
		Message:  formatIssueCommentWakeMessage(issue, comment),
		UserID:   userID,
		AutoWake: !isHuman,
		Source:   issueCommentSource(issue, comment),
	})
	return err
}

// issueCommentSource is the structured form of an [issue comment] message for the UI.
func issueCommentSource(issue protocol.Issue, comment protocol.IssueComment) *protocol.MessageSource {
	return &protocol.MessageSource{
		Kind:        protocol.MessageSourceIssueComment,
		IssueCode:   strings.TrimSpace(issue.Code),
		IssueStatus: strings.TrimSpace(string(issue.Status)),
		Title:       strings.TrimSpace(issue.Title),
		Author:      strings.TrimSpace(comment.AuthorName),
		AuthorKind:  strings.TrimSpace(comment.AuthorKind),
	}
}

// allows reports whether botID still has room under the consecutive auto-wake cap.
func (w *crewWakeCoalescer) allows(botID string) bool {
	if w == nil {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	limit := w.maxConsecutive
	if limit <= 0 {
		limit = maxConsecutiveAutoWakes
	}
	return !w.stopped && w.consecutive[strings.TrimSpace(botID)] < limit
}

// count takes one slot of botID's consecutive auto-wake budget.
func (w *crewWakeCoalescer) count(botID string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.consecutive == nil {
		w.consecutive = make(map[string]int)
	}
	w.consecutive[strings.TrimSpace(botID)]++
	w.mu.Unlock()
}

// CanAutoWakeCaptain reports whether a server-initiated nudge may wake this captain now: it is a
// live captain that auto-wakes, and it is under the consecutive auto-wake cap that a human
// message resets (TON-205: idle flow steps).
func (c *Coordinator) CanAutoWakeCaptain(ctx context.Context, captainID string) bool {
	bot, err := c.store.GetThread(ctx, captainID)
	if err != nil || !shouldAutoWakeBot(bot) {
		return false
	}
	return c.crewWaker.allows(captainID)
}

// AutoWakeCaptain delivers a server-initiated nudge to a captain the way a crew update does
// (steers a live turn, else starts one) and counts it toward the auto-wake cap.
func (c *Coordinator) AutoWakeCaptain(ctx context.Context, captainID, message string, source *protocol.MessageSource) error {
	c.crewWaker.count(captainID)
	_, err := c.SendOrSteer(ctx, captainID, StartTurnInput{Message: message, AutoWake: true, Source: source})
	return err
}
