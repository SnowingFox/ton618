package turn

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	defaultCrewWakeDebounce = 2 * time.Second
	maxConsecutiveAutoWakes = 10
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
	deliver        func(botID, message string)
}

func newCrewWakeCoalescer(debounce time.Duration, maxConsecutive int, deliver func(botID, message string)) *crewWakeCoalescer {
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
	deliver(botID, formatCrewWakeMessage(evs))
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
	}
	return sb.String()
}

// SetCrewWakeDebounce overrides the coalescing debounce window for crew-to-bot auto-wakes.
func (c *Coordinator) SetCrewWakeDebounce(d time.Duration) {
	if c.crewWaker != nil {
		c.crewWaker.SetDebounce(d)
	}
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
	c.crewWaker.Enqueue(bot.ID, ev)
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

func (c *Coordinator) deliverCrewWake(botID, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	bot, err := c.store.GetThread(ctx, botID)
	if err != nil || !shouldAutoWakeBot(bot) {
		return
	}
	_, _ = c.SendOrSteer(ctx, botID, StartTurnInput{
		Message:  message,
		AutoWake: true,
	})
}
