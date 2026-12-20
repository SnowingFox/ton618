package automations

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// LeaderLockID is the Postgres advisory lock the scheduler leader holds. Advisory locks are per
// database, so every server generation on one database (a hot reload's draining peer, a second
// replica) competes for the same lock and only one fires schedules and wake-ups.
const LeaderLockID int64 = 618000168

// MaxPendingWakeupsPerThread bounds how many timers one thread may have waiting.
const MaxPendingWakeupsPerThread = 20

// SendFunc delivers a message to a thread: a new turn, or a steer when one is live
// (turn.Coordinator.SendOrSteer).
type SendFunc func(ctx context.Context, threadID string, in turn.StartTurnInput) (turn.SendResult, error)

// Hooks are what the service needs from the API layer (thread creation and access rules live
// there) and the coordinator. Nil hooks are skipped where that is safe.
type Hooks struct {
	Send SendFunc
	// CreateRunThread starts the thread a run works in (a project thread, or a crew thread of
	// the automation's captain), created by and visible to the run-as user.
	CreateRunThread func(ctx context.Context, a db.AutomationRecord, title string) (protocol.Thread, error)
	// CheckRunAs re-checks every run that the run-as user is still a member who can use the
	// target (TON-105/107/116). An error fails the run and disables the automation.
	CheckRunAs func(ctx context.Context, a db.AutomationRecord) error
	// CheckWakeup re-checks that the person a wake-up runs as may still write the thread.
	CheckWakeup func(ctx context.Context, w db.WakeupRow, th protocol.Thread) error
	// Broadcast sends a workspace event to the web clients.
	Broadcast func(ev protocol.WorkspaceEvent)
	// ThreadUpdated re-broadcasts a thread after its pending wake-ups changed (Thread.waiting).
	ThreadUpdated func(ctx context.Context, threadID string)
}

// Service runs automations and wake-ups and owns the scheduler loop.
type Service struct {
	db    *db.DB
	hooks Hooks
	now   func() time.Time
	// Tick is how often the leader looks for due work.
	tick time.Duration
	// LeaderRetry is how often a follower tries to take the lock.
	leaderRetry time.Duration
	logf        func(format string, args ...any)

	leader atomic.Bool
	kick   chan struct{}
	runMu  sync.Mutex // serializes ticks (Tick from tests and the loop)
}

// Options configures NewService.
type Options struct {
	Now         func() time.Time
	Tick        time.Duration
	LeaderRetry time.Duration
	Logf        func(format string, args ...any)
}

// NewService builds the service; call Start to run the scheduler.
func NewService(store *db.DB, hooks Hooks, opts Options) *Service {
	s := &Service{db: store, hooks: hooks, now: opts.Now, tick: opts.Tick, leaderRetry: opts.LeaderRetry, logf: opts.Logf, kick: make(chan struct{}, 1)}
	if s.now == nil {
		s.now = time.Now
	}
	if s.tick <= 0 {
		s.tick = 5 * time.Second
	}
	if s.leaderRetry <= 0 {
		s.leaderRetry = 5 * time.Second
	}
	if s.logf == nil {
		s.logf = log.Printf
	}
	return s
}

// SetHooks replaces the hooks (the API server wires itself in after construction).
func (s *Service) SetHooks(h Hooks) { s.hooks = h }

// IsLeader reports whether this process currently holds the scheduler lock.
func (s *Service) IsLeader() bool { return s.leader.Load() }

// Kick asks the leader loop to look for due work now (a wake-up was set for very soon).
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

/* -------------------------------------------------------------------------- */
/* Leader loop                                                                */
/* -------------------------------------------------------------------------- */

// Start runs the scheduler until ctx ends: it competes for the leader lock and, while it holds
// it, fires due triggers and wake-ups every tick. Start it under the server's watch context so a
// draining generation stops (and releases the lock) when it hands over.
func (s *Service) Start(ctx context.Context) {
	go s.loop(ctx)
}

func (s *Service) loop(ctx context.Context) {
	for ctx.Err() == nil {
		held, err := s.lead(ctx)
		if err != nil && ctx.Err() == nil {
			s.logf("automations: scheduler lock: %v", err)
		}
		if held {
			continue // lost the connection while leading: try again at once
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.leaderRetry):
		}
	}
}

// lead tries the lock once; when it gets it, it runs ticks until ctx ends or the connection
// breaks. held reports whether it was leader at all.
func (s *Service) lead(ctx context.Context) (held bool, err error) {
	conn, err := s.db.Pool().Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, LeaderLockID).Scan(&got); err != nil {
		return false, err
	}
	if !got {
		return false, nil
	}
	s.leader.Store(true)
	defer func() {
		s.leader.Store(false)
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, LeaderLockID)
	}()
	s.logf("automations: scheduler leader")
	s.recoverStale(ctx)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return true, nil
		case <-timer.C:
		case <-s.kick:
		}
		// The lock lives on this connection: if it broke, the lock is gone too.
		if _, err := conn.Exec(ctx, `SELECT 1`); err != nil {
			return true, fmt.Errorf("leader connection lost: %w", err)
		}
		s.Tick(ctx)
		timer.Reset(s.tick)
	}
}

