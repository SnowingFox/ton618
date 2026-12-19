package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Review fixes for PR #132 (TON-168): approval re-arming, event scoping, run-thread placement
// and crew limits, list hiding, and run threads outliving their automation.

type eventLog struct {
	mu  sync.Mutex
	evs []protocol.WorkspaceEvent
}

func (l *eventLog) add(ev protocol.WorkspaceEvent) {
	l.mu.Lock()
	l.evs = append(l.evs, ev)
	l.mu.Unlock()
}

func (l *eventLog) all() []protocol.WorkspaceEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]protocol.WorkspaceEvent(nil), l.evs...)
}

func recordingFixture(t *testing.T) (*sharingFixture, *eventLog, *automations.Service, *[]string) {
	t.Helper()
	f := newSharingFixture(t)
	log := &eventLog{}
	f.srv.automationEventSink = log.add
	var mu sync.Mutex
	sentTo := []string{}
	hooks := f.srv.AutomationHooks()
	hooks.Send = func(_ context.Context, threadID string, _ turn.StartTurnInput) (turn.SendResult, error) {
		mu.Lock()
		sentTo = append(sentTo, threadID)
		mu.Unlock()
		return turn.SendResult{Turn: &protocol.TurnRecord{ID: "turn-" + randomHex(4), ThreadID: threadID}}, nil
	}
	svc := automations.NewService(f.store, hooks, automations.Options{Logf: func(string, ...any) {}})
	f.srv.SetAutomations(svc)
	return f, log, svc, &sentTo
}

