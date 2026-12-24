package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	nodes "github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// agentToken is the token of a running turn of a thread.
func (d *sharedDisk) agentToken(threadID string, source *protocol.MessageSource) string {
	d.t.Helper()
	ctx := context.Background()
	tr, err := d.store.CreateTurn(ctx, protocol.TurnRecord{ID: "tu-" + randomHex(6), ThreadID: threadID, UserID: d.creator.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning, Source: source})
	if err != nil {
		d.t.Fatal(err)
	}
	tok, err := d.authn.IssueTurnTokenForUser(ctx, d.teamWS.ID, d.creator.ID, threadID, tr.ID, "", "", time.Hour)
	if err != nil {
		d.t.Fatal(err)
	}
	return tok
}

// wakingBox is a provider that keeps the memory of a paused sandbox. Its agent connects when somebody starts it.
type wakingBox struct {
	*fake.Driver
	connect func(node string)
	fresh   int // starts without the old programs
}

func (b *wakingBox) Exec(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if id := spec.Env["TON618_NODE_ID"]; id != "" && spec.Background {
		b.connect(id)
	}
	return b.Driver.Exec(ctx, meta, c, spec)
}

func (b *wakingBox) StartFresh(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	b.fresh++
	return b.Driver.StartFresh(ctx, meta, ref, timeout)
}

// A captain looks at, wakes, pauses and restarts the sandboxes of its crew (TON-430). It never ends one.
func TestACaptainOperatesTheSandboxesOfItsCrew(t *testing.T) {
	box := &wakingBox{}
	d := newSharedDisk(t, "https://github.com/acme/widgets.git", func(f *fake.Driver) sandbox.Driver { box.Driver = f; return box })
	box.connect = func(node string) {
		d.srv.nodeHub.RegisterEmbedded(nodes.NewEmbeddedLocalNode(node, d.teamWS.ID, "", ""))
	}
	captain := d.agentToken(d.owner.CaptainID, nil)
	path := "/api/cloud/sandboxes/" + d.st.Row.ID
	post := func(token, action string) (int, string) {
		rec := d.do(token, d.teamWS.ID, http.MethodPost, path+"/"+action, map[string]any{})
		return rec.Code, rec.Body.String()
	}
	for _, look := range []string{path, path + "/events", "/api/threads/" + d.joined.ID + "/sandbox", "/api/cloud/sandboxes?threadId=" + d.joined.ID} {
		if rec := d.do(captain, d.teamWS.ID, http.MethodGet, look, nil); rec.Code != http.StatusOK || strings.Contains(look, "threadId") && !strings.Contains(rec.Body.String(), d.st.Row.ID) {
			t.Errorf("GET %s: %d %.200s", look, rec.Code, rec.Body)
		}
	}
	for _, step := range []struct {
		action string
		want   protocol.CloudSandboxState
		fresh  int
	}{{"pause", protocol.CloudSandboxPaused, 0}, {"resume", protocol.CloudSandboxRunning, 0}, {"restart", protocol.CloudSandboxRunning, 1},
		{"pause", protocol.CloudSandboxPaused, 1}, {"restart", protocol.CloudSandboxRunning, 2}} {
		if code, body := post(captain, step.action); code != http.StatusOK {
			t.Fatalf("%s: %d %s", step.action, code, body)
		}
		if got := d.row().State; got != step.want {
			t.Fatalf("after %s it is %s, want %s", step.action, got, step.want)
		}
		if box.fresh != step.fresh {
			t.Errorf("after %s: %d starts without the old programs, want %d", step.action, box.fresh, step.fresh)
		}
	}
	for _, action := range []string{"kill", "timeout"} {
		if code, _ := post(captain, action); code != http.StatusForbidden {
			t.Errorf("%s by a captain: %d", action, code)
		}
	}

	// While a turn of any crew runs there, nothing is stopped.
	release, err := d.svc.HoldChecked(context.Background(), &sandbox.Started{Row: d.row()}, "tu-working", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"pause", "restart"} {
		if code, body := post(captain, action); code != http.StatusConflict || !strings.Contains(body, "a turn runs in this sandbox") {
			t.Errorf("%s during a turn: %d %s", action, code, body)
		}
	}
	if r := d.row(); r.State != protocol.CloudSandboxRunning || r.BusyHolder == "" {
		t.Errorf("the turn lost its sandbox: %s, held by %q", r.State, r.BusyHolder)
	}
	release(context.Background())
}