// recoverStale runs when a process becomes leader: runs a dead process left open are failed,
// and wake-ups it claimed but never delivered go back to pending (they fire on this tick).
func (s *Service) recoverStale(ctx context.Context) {
	if n, err := s.db.FailStaleAutomationRuns(ctx, s.now().Add(-10*time.Minute)); err == nil && n > 0 {
		s.logf("automations: marked %d interrupted run(s) failed", n)
	}
	if n, err := s.db.RequeueStaleWakeups(ctx, s.now().Add(-StaleDeliveryAfter)); err == nil && n > 0 {
		s.logf("automations: re-queued %d wake-up(s) left mid-delivery", n)
	}
}

// StaleDeliveryAfter is how long a claimed wake-up may stay delivering before a new leader
// re-queues it (a delivery starts a turn in well under a minute).
const StaleDeliveryAfter = 2 * time.Minute

// RecoverStale is recoverStale for tests and callers that take over leadership by hand.
func (s *Service) RecoverStale(ctx context.Context) { s.recoverStale(ctx) }

// Tick does one round of due work: fire due triggers (missed runs folded into one), deliver due
// wake-ups, and close runs whose turn finished. Only the leader calls it outside tests.
func (s *Service) Tick(ctx context.Context) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	now := s.now()
	s.healMissingNext(ctx, now)
	if due, err := s.db.ListDueTriggers(ctx, now, 50); err != nil {
		s.logf("automations: list due triggers: %v", err)
	} else {
		for _, t := range due {
			s.fireTrigger(ctx, t, now)
		}
	}
	s.resumeQueuedRetries(ctx)
	if retries, err := s.db.ListDueAutomationRetries(ctx, now, 50); err != nil {
		s.logf("automations: list due retries: %v", err)
	} else {
		for _, r := range retries {
			s.fireRetry(ctx, r, now)
		}
	}
	if wakes, err := s.db.ClaimDueWakeups(ctx, now, 50); err != nil {
		s.logf("automations: claim wake-ups: %v", err)
	} else {
		for _, w := range wakes {
			s.deliverWakeup(ctx, w)
		}
	}
	s.finalizeRuns(ctx)
}

// healMissingNext gives schedule triggers of enabled, approved automations a cursor when they
// have none (an older row, or a failed write).
func (s *Service) healMissingNext(ctx context.Context, now time.Time) {
	rows, err := s.db.ListTriggersMissingNext(ctx)
	if err != nil {
		return
	}
	for _, t := range rows {
		if next := NextFire(t, now); next != nil {
			_ = s.db.SetTriggerNext(ctx, t.ID, next)
		}
	}
}

// NextFire is a trigger's next run after now (nil = none: a manual trigger, or a one-time
// trigger whose time passed).
func NextFire(t db.AutomationTriggerRow, now time.Time) *time.Time {
	switch protocol.AutomationTriggerKind(t.Kind) {
	case protocol.AutomationTriggerSchedule:
		sched, err := ParseSchedule(t.Cron, t.Timezone)
		if err != nil {
			return nil
		}
		n := sched.Next(now)
		if n.IsZero() {
			return nil
		}
		return &n
	case protocol.AutomationTriggerOnce:
		if t.RunAt != nil && t.RunAt.After(now) {
			v := t.RunAt.UTC()
			return &v
		}
	}
	return nil
}

func (s *Service) fireTrigger(ctx context.Context, t db.DueTrigger, now time.Time) {
	if t.NextFireAt == nil {
		return
	}
	due := *t.NextFireAt
	count, latest := 1, due
	var next *time.Time
	switch protocol.AutomationTriggerKind(t.Kind) {
	case protocol.AutomationTriggerSchedule:
		sched, err := ParseSchedule(t.Cron, t.Timezone)
		if err != nil {
			// A schedule that no longer parses never fires again.
			_, _ = s.db.ClaimTrigger(ctx, t.ID, due, nil, now)
			return
		}
		c, l, n := sched.Fold(due, now)
		count, latest = c, l
		if !n.IsZero() {
			next = &n
		}
	case protocol.AutomationTriggerOnce:
		// fires once
	default:
		_, _ = s.db.ClaimTrigger(ctx, t.ID, due, nil, now)
		return
	}
	claimed, err := s.db.ClaimTrigger(ctx, t.ID, due, next, now)
	if err != nil || !claimed {
		return
	}
	a, err := s.db.GetAutomationAnyWorkspace(ctx, t.AutomationID)
	if err != nil || !a.Enabled || (a.Approval != "" && a.Approval != string(protocol.AutomationApprovalApproved)) {
		return
	}
	if _, err := s.Launch(ctx, a, LaunchInput{
		TriggerID:    t.ID,
		TriggerKind:  t.Kind,
		ScheduledFor: &latest,
		Folded:       count,
	}); err != nil && !errors.Is(err, db.ErrDuplicateRun) {
		s.logf("automations: run %s: %v", a.ID, err)
	}
}

/* -------------------------------------------------------------------------- */
/* Runs                                                                       */
/* -------------------------------------------------------------------------- */

// LaunchInput describes one fire of an automation.
type LaunchInput struct {
	TriggerID string
	// TriggerKind: schedule | once | manual | test.
	TriggerKind string
	// ScheduledFor is the scheduled time this run stands for (nil for Run now / Test).
	ScheduledFor *time.Time
	// Folded: how many scheduled times this run covers (missed while the server was down).
	Folded int
	// StartedByUserID is the person who pressed Run now / Test ("" for schedules).
	StartedByUserID string
	// RetryCount is how many quota/429 retries preceded this launch (0 for initial runs).
	RetryCount int
}

