package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// reportReaders are the callers of a sandbox report, and which of the creator's two threads it may name to them: the
// shared one and the private one, both open to the editor.
func (f *sharingFixture) reportReaders(shared, private protocol.Thread) []struct {
	name, token, ws string
	person          bool
	names           []protocol.Thread
} {
	f.t.Helper()
	key := func(kind string) string {
		k, err := f.authn.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
			auth.CreateAPIKeyInput{Name: kind, Kind: kind, Scopes: []auth.Scope{auth.ScopeRead}})
		if err != nil {
			f.t.Fatal(err)
		}
		return k.Secret
	}
	agent, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, private.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		f.t.Fatal(err)
	}
	both := []protocol.Thread{shared, private}
	return []struct {
		name, token, ws string
		person          bool
		names           []protocol.Thread
	}{
		{"creator", f.creatorTok, f.teamWS.ID, true, both},
		{"editor, who doesn't see the cost on the threads", f.editorTok, f.teamWS.ID, true, nil},
		{"viewer, who doesn't see it either", f.viewerTok, f.teamWS.ID, true, nil},
		{"admin", f.adminTok, f.teamWS.ID, true, both[:1]},
		{"workspace service", key("service"), f.teamWS.ID, false, nil},
		{"API key of the creator", key("user"), f.teamWS.ID, false, nil},
		{"agent of the creator", agent, f.teamWS.ID, false, nil},
	}
}

// usedSandboxes meters a sandbox of the creator in a shared and in a private thread, and returns the threads and the ids.
func usedSandboxes(t *testing.T, f *sharingFixture) (shared, private protocol.Thread, sharedBox, privateBox string) {
	t.Helper()
	svc := cloudOn(t, f)
	l := billing.NewLedger(f.store, billing.Options{})
	f.srv.ledger = l
	l.SetCloudEnabled(svc.Allows)
	cb := billing.NewCloudBilling(l)
	meter := func(th protocol.Thread, micros int64) string {
		t.Helper()
		_, err := svc.Ensure(f.ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, ThreadID: th.ID, OwnerUserID: f.creator.ID, Kind: protocol.CloudSandboxKindThread})
		row, rerr := f.store.GetLiveThreadSandbox(f.ctx, th.ID)
		if rerr != nil {
			t.Fatalf("no sandbox: %v, %v", err, rerr)
		}
		now := time.Now().UTC()
		if ours, err := f.store.MeterCloudSandbox(f.ctx, row.ID, row.MeteredAt, 60, micros, now); err != nil || !ours {
			t.Fatal(ours, err)
		}
		if err := cb.RecordSandboxUsage(f.ctx, sandbox.SandboxUsage{WorkspaceID: f.teamWS.ID, SandboxID: row.ID, OwnerUserID: f.creator.ID, ThreadID: th.ID,
			Seconds: 60, VCPU: 2, MemoryMB: 4096, Micros: micros, From: now.Add(-time.Minute), To: now}); err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	shared, private = f.thread("workspace", false), f.thread("private", false)
	return shared, private, meter(shared, 123), meter(private, 456)
}