// #1: a captain turn that changes an approved draft sends it back to pending and off.
func TestTurnEditOfApprovedDraftNeedsApprovalAgain(t *testing.T) {
	f, _, _, _ := recordingFixture(t)
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, captain.ID, "tu-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var draft protocol.Automation
	rec := f.do(capTok, "", "POST", "/api/automations", automationInput(""))
	_ = json.Unmarshal(rec.Body.Bytes(), &draft)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations/"+draft.ID+"/approve", nil); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}

	// The agent rewrites the instructions and tightens the schedule.
	rec = f.do(capTok, "", "PATCH", "/api/automations/"+draft.ID, map[string]any{
		"instructions": "Something else entirely",
		"triggers":     []map[string]any{{"kind": "schedule", "cron": "*/5 * * * *", "timezone": "UTC"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("turn edit: %d %s", rec.Code, rec.Body)
	}
	var after protocol.Automation
	_ = json.Unmarshal(rec.Body.Bytes(), &after)
	if after.Approval != "pending" || after.Enabled || after.NextRunAt != "" {
		t.Fatalf("approved draft stayed armed after an agent edit: approval=%q enabled=%v next=%q", after.Approval, after.Enabled, after.NextRunAt)
	}
	// It can't run until a person approves again.
	if rec := f.do(capTok, "", "POST", "/api/automations/"+draft.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("run after edit: %d", rec.Code)
	}
	// A rename alone keeps it approved.
	_ = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations/"+draft.ID+"/approve", nil)
	rec = f.do(capTok, "", "PATCH", "/api/automations/"+draft.ID, map[string]any{"name": "Renamed"})
	_ = json.Unmarshal(rec.Body.Bytes(), &after)
	if after.Approval != "approved" || !after.Enabled {
		t.Fatalf("rename reset approval: %+v", after)
	}
	// People editing their own automation keep it as it was.
	rec = f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/automations/"+draft.ID, map[string]any{"instructions": "Owner edit"})
	_ = json.Unmarshal(rec.Body.Bytes(), &after)
	if after.Approval != "approved" || !after.Enabled {
		t.Fatalf("owner edit reset approval: %+v", after)
	}
}

// #2: automation and wake-up events carry ids only and reach only those who may see the target.
func TestAutomationEventsAreScopedAndBare(t *testing.T) {
	f, log, svc, _ := recordingFixture(t)
	private := f.thread("private", true)
	public := f.thread("workspace", true)

	rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", automationInput(private.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if _, err := svc.ScheduleWakeup(f.ctx, automations.WakeupInput{WorkspaceID: f.teamWS.ID, ThreadID: private.ID, FireAt: time.Now().Add(time.Hour), Message: "secret plan", CreatedBy: f.creator.ID}); err != nil {
		t.Fatal(err)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", automationInput(public.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create public: %d", rec.Code)
	}

	var privateEvents, publicEvents int
	for _, ev := range log.all() {
		if !strings.HasPrefix(ev.Type, "automation.") && ev.Type != "wakeup.changed" {
			continue
		}
		if ev.Automation != nil || ev.AutomationRun != nil || ev.Wakeup != nil {
			t.Fatalf("%s carries a payload: %+v", ev.Type, ev)
		}
		raw, _ := json.Marshal(ev)
		if strings.Contains(string(raw), "secret plan") || strings.Contains(string(raw), "Sweep open PRs") {
			t.Fatalf("%s leaks content: %s", ev.Type, raw)
		}
		aud := append([]string{ev.OnlyUserID}, ev.OnlyUserIDs...)
		switch {
		case ev.ThreadID == private.ID || containsAny(aud, f.creator.ID) && len(ev.OnlyUserIDs) > 0:
			privateEvents++
			for _, uid := range aud {
				if uid == f.viewer.ID || uid == f.admin.ID || uid == f.outsider.ID {
					t.Fatalf("private event reaches %s: %+v", uid, ev)
				}
			}
			if len(ev.OnlyUserIDs) == 0 && ev.OnlyUserID == "" {
				t.Fatalf("private event goes workspace-wide: %+v", ev)
			}
		default:
			publicEvents++
		}
	}
	if privateEvents < 2 || publicEvents < 1 {
		t.Fatalf("events: private=%d public=%d (%+v)", privateEvents, publicEvents, log.all())
	}
}

func containsAny(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// #6/#7/#8/#10: run threads are placed like POST /api/threads.
func TestAutomationRunThreadPlacement(t *testing.T) {
	f, _, svc, sentTo := recordingFixture(t)
	ctx := f.ctx

	// A project on the team's target, with its folder.
	proj, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, Name: "Repo " + randomHex(3), Cwd: "/srv/repo"})
	if err != nil {
		t.Fatal(err)
	}
	// Workspace default visibility = private (allowed).
	if _, err := f.store.Pool().Exec(ctx, `UPDATE workspaces SET default_thread_visibility='private', allow_private_threads=TRUE WHERE id=$1`, f.teamWS.ID); err != nil {
		t.Fatal(err)
	}

	// Captain with a home folder as cwd and a project: crew run in the project, not the home.
	captain, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "Cap", Harness: protocol.HarnessClaudeCode, IsCaptain: true, ProjectID: proj.ID, Cwd: "/home/bot/.galaxia/bots/cap",
		BotConfig: &protocol.BotConfig{MaxConcurrentCrew: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	newRun := func(row db.AutomationRow) db.AutomationRecord {
		row.WorkspaceID, row.Name, row.Instructions, row.RunAsUserID, row.Enabled = f.teamWS.ID, "Run "+randomHex(3), "x", f.creator.ID, true
		rec, _, err := f.store.CreateAutomation(ctx, row, []db.AutomationTriggerRow{{Kind: "manual"}})
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}

	capAuto := newRun(db.AutomationRow{TargetKind: "captain", CaptainID: captain.ID, ThreadMode: "new"})
	run, err := svc.Launch(ctx, capAuto, automations.LaunchInput{TriggerKind: "manual"})
	if err != nil || run.Status != "running" {
		t.Fatalf("captain run: %+v %v", run, err)
	}
	crew, _ := f.store.GetThread(ctx, run.ThreadID)
	if crew.Cwd != "/srv/repo" || crew.CaptainID != captain.ID || crew.Visibility != "workspace" || crew.AutomationID != capAuto.ID {
		t.Fatalf("crew run thread = cwd %q captain %q vis %q automation %q", crew.Cwd, crew.CaptainID, crew.Visibility, crew.AutomationID)
	}

	// #10: the captain allows one running crew; the next run is skipped with the reason.
	_ = f.store.UpdateThreadStatus(ctx, crew.ID, protocol.ThreadStatusRunning)
	run2, err := svc.Launch(ctx, capAuto, automations.LaunchInput{TriggerKind: "manual"})
	if err != nil || run2.Status != "skipped" || !strings.Contains(run2.Reason, "running crew") {
		t.Fatalf("over the crew limit: %+v %v", run2, err)
	}
	if len(*sentTo) != 1 {
		t.Fatalf("delivered %d times, want 1", len(*sentTo))
	}

	// #7: a project run follows the workspace default (private here).
	projAuto := newRun(db.AutomationRow{TargetKind: "project", ProjectID: proj.ID, ThreadMode: "new"})
	run3, err := svc.Launch(ctx, projAuto, automations.LaunchInput{TriggerKind: "manual"})
	if err != nil || run3.Status != "running" {
		t.Fatalf("project run: %+v %v", run3, err)
	}
	pt, _ := f.store.GetThread(ctx, run3.ThreadID)
	if pt.Visibility != "private" || pt.Cwd != "/srv/repo" || pt.TargetID != "tgt-"+f.teamWS.ID {
		t.Fatalf("project run thread = vis %q cwd %q target %q", pt.Visibility, pt.Cwd, pt.TargetID)
	}

	// #6: a cloud project (no device) never falls back to this server's machine.
	cloud, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Cloud " + randomHex(3), RepoURL: "https://github.com/acme/cloud"})
	if err != nil {
		t.Skipf("cloud projects need a nullable target on this schema: %v", err)
	}
	cloudAuto := newRun(db.AutomationRow{TargetKind: "project", ProjectID: cloud.ID, ThreadMode: "new"})
	run4, err := svc.Launch(ctx, cloudAuto, automations.LaunchInput{TriggerKind: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if run4.Status != "failed" || !strings.Contains(run4.Reason, "cloud machines") {
		t.Fatalf("cloud project without machines: %+v", run4)
	}
	if run4.ThreadID != "" {
		th, _ := f.store.GetThread(ctx, run4.ThreadID)
		if th.TargetID == db.DefaultLocalTargetID {
			t.Fatal("cloud project ran on the local target")
		}
	}
}

// #4/#5: run threads are hidden from the lists people browse only, and stay hidden after their
// automation is deleted; internal callers (crew lists) still see them.
func TestAutomationRunThreadsHiddenOnlyInBrowsingLists(t *testing.T) {
	f, _, svc, _ := recordingFixture(t)
	ctx := f.ctx
	captain := f.thread("workspace", true)
	row := db.AutomationRow{WorkspaceID: f.teamWS.ID, Name: "Hidden " + randomHex(3), Instructions: "x", TargetKind: "captain", CaptainID: captain.ID, ThreadMode: "new", RunAsUserID: f.creator.ID, Enabled: true}
	a, _, err := f.store.CreateAutomation(ctx, row, []db.AutomationTriggerRow{{Kind: "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "manual"})
	if err != nil || run.ThreadID == "" {
		t.Fatalf("run: %+v %v", run, err)
	}
	list := func(query string) []protocol.Thread {
		var out []protocol.Thread
		_ = json.Unmarshal(f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads?archived=false&limit=200"+query, nil).Body.Bytes(), &out)
		return out
	}
	has := func(ts []protocol.Thread) bool {
		for _, th := range ts {
			if th.ID == run.ThreadID {
				return true
			}
		}
		return false
	}
	if has(list("")) || !has(list("&automations=shown")) || !has(list("&automationId="+a.ID)) {
		t.Fatal("run thread visibility in /api/threads is wrong")
	}
	// Internal callers see every thread (crew of the captain).
	internal, err := f.store.ListThreads(ctx, db.ThreadFilter{WorkspaceID: f.teamWS.ID, CaptainID: captain.ID, AllVisibility: true})
	if err != nil || !has(internal) {
		t.Fatalf("internal ListThreads lost the run thread: %v", err)
	}
	// Deleting the automation keeps the run thread hidden.
	if rec := f.do(f.creatorTok, f.teamWS.ID, "DELETE", "/api/automations/"+a.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if has(list("")) {
		t.Fatal("run thread surfaced in the default list after its automation was deleted")
	}
	if !has(list("&automations=only")) {
		t.Fatal("run thread missing from automations=only after delete")
	}
}