// SkipReasonCap is the reason of a run skipped by max_runs_per_day.
func SkipReasonCap(n int) string {
	if n == 1 {
		return "Daily cap of 1 run reached"
	}
	return fmt.Sprintf("Daily cap of %d runs reached", n)
}

// Launch runs an automation once: it records the run (skipped when the daily cap is reached),
// re-checks the run-as user, finds or starts the thread and delivers the instructions as the
// run-as user. The returned run is in its state after launch (running, skipped or failed).
func (s *Service) Launch(ctx context.Context, a db.AutomationRecord, in LaunchInput) (db.AutomationRunRow, error) {
	now := s.now()
	if in.Folded <= 0 {
		in.Folded = 1
	}
	if in.TriggerKind == "" {
		in.TriggerKind = string(protocol.AutomationTriggerManual)
	}
	run := db.AutomationRunRow{
		AutomationID:    a.ID,
		WorkspaceID:     a.WorkspaceID,
		TriggerID:       in.TriggerID,
		TriggerKind:     in.TriggerKind,
		Status:          string(protocol.AutomationRunQueued),
		Folded:          in.Folded,
		ScheduledFor:    in.ScheduledFor,
		StartedByUserID: in.StartedByUserID,
		RetryCount:      in.RetryCount,
	}
	isTest := in.TriggerKind == "test"
	isRetry := in.TriggerKind == "retry"
	if a.MaxRunsPerDay > 0 && !isTest {
		dayStart := startOfDay(now, dayZone(a))
		var n int
		var err error
		if isRetry {
			n, err = s.db.CountActiveOrCompletedAutomationRunsSince(ctx, a.ID, dayStart)
		} else {
			n, err = s.db.CountAutomationRunsSince(ctx, a.ID, dayStart)
		}
		if err != nil {
			return db.AutomationRunRow{}, err
		}
		if n >= a.MaxRunsPerDay {
			run.Status = string(protocol.AutomationRunSkipped)
			run.Reason = SkipReasonCap(a.MaxRunsPerDay)
			run.FinishedAt = &now
			created, err := s.db.CreateAutomationRun(ctx, run)
			if err != nil {
				return db.AutomationRunRow{}, err
			}
			s.broadcastRun(ctx, a, created.ID)
			return created, nil
		}
	}
	created, err := s.db.CreateAutomationRun(ctx, run)
	if err != nil {
		return db.AutomationRunRow{}, err
	}
	return s.deliverRun(ctx, a, created, in)
}

// deliverRun executes a persisted `queued` automation run (re-checking run-as access, creating or
// finding the run thread, delivering the prompt, and scheduling a quota retry on 429 failures).
func (s *Service) deliverRun(ctx context.Context, a db.AutomationRecord, run db.AutomationRunRow, in LaunchInput) (db.AutomationRunRow, error) {
	isTest := in.TriggerKind == "test"
	fail := func(reason string, allowRetry bool) (db.AutomationRunRow, error) {
		_ = s.db.UpdateAutomationRun(ctx, run.ID, string(protocol.AutomationRunFailed), reason, run.ThreadID, run.TurnID)
		run.Status, run.Reason = string(protocol.AutomationRunFailed), reason
		if allowRetry && s.maybeScheduleQuotaRetry(ctx, a.ID, &run, "") {
			s.broadcastRun(ctx, a, run.ID)
			return run, nil
		}
		s.broadcastRun(ctx, a, run.ID)
		s.notifyFailure(ctx, a, run)
		return run, nil
	}

	if s.hooks.CheckRunAs != nil {
		if err := s.hooks.CheckRunAs(ctx, a); err != nil {
			_ = s.db.DisableAutomation(ctx, a.ID, err.Error())
			s.broadcastAutomation(ctx, a.WorkspaceID, a.ID)
			a.NotifyOnFailure = false
			return fail(err.Error(), false)
		}
	}
	if s.hooks.Send == nil {
		return fail("the runner is not available", false)
	}

	th, err := s.runThread(ctx, a, isTest)
	if err != nil {
		var skip SkipError
		if errors.As(err, &skip) {
			_ = s.db.UpdateAutomationRun(ctx, run.ID, string(protocol.AutomationRunSkipped), skip.Error(), "", "")
			run.Status, run.Reason = string(protocol.AutomationRunSkipped), skip.Error()
			s.broadcastRun(ctx, a, run.ID)
			return run, nil
		}
		return fail(err.Error(), false)
	}
	run.ThreadID = th.ID
	_ = s.db.UpdateAutomationRun(ctx, run.ID, string(protocol.AutomationRunQueued), "", th.ID, "")

	source := &protocol.MessageSource{
		Kind:           protocol.MessageSourceAutomation,
		AutomationID:   a.ID,
		AutomationName: a.Name,
		RunID:          run.ID,
		TriggerKind:    in.TriggerKind,
		Title:          a.Name,
	}
	if in.ScheduledFor != nil {
		source.ScheduledFor = in.ScheduledFor.UTC().Format(time.RFC3339)
	}
	if a.OutcomeID != "" {
		source.Kind = protocol.MessageSourceOutcome
		source.OutcomeID = a.OutcomeID
		source.Metric = a.OutcomeMetric
	}
	input := turn.StartTurnInput{
		Message:  FormatRunMessage(a, in),
		UserID:   a.RunAsUserID,
		AutoWake: true,
		Source:   source,
	}
	if a.ModelKey != "" {
		input.Harness = protocol.HarnessID(a.Harness)
		input.ModelKey = a.ModelKey
		input.RouteID = a.RouteID
	}
	res, err := s.hooks.Send(ctx, th.ID, input)
	if err != nil {
		return fail(SendFailureReason(err), true)
	}
	turnID := ""
	switch {
	case res.Turn != nil:
		turnID = res.Turn.ID
	case res.Steer != nil:
		turnID = res.Steer.TurnID
	}
	run.TurnID = turnID
	run.Status = string(protocol.AutomationRunRunning)
	_ = s.db.UpdateAutomationRun(ctx, run.ID, run.Status, "", th.ID, turnID)
	s.broadcastRun(ctx, a, run.ID)
	return run, nil
}

