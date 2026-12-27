package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// withoutCode is a cloud thread of ada's that was started without the code of acme/api. Bob and Dan may write in it.
func withoutCode(t *testing.T) (*gitPeople, protocol.Thread) {
	t.Helper()
	f := newGitPeople(t)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.ws, ProjectID: f.project(gitHubPrivate), TargetID: cloud.ID, RunOn: "cloud", CreatedByUserID: f.ada,
		Title: "Work", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Visibility: "workspace", EditorUserIDs: []string{f.bob, f.dan}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpsertCloudThreadSync(f.ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: f.ws, ProjectID: th.ProjectID, Mode: "empty"}); err != nil {
		t.Fatal(err)
	}
	st := protocol.ThreadCheckoutStatus{Phase: protocol.CheckoutPhaseReady, Repo: "acme/api", Sandbox: &protocol.CheckoutSandboxInfo{SandboxID: "sb", NoCode: true, NoCodeReason: "started without", GetCode: true}}
	if err := f.store.SetThreadCheckoutStatus(f.ctx, th.ID, &st); err != nil {
		t.Fatal(err)
	}
	return f, th
}

// Whoever may write in the thread and has access to the repository gets its code. Nobody else does, and no agent.
func TestWhoGetsTheCodeOfAThread(t *testing.T) {
	f, th := withoutCode(t)
	get := func(token string) *httptest.ResponseRecorder {
		return f.call("POST", "/api/threads/"+th.ID+"/checkout/code", token, "")
	}
	wanted := func() bool {
		row, err := f.store.GetCloudThreadSync(f.ctx, th.ID)
		if err != nil || row.Mode != "empty" {
			t.Fatalf("%q %v", row.Mode, err)
		}
		return row.CodeWanted
	}
	named := f.callWith("POST", "/api/threads/"+th.ID+"/checkout/code", map[string]string{"Authorization": "Bearer " + f.session(f.ada), ActingThreadHeader: th.ID}, "")
	if named.Code != http.StatusForbidden || wanted() {
		t.Errorf("an agent with ada's sign-in: %d %s", named.Code, named.Body)
	}
	for name, c := range map[string]struct {
		token string
		code  int
		says  string
	}{
		"dan never connected GitHub":   {f.session(f.dan), http.StatusConflict, "Connect GitHub to use acme/api"},
		"eve may only read the thread": {f.session(f.eve), http.StatusForbidden, "read_only"},
		"an agent":                     {f.liveTurn(th.ProjectID, f.ada, f.ada, nil).token, http.StatusForbidden, ""},
	} {
		if rec := get(c.token); rec.Code != c.code || !strings.Contains(rec.Body.String(), c.says) || wanted() {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := get(f.session(f.bob)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"codeWanted":true`) || !wanted() {
		t.Errorf("bob: %d %s", rec.Code, rec.Body)
	}
	if got, err := f.store.GetThread(f.ctx, th.ID); err != nil || !got.CheckoutStatus.Sandbox.CodeWanted {
		t.Errorf("the thread doesn't show it: %+v (%v)", got.CheckoutStatus, err)
	}
	if err := f.store.ThreadCodeArrived(f.ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	if rec := get(f.session(f.ada)); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no_code_to_get") {
		t.Errorf("it has its code: %d %s", rec.Code, rec.Body)
	}
}

// In a workstream another member's message can be refused because of who they are. The owner decides that it starts without the
// code. The message stays that member's: only they send it again.
func TestTheOwnerOfAWorkstreamStartsItWithoutTheCode(t *testing.T) {
	f, th := withoutCode(t)
	mustExecAPI(t, f.store, `DELETE FROM cloud_thread_sync WHERE thread_id = $1`, th.ID)
	mustExecAPI(t, f.store, `UPDATE threads SET is_captain = TRUE, captain_kind = 'workstream' WHERE id = $1`, th.ID)
	mustExecAPI(t, f.store, `INSERT INTO turns (id, thread_id, turn_index, user_id, user_message, status, error_code) VALUES ($1, $2, 1, $3, 'hello', 'failed', 'checkout_failed')`, "tu-"+th.ID, th.ID, f.dan)
	st := protocol.ThreadCheckoutStatus{Phase: protocol.CheckoutPhaseError, Error: "Dan has to connect GitHub", Fix: protocol.CheckoutFixConnectGitHub, FixUserID: f.dan, Without: protocol.CheckoutWithoutCode, WithoutUserID: f.ada}
	if err := f.store.SetThreadCheckoutStatus(f.ctx, th.ID, &st); err != nil {
		t.Fatal(err)
	}
	start := func(person string) *httptest.ResponseRecorder {
		return f.call("POST", "/api/threads/"+th.ID+"/checkout/retry", f.session(person), `{"without":"code"}`)
	}
	for _, person := range []string{f.dan, f.bob} {
		if rec := start(person); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "owner_only") {
			t.Errorf("%s decided: %d %s", person, rec.Code, rec.Body)
		}
	}
	named := f.callWith("POST", "/api/threads/"+th.ID+"/checkout/retry", map[string]string{"Authorization": "Bearer " + f.session(f.ada), ActingThreadHeader: th.ID}, `{"without":"code"}`)
	if named.Code != http.StatusForbidden {
		t.Errorf("an agent with the owner's sign-in decided: %d %s", named.Code, named.Body)
	}
	if rec := start(f.ada); rec.Code != http.StatusAccepted {
		t.Errorf("the owner: %d %s", rec.Code, rec.Body)
	}
	row, err := f.store.GetCloudThreadSync(f.ctx, th.ID)
	got, gerr := f.store.GetThread(f.ctx, th.ID)
	if err != nil || gerr != nil || row.Mode != "empty" || got.CheckoutStatus.Without != "" || got.CheckoutStatus.Fix != protocol.CheckoutFixRetry {
		t.Errorf("mode %q, the thread shows %+v (%v %v)", row.Mode, got.CheckoutStatus, err, gerr)
	}
}

// A Git host says itself with which refusals nobody starts without the code.
func TestAHostCanWantThatNobodyStartsWithoutItsCode(t *testing.T) {
	a := gitAccess{State: gitAccessNotConnected}
	if a.NeedsCode() {
		t.Error("a host that says nothing wants it")
	}
	a.About.CodeRequired = func(a gitAccess) bool { return a.State == gitAccessNotConnected }
	if !a.NeedsCode() {
		t.Error("the host's word doesn't count")
	}
	if a.State = gitAccessNone; a.NeedsCode() {
		t.Error("it counts for every refusal")
	}
}