// Only a person reads names, of threads they may open and whose cost they see there. The sums are the same for everybody.
func TestCloudPeriodNamesThreads(t *testing.T) {
	f := newSharingFixture(t)
	shared, private, sharedBox, privateBox := usedSandboxes(t, f)
	for _, who := range f.reportReaders(shared, private) {
		t.Run(who.name, func(t *testing.T) {
			rec := f.do(who.token, who.ws, http.MethodGet, "/api/usage/summary", nil)
			var out struct {
				Period *protocol.CloudPeriod `json:"cloudPeriod"`
			}
			if rec.Code == http.StatusForbidden && !who.person {
				return // an agent doesn't read this report at all
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || out.Period == nil {
				t.Fatalf("%d %.200s", rec.Code, rec.Body)
			}
			raw, _ := json.Marshal(out.Period)
			if out.Period.Seconds != 120 {
				t.Errorf("%d seconds, want 120", out.Period.Seconds)
			}
			for _, th := range []protocol.Thread{shared, private} {
				want := slices.ContainsFunc(who.names, func(n protocol.Thread) bool { return n.ID == th.ID })
				if strings.Contains(string(raw), th.ID) != want || strings.Contains(string(raw), th.Title) != want || strings.Contains(string(raw), `"`+th.Code+`"`) != want {
					t.Errorf("%q is named: %v, want %v: %s", th.Title, !want, want, raw)
				}
			}
			if strings.Contains(string(raw), sharedBox) || strings.Contains(string(raw), privateBox) {
				t.Errorf("names a sandbox: %s", raw)
			}
			var listed int64
			for _, th := range out.Period.Threads {
				listed += th.Seconds
			}
			if !who.person && len(out.Period.Threads) != 0 {
				t.Errorf("a list without a person: %s", raw)
			}
			if rest := len(who.names) < 2; who.person && (listed != 120 || len(out.Period.Threads) != len(who.names)+map[bool]int{true: 1}[rest]) {
				t.Errorf("the lines don't add up: %s", raw)
			}
		})
	}
	if rec := f.do(f.outsideTok, f.teamWS.ID, http.MethodGet, "/api/usage/summary", nil); rec.Code != http.StatusNotFound {
		t.Errorf("somebody of another workspace: %d", rec.Code)
	}
}

// Everybody reads about their own sandboxes only, admins too. Without a person there is no report.
func TestSandboxUsageIsTheReadersOwn(t *testing.T) {
	f := newSharingFixture(t)
	shared, private, sharedBox, privateBox := usedSandboxes(t, f)
	for _, who := range f.reportReaders(shared, private) {
		t.Run(who.name, func(t *testing.T) {
			rec := f.do(who.token, who.ws, http.MethodGet, "/api/usage/sandboxes", nil)
			raw := rec.Body.String()
			if !who.person {
				if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
					t.Errorf("%d %.200s", rec.Code, raw)
				}
				return
			}
			var out protocol.CloudSandboxUsage
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("%d %.200s", rec.Code, raw)
			}
			if who.token != f.creatorTok {
				for _, v := range []string{shared.ID, private.ID, shared.Title, private.Title, sharedBox, privateBox} {
					if strings.Contains(raw, v) {
						t.Errorf("names %s, which is the creator's", v)
					}
				}
				if out.Seconds != 0 || out.Micros != 0 || out.Started != 0 || out.PeakMemoryMB != 0 || len(out.Threads) != 0 || len(out.Sizes) != 0 {
					t.Errorf("numbers of somebody else: %s", raw)
				}
				return
			}
			if out.Seconds != 120 || out.Micros != 579 || out.Started != 2 || out.PeakMemoryMB != 8192 || len(out.Threads) != 2 || out.Sizes[0].Sandboxes != 2 {
				t.Errorf("their own: %s", raw)
			}
			for _, th := range out.Threads { // the same cost as on the thread
				var on protocol.CloudThreadUsage
				rec := f.do(who.token, who.ws, http.MethodGet, "/api/threads/"+th.ThreadID+"/cloud-usage", nil)
				if err := json.Unmarshal(rec.Body.Bytes(), &on); err != nil || !on.ShowsCost || on.CostMicros != th.Micros || on.Latest == nil || on.Latest.ID != th.LastSandboxID {
					t.Errorf("thread %+v, on the thread itself %.300s", th, rec.Body)
				}
			}
		})
	}
	for name, ws := range map[string]string{"the workspace": f.teamWS.ID, "their own one": f.otherWS.ID} {
		rec := f.do(f.outsideTok, ws, http.MethodGet, "/api/usage/sandboxes", nil)
		var out protocol.CloudSandboxUsage
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if (ws == f.teamWS.ID) != (rec.Code == http.StatusNotFound) || out.Seconds != 0 || len(out.Threads) != 0 {
			t.Errorf("somebody of another workspace asks about %s: %d %.200s", name, rec.Code, rec.Body)
		}
	}
	f.srv.ledger.SetCloudEnabled(func(uid string) bool { return uid == f.creator.ID })
	if rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/usage/sandboxes", nil); rec.Code != http.StatusNotFound {
		t.Errorf("Cloud is off for them: %d", rec.Code)
	}
}