// SkipError is returned by hooks when a run should be recorded as skipped (with this reason)
// rather than failed: e.g. the captain already has its maximum number of crew running.
type SkipError string

func (e SkipError) Error() string { return string(e) }

// SendFailureReason turns a delivery error into a short visible reason.
func SendFailureReason(err error) string {
	switch {
	case errors.Is(err, turn.ErrTurnOwnerOnly):
		return "The thread is busy with another member's turn"
	case errors.Is(err, turn.ErrTurnAlreadyActive):
		return "The thread is busy"
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}

// runThread is the thread a run works in:
//   - captain + single: the captain itself (it is woken with the instructions);
//   - captain + new, and every Test: a fresh crew thread of the captain;
//   - project + single: the standing thread (started on the first run, reused after);
//   - project + new, and every Test: a fresh project thread.
func (s *Service) runThread(ctx context.Context, a db.AutomationRecord, isTest bool) (protocol.Thread, error) {
	title := a.Name
	if isTest {
		title = "Test · " + a.Name
	}
	switch protocol.AutomationTargetKind(a.TargetKind) {
	case protocol.AutomationTargetCaptain:
		if a.CaptainID == "" {
			return protocol.Thread{}, errors.New("The captain was removed")
		}
		cap, err := s.db.GetThread(ctx, a.CaptainID)
		if err != nil {
			return protocol.Thread{}, errors.New("The captain was removed")
		}
		if cap.Archived {
			return protocol.Thread{}, errors.New("The captain is archived")
		}
		if a.ThreadMode == string(protocol.AutomationThreadSingle) && !isTest {
			return cap, nil
		}
	case protocol.AutomationTargetProject:
		if a.ProjectID == "" {
			return protocol.Thread{}, errors.New("The project was removed")
		}
		if a.ThreadMode == string(protocol.AutomationThreadSingle) && !isTest && a.StandingThreadID != "" {
			if th, err := s.db.GetThread(ctx, a.StandingThreadID); err == nil && !th.Archived {
				return th, nil
			}
		}
	default:
		return protocol.Thread{}, fmt.Errorf("unknown target %q", a.TargetKind)
	}
	if s.hooks.CreateRunThread == nil {
		return protocol.Thread{}, errors.New("cannot start a thread here")
	}
	th, err := s.hooks.CreateRunThread(ctx, a, title)
	if err != nil {
		return protocol.Thread{}, err
	}
	if a.TargetKind == string(protocol.AutomationTargetProject) && a.ThreadMode == string(protocol.AutomationThreadSingle) && !isTest {
		_ = s.db.SetAutomationStandingThread(ctx, a.ID, th.ID)
	}
	return th, nil
}

// SkipMarker is how a run's agent says the preflight condition did not hold.
const SkipMarker = "[skip]"

// FormatRunMessage is the prompt an automation run delivers: a header the UI turns into the
// wake row, the optional "run when" check, and the instructions.
func FormatRunMessage(a db.AutomationRecord, in LaunchInput) string {
	var sb strings.Builder
	head := "[automation] " + a.Name
	if a.OutcomeID != "" {
		head = "[outcome check] " + firstNonEmpty(a.OutcomeMetric, a.Name)
	}
	sb.WriteString(head)
	switch in.TriggerKind {
	case "manual":
		sb.WriteString(" · Run now")
	case "test":
		sb.WriteString(" · Test run")
	case "retry":
		sb.WriteString(" · retry after rate limit")
	default:
		if in.ScheduledFor != nil {
			sb.WriteString(" · scheduled for " + in.ScheduledFor.UTC().Format("2006-01-02 15:04 MST"))
		}
	}
	sb.WriteString("\n")
	if in.Folded > 1 {
		sb.WriteString(fmt.Sprintf("(%d scheduled runs came due while ton618 was offline; this one run covers them.)\n", in.Folded))
	}
	if p := strings.TrimSpace(a.Preflight); p != "" {
		sb.WriteString("Run only when: " + p + "\nCheck that first. If it does not hold, reply with one line `" + SkipMarker + " <short reason>` and stop.\n")
	}
	sb.WriteString("\n")
	sb.WriteString(strings.TrimSpace(a.Instructions))
	return sb.String()
}

// finalizeRuns closes runs whose turn ended: done, failed (with the turn's error), or skipped
// when the agent answered the preflight with `[skip] <reason>`. Quota/429 failures on enabled
// automations schedule an automatic retry after the provider's reset time instead of giving up.
func (s *Service) finalizeRuns(ctx context.Context) {
	rows, err := s.db.FinalizeFinishedAutomationRuns(ctx, SkipMarker)
	if err != nil {
		s.logf("automations: finalize runs: %v", err)
		return
	}
	for _, r := range rows {
		a, err := s.db.GetAutomationAnyWorkspace(ctx, r.AutomationID)
		if err != nil {
			continue
		}
		retrying := false
		if r.Status == string(protocol.AutomationRunFailed) && r.TurnStatus == "failed" {
			retrying = s.maybeScheduleQuotaRetry(ctx, a.ID, &r.AutomationRunRow, r.TurnErrorCode)
		}
		s.broadcastRun(ctx, a, r.ID)
		if r.Status == string(protocol.AutomationRunFailed) && !retrying {
			s.notifyFailure(ctx, a, r.AutomationRunRow)
		}
	}
}

// maybeScheduleQuotaRetry schedules an automatic retry after the quota reset time when a run
// failed due to quota/429 and has retry budget left. It always reloads the automation from DB
// and lets ScheduleAutomationRunRetry lock & verify enabled/approval/updated_at + coalesce
// duplicates atomically inside Postgres. Returns true when a retry was scheduled.
func (s *Service) maybeScheduleQuotaRetry(ctx context.Context, automationID string, run *db.AutomationRunRow, errorCode string) bool {
	if run.TriggerKind == "test" || run.RetryCount >= MaxQuotaRetries {
		return false
	}
	if !IsQuotaOrRateLimitError(errorCode, run.Reason) {
		return false
	}
	a, err := s.db.GetAutomationAnyWorkspace(ctx, automationID)
	if err != nil || !a.Enabled || (a.Approval != "" && a.Approval != string(protocol.AutomationApprovalApproved)) {
		return false
	}
	now := s.now().UTC()
	retryAt, _ := ComputeQuotaRetryAt(run.Reason, run.RetryCount, now)
	// Skip a duplicate retry if a regular scheduled fire is already about to happen at the same time
	// AND will not be blocked by max_runs_per_day.
	capBlocksNext := false
	if a.MaxRunsPerDay > 0 {
		if n, err := s.db.CountAutomationRunsSince(ctx, a.ID, startOfDay(retryAt, dayZone(a))); err == nil && n >= a.MaxRunsPerDay {
			capBlocksNext = true
		}
	}
	if !capBlocksNext {
		for _, t := range a.Triggers {
			if t.NextFireAt != nil {
				diff := t.NextFireAt.Sub(retryAt)
				if diff >= -2*time.Minute && diff <= 2*time.Minute {
					return false
				}
			}
		}
	}
	scheduled, effectiveRetryAt, updatedReason, err := s.db.ScheduleAutomationRunRetry(ctx, a.ID, run.ID, retryAt, now, run.Reason)
	if err != nil {
		s.logf("automations: schedule quota retry for run %s: %v", run.ID, err)
		return false
	}
	if !scheduled {
		return false
	}
	run.RetryAt = &effectiveRetryAt
	run.Reason = updatedReason
	if effectiveRetryAt.Sub(now) < s.tick {
		s.Kick()
	}
	return true
}

// resumeQueuedRetries delivers any durable replacement retry runs left in `queued` state with
// turn_id IS NULL after a process crash or restart.
func (s *Service) resumeQueuedRetries(ctx context.Context) {
	queued, err := s.db.ListQueuedAutomationRetries(ctx, 50)
	if err != nil {
		s.logf("automations: list queued retries: %v", err)
		return
	}
	for _, r := range queued {
		a, err := s.db.GetAutomationAnyWorkspace(ctx, r.AutomationID)
		if err != nil || !a.Enabled || (a.Approval != "" && a.Approval != string(protocol.AutomationApprovalApproved)) || a.UpdatedAt.After(r.CreatedAt) {
			_ = s.db.UpdateAutomationRun(ctx, r.ID, string(protocol.AutomationRunSkipped), "Automation disabled", "", "")
			continue
		}
		if suppressed, err := s.db.HasActiveOrSucceededAutomationRunSince(ctx, a.ID, r.CreatedAt, r.ID); err == nil && suppressed {
			_ = s.db.UpdateAutomationRun(ctx, r.ID, string(protocol.AutomationRunSkipped), "Superseded by a newer run", "", "")
			continue
		}
		if _, err := s.deliverRun(ctx, a, r, LaunchInput{
			TriggerID:    r.TriggerID,
			TriggerKind:  "retry",
			ScheduledFor: r.ScheduledFor,
			Folded:       r.Folded,
			RetryCount:   r.RetryCount,
		}); err != nil {
			s.logf("automations: resume retry %s (attempt %d): %v", a.ID, r.RetryCount, err)
		}
	}
}

func (s *Service) fireRetry(ctx context.Context, prev db.AutomationRunRow, now time.Time) {
	a, err := s.db.GetAutomationAnyWorkspace(ctx, prev.AutomationID)
	if err != nil || !a.Enabled || (a.Approval != "" && a.Approval != string(protocol.AutomationApprovalApproved)) {
		return
	}
	dayStart := startOfDay(now, dayZone(a))
	res, err := s.db.ClaimAndEnqueueAutomationRetry(ctx, a.ID, prev.ID, now, dayStart, SkipReasonCap(a.MaxRunsPerDay))
	if err != nil {
		s.logf("automations: claim retry %s: %v", a.ID, err)
		return
	}
	if res.SkippedRun != nil {
		s.broadcastRun(ctx, a, res.SkippedRun.ID)
		return
	}
	if res.Run == nil {
		return
	}
	if _, err := s.deliverRun(ctx, a, *res.Run, LaunchInput{
		TriggerID:    res.Run.TriggerID,
		TriggerKind:  "retry",
		ScheduledFor: res.Run.ScheduledFor,
		Folded:       res.Run.Folded,
		RetryCount:   res.Run.RetryCount,
	}); err != nil {
		s.logf("automations: retry %s (attempt %d): %v", a.ID, res.Run.RetryCount, err)
	}
}

// notifyFailure tells the automation's captain a run failed (notify-on-failure), unless the run
// failed in the captain's own thread, which already shows it.
func (s *Service) notifyFailure(ctx context.Context, a db.AutomationRecord, run db.AutomationRunRow) {
	if !a.NotifyOnFailure || a.CaptainID == "" || run.ThreadID == a.CaptainID || s.hooks.Send == nil {
		return
	}
	msg := fmt.Sprintf("[automation failed] %s\n%s", a.Name, firstNonEmpty(run.Reason, "The run failed."))
	if run.ThreadID != "" {
		msg += "\nRun thread: " + run.ThreadID
	}
	_, _ = s.hooks.Send(ctx, a.CaptainID, turn.StartTurnInput{
		Message:  msg,
		UserID:   a.RunAsUserID,
		AutoWake: true,
		Source: &protocol.MessageSource{
			Kind:           protocol.MessageSourceAutomation,
			AutomationID:   a.ID,
			AutomationName: a.Name,
			RunID:          run.ID,
			TriggerKind:    "failure",
			Title:          a.Name,
		},
	})
}

func (s *Service) broadcastRun(ctx context.Context, a db.AutomationRecord, runID string) {
	if s.hooks.Broadcast == nil {
		return
	}
	r, err := s.db.GetAutomationRun(ctx, runID)
	if err != nil {
		return
	}
	run := RunToProtocol(r)
	s.hooks.Broadcast(protocol.WorkspaceEvent{
		WorkspaceID:   a.WorkspaceID,
		Type:          "automation.run",
		AutomationID:  a.ID,
		AutomationRun: &run,
	})
}

func (s *Service) broadcastAutomation(ctx context.Context, workspaceID, id string) {
	if s.hooks.Broadcast == nil {
		return
	}
	s.hooks.Broadcast(protocol.WorkspaceEvent{WorkspaceID: workspaceID, Type: "automation.updated", AutomationID: id})
}

/* -------------------------------------------------------------------------- */
/* Wake-ups                                                                   */
/* -------------------------------------------------------------------------- */

// WakeupInput is a future message to a thread.
type WakeupInput struct {
	WorkspaceID string
	ThreadID    string
	FireAt      time.Time
	Message     string
	// Source: timer (default) | automation | outcome.
	Source       protocol.ThreadWakeupSource
	AutomationID string
	OutcomeID    string
	Metric       string
	// CreatedBy is the person the wake runs as; CreatedByThreadID the agent thread that set it.
	CreatedBy         string
	CreatedByThreadID string
}

// ValidateWakeTime checks a timer's fire time: at least a minute and at most 7 days out.
func ValidateWakeTime(fireAt, now time.Time) error {
	d := fireAt.Sub(now)
	if d < MinWakeAhead-time.Second {
		return errors.New("a wake-up must be at least 1 minute from now")
	}
	if d > MaxWakeAhead+time.Minute {
		return errors.New("a wake-up can be at most 7 days from now")
	}
	return nil
}

// ScheduleWakeup stores a pending wake-up (timers from `ton wake`, one-off outcome checks).
func (s *Service) ScheduleWakeup(ctx context.Context, in WakeupInput) (protocol.ThreadWakeup, error) {
	if strings.TrimSpace(in.ThreadID) == "" {
		return protocol.ThreadWakeup{}, errors.New("a wake-up needs a thread")
	}
	if in.Source == "" {
		in.Source = protocol.WakeupSourceTimer
	}
	if strings.TrimSpace(in.Message) == "" {
		return protocol.ThreadWakeup{}, errors.New("a wake-up needs a message")
	}
	if len(in.Message) > 4000 {
		return protocol.ThreadWakeup{}, errors.New("the wake-up message is too long (4000 characters at most)")
	}
	if in.Source == protocol.WakeupSourceTimer {
		if err := ValidateWakeTime(in.FireAt, s.now()); err != nil {
			return protocol.ThreadWakeup{}, err
		}
	}
	if n, err := s.db.CountPendingWakeups(ctx, in.ThreadID); err == nil && n >= MaxPendingWakeupsPerThread {
		return protocol.ThreadWakeup{}, fmt.Errorf("this thread already has %d wake-ups waiting; cancel one first", n)
	}
	row, err := s.db.CreateWakeup(ctx, db.WakeupRow{
		ThreadWakeup: protocol.ThreadWakeup{
			ThreadID:          in.ThreadID,
			Message:           strings.TrimSpace(in.Message),
			Source:            in.Source,
			AutomationID:      in.AutomationID,
			OutcomeID:         in.OutcomeID,
			Metric:            in.Metric,
			CreatedByUserID:   in.CreatedBy,
			CreatedByThreadID: in.CreatedByThreadID,
		},
		WorkspaceID: in.WorkspaceID,
	}, in.FireAt)
	if err != nil {
		return protocol.ThreadWakeup{}, err
	}
	s.wakeupChanged(ctx, row)
	if in.FireAt.Sub(s.now()) < s.tick {
		s.Kick()
	}
	return row.ThreadWakeup, nil
}

// CancelWakeup cancels one pending wake-up.
func (s *Service) CancelWakeup(ctx context.Context, w db.WakeupRow) (bool, error) {
	ok, err := s.db.CancelWakeup(ctx, w.ID)
	if err != nil || !ok {
		return ok, err
	}
	if fresh, err := s.db.GetWakeup(ctx, w.ID); err == nil {
		s.wakeupChanged(ctx, fresh)
	}
	return true, nil
}

// CancelThreadWakeups stops every pending wake-up of a thread.
func (s *Service) CancelThreadWakeups(ctx context.Context, workspaceID, threadID string) (int, error) {
	ids, err := s.db.CancelThreadWakeups(ctx, threadID)
	if err != nil {
		return 0, err
	}
	if len(ids) > 0 {
		if s.hooks.ThreadUpdated != nil {
			s.hooks.ThreadUpdated(ctx, threadID)
		}
		if s.hooks.Broadcast != nil {
			s.hooks.Broadcast(protocol.WorkspaceEvent{WorkspaceID: workspaceID, Type: "wakeup.changed", ThreadID: threadID})
		}
	}
	return len(ids), nil
}

func (s *Service) wakeupChanged(ctx context.Context, w db.WakeupRow) {
	if s.hooks.ThreadUpdated != nil {
		s.hooks.ThreadUpdated(ctx, w.ThreadID)
	}
	if s.hooks.Broadcast != nil {
		cp := w.ThreadWakeup
		s.hooks.Broadcast(protocol.WorkspaceEvent{WorkspaceID: w.WorkspaceID, Type: "wakeup.changed", ThreadID: w.ThreadID, Wakeup: &cp})
	}
}

// FormatWakeupMessage is the prompt a wake-up delivers.
func FormatWakeupMessage(w db.WakeupRow, now time.Time) string {
	var head string
	switch w.Source {
	case protocol.WakeupSourceOutcome:
		head = "[outcome check] " + firstNonEmpty(w.Metric, "scheduled check")
	case protocol.WakeupSourceAutomation:
		head = "[automation wake-up]"
	default:
		head = "[wake-up] Reminder you set"
		if created, err := time.Parse(time.RFC3339Nano, w.CreatedAt); err == nil {
			head += " " + agoLabel(now.Sub(created)) + " ago"
		}
	}
	return head + "\n" + strings.TrimSpace(w.Message)
}

func (s *Service) deliverWakeup(ctx context.Context, w db.WakeupRow) {
	defer s.wakeupChanged(ctx, w)
	th, err := s.db.GetThread(ctx, w.ThreadID)
	if err != nil {
		_ = s.db.SetWakeupResult(ctx, w.ID, "", "The thread is gone")
		return
	}
	if th.Archived {
		_ = s.db.SetWakeupResult(ctx, w.ID, "", "The thread is archived")
		return
	}
	if s.hooks.CheckWakeup != nil {
		if err := s.hooks.CheckWakeup(ctx, w, th); err != nil {
			_ = s.db.SetWakeupResult(ctx, w.ID, "", err.Error())
			return
		}
	}
	if s.hooks.Send == nil {
		_ = s.db.SetWakeupResult(ctx, w.ID, "", "the runner is not available")
		return
	}
	kind := protocol.MessageSourceTimer
	switch w.Source {
	case protocol.WakeupSourceOutcome:
		kind = protocol.MessageSourceOutcome
	case protocol.WakeupSourceAutomation:
		kind = protocol.MessageSourceAutomation
	}
	src := &protocol.MessageSource{
		Kind:         kind,
		WakeupID:     w.ID,
		SetAt:        w.CreatedAt,
		ScheduledFor: w.FireAt,
		AutomationID: w.AutomationID,
		OutcomeID:    w.OutcomeID,
		Metric:       w.Metric,
	}
	res, err := s.hooks.Send(ctx, th.ID, turn.StartTurnInput{
		Message:  FormatWakeupMessage(w, s.now()),
		UserID:   w.CreatedByUserID,
		AutoWake: true,
		Source:   src,
	})
	if err != nil {
		_ = s.db.SetWakeupResult(ctx, w.ID, "", SendFailureReason(err))
		return
	}
	turnID := ""
	if res.Turn != nil {
		turnID = res.Turn.ID
	} else if res.Steer != nil {
		turnID = res.Steer.TurnID
	}
	_ = s.db.SetWakeupResult(ctx, w.ID, turnID, "")
}

/* -------------------------------------------------------------------------- */
/* Outcome checks (TON-169)                                                   */
/* -------------------------------------------------------------------------- */

// OutcomeCheck is the scheduled check of an outcome: an automation on the outcome's captain.
type OutcomeCheck struct {
	WorkspaceID string
	CaptainID   string
	OutcomeID   string
	Metric      string
	Cron        string
	TZ          string
	Prompt      string
	RunAsUserID string
}

// EnsureOutcomeCheck creates or updates the check automation of an outcome (one per outcome)
// and returns its id. It runs in the captain's own thread, as RunAsUserID.
func (s *Service) EnsureOutcomeCheck(ctx context.Context, in OutcomeCheck) (string, error) {
	if strings.TrimSpace(in.OutcomeID) == "" || strings.TrimSpace(in.CaptainID) == "" {
		return "", errors.New("an outcome check needs an outcome and a captain")
	}
	sched, err := ParseSchedule(in.Cron, in.TZ)
	if err != nil {
		return "", err
	}
	now := s.now()
	next := sched.Next(now)
	trig := []db.AutomationTriggerRow{{Kind: string(protocol.AutomationTriggerSchedule), Cron: sched.Expr, Timezone: tzName(in.TZ), NextFireAt: &next}}
	name := "Outcome check · " + firstNonEmpty(in.Metric, "metric")
	if existing, err := s.db.GetAutomationByOutcome(ctx, in.OutcomeID); err == nil {
		row := existing.AutomationRow
		row.Name, row.Instructions, row.CaptainID, row.OutcomeMetric = name, in.Prompt, in.CaptainID, in.Metric
		if in.RunAsUserID != "" {
			row.RunAsUserID = in.RunAsUserID
		}
		if _, err := s.db.UpdateAutomation(ctx, row, trig); err != nil {
			return "", err
		}
		s.broadcastAutomation(ctx, row.WorkspaceID, row.ID)
		return row.ID, nil
	}
	rec, _, err := s.db.CreateAutomation(ctx, db.AutomationRow{
		WorkspaceID:     in.WorkspaceID,
		Name:            name,
		Instructions:    in.Prompt,
		TargetKind:      string(protocol.AutomationTargetCaptain),
		CaptainID:       in.CaptainID,
		ThreadMode:      string(protocol.AutomationThreadSingle),
		RunAsUserID:     in.RunAsUserID,
		CreatedByUserID: in.RunAsUserID,
		Enabled:         true,
		OutcomeID:       in.OutcomeID,
		OutcomeMetric:   in.Metric,
	}, trig)
	if err != nil {
		return "", err
	}
	s.broadcastAutomation(ctx, rec.WorkspaceID, rec.ID)
	return rec.ID, nil
}

// RemoveOutcomeCheck deletes an outcome's check automation.
func (s *Service) RemoveOutcomeCheck(ctx context.Context, automationID string) error {
	a, err := s.db.GetAutomationAnyWorkspace(ctx, automationID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return err
	}
	if err := s.db.DeleteAutomation(ctx, a.WorkspaceID, a.ID); err != nil {
		return err
	}
	if s.hooks.Broadcast != nil {
		s.hooks.Broadcast(protocol.WorkspaceEvent{WorkspaceID: a.WorkspaceID, Type: "automation.deleted", AutomationID: a.ID})
	}
	return nil
}

// SetEnabled turns an automation on or off. Turning it on restarts its schedules from now, so
// the time it was off is not folded into a catch-up run.
func (s *Service) SetEnabled(ctx context.Context, automationID string, on bool) error {
	a, err := s.db.GetAutomationAnyWorkspace(ctx, automationID)
	if err != nil {
		return err
	}
	row := a.AutomationRow
	if row.Enabled == on && (on || row.DisabledReason == "") {
		return nil
	}
	row.Enabled = on
	row.DisabledReason = ""
	var trig []db.AutomationTriggerRow
	if on {
		trig = RescheduleFrom(a.Triggers, s.now())
	}
	if _, err := s.db.UpdateAutomation(ctx, row, trig); err != nil {
		return err
	}
	if !on {
		_ = s.db.ClearAutomationRetries(ctx, a.ID)
	}
	s.broadcastAutomation(ctx, a.WorkspaceID, a.ID)
	return nil
}

// RescheduleFrom returns triggers with their cursor recomputed from now.
func RescheduleFrom(triggers []db.AutomationTriggerRow, now time.Time) []db.AutomationTriggerRow {
	out := make([]db.AutomationTriggerRow, len(triggers))
	for i, t := range triggers {
		t.NextFireAt = NextFire(t, now)
		out[i] = t
	}
	return out
}

/* -------------------------------------------------------------------------- */
/* Helpers                                                                    */
/* -------------------------------------------------------------------------- */

// dayZone is the zone max_runs_per_day counts days in: the first schedule trigger's zone.
func dayZone(a db.AutomationRecord) *time.Location {
	for _, t := range a.Triggers {
		if t.Kind == string(protocol.AutomationTriggerSchedule) {
			if loc, err := LoadLocation(t.Timezone); err == nil {
				return loc
			}
		}
	}
	return time.UTC
}

func startOfDay(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
}

func tzName(tz string) string {
	if strings.TrimSpace(tz) == "" {
		return "UTC"
	}
	return strings.TrimSpace(tz)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func agoLabel(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		h := int(d / time.Hour)
		m := int((d % time.Hour) / time.Minute)
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, m)
	default:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
}