func TestOnlyTheirOwnCaptainOperatesTheSandboxesOfACrew(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	other, err := d.store.CreateThread(ctx, protocol.Thread{WorkspaceID: d.teamWS.ID, TargetID: d.owner.TargetID, Title: "another captain", IsCaptain: true, CreatedByUserID: d.creator.ID, Visibility: "workspace", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	outside := &protocol.MessageSource{Kind: protocol.MessageSourceConnector}
	path := "/api/cloud/sandboxes/" + d.st.Row.ID
	refused := func(who, token string, looks bool) {
		t.Helper()
		for _, action := range []string{"pause", "restart", "resume", "kill"} {
			if rec := d.do(token, d.teamWS.ID, http.MethodPost, path+"/"+action, map[string]any{}); rec.Code != http.StatusForbidden {
				t.Errorf("%s: %s = %d %s", who, action, rec.Code, rec.Body)
			}
		}
		if rec := d.do(token, d.teamWS.ID, http.MethodGet, path, nil); (rec.Code == http.StatusOK) != looks {
			t.Errorf("%s: GET = %d, want to see it %v", who, rec.Code, looks)
		}
		if got := d.row().State; got != protocol.CloudSandboxRunning {
			t.Fatalf("%s: the sandbox is %s", who, got)
		}
	}
	captain := d.owner.CaptainID
	refused("another captain", d.agentToken(other.ID, nil), false)
	refused("a crew that works there", d.agentToken(d.joined.ID, nil), true)
	refused("a crew with a sandbox of its own", d.agentToken(d.stranger.ID, nil), false)
	refused("the captain, for a message from outside", d.agentToken(captain, outside), true)
	d.sql(`UPDATE threads SET captain_id = $2 WHERE id = $1`, d.joined.ID, other.ID)
	refused("the captain of only one of them", d.agentToken(captain, nil), false)
	refused("the captain of only the other one", d.agentToken(other.ID, nil), false)
}

// Cloud can be open only for named people (TH-2829's finding in #442). A captain's turn acts for its person, so that one is
// asked for. Whoever may not wake a sandbox does not pause it with a restart either.
func TestACaptainRestartsWhereCloudIsOnlyForNamedPeople(t *testing.T) {
	for name, allowed := range map[string]bool{"their person is one": true, "their person is none": false} {
		t.Run(name, func(t *testing.T) {
			box := &wakingBox{}
			d := newSharedDisk(t, "https://github.com/acme/widgets.git", func(f *fake.Driver) sandbox.Driver { box.Driver = f; return box })
			box.connect = func(node string) {
				d.srv.nodeHub.RegisterEmbedded(nodes.NewEmbeddedLocalNode(node, d.teamWS.ID, "", ""))
			}
			captain, person := d.agentToken(d.owner.CaptainID, nil), d.creator.ID
			if !allowed {
				person = d.viewer.ID
			}
			if err := os.WriteFile(d.onlyUsers, []byte(person), 0o600); err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(10 * time.Second); d.svc.Allows("nobody"); time.Sleep(50 * time.Millisecond) { // the file is read every few seconds
				if time.Now().After(end) {
					t.Fatal("the list of people is not read")
				}
			}
			rec := d.do(captain, d.teamWS.ID, http.MethodPost, "/api/cloud/sandboxes/"+d.st.Row.ID+"/restart", map[string]any{})
			if (rec.Code == http.StatusOK) != allowed {
				t.Errorf("restart: %d %s", rec.Code, rec.Body)
			}
			if got := d.row().State; got != protocol.CloudSandboxRunning {
				t.Errorf("afterwards it is %s", got)
			}
		})
	}
}
