package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// halfFull is a provider whose sandboxes use half of their memory.
type halfFull struct{ *fake.Driver }

func (d halfFull) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Metrics = true
	return c
}

func (halfFull) Metrics(_ context.Context, _ sandbox.CallMeta, _ string, _, to time.Time) ([]sandbox.Metric, error) {
	return []sandbox.Metric{{At: to, MemUsed: 50, MemTotal: 100}}, nil
}

// A captain chooses where its new crew works (TON-430). The create never fails because a sandbox can't be shared: then the
// crew gets its own, and the captain hears why.
func TestACaptainChoosesTheSandboxOfItsCrew(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git", func(f *fake.Driver) sandbox.Driver { return halfFull{f} })
	ctx := context.Background()
	d.sql(`UPDATE threads SET target_id = $2 WHERE id = $1`, d.owner.CaptainID, db.CloudTargetID(d.teamWS.ID))
	captainTurn := func(source *protocol.MessageSource) string {
		t.Helper()
		tr, err := d.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: d.owner.CaptainID, UserID: d.creator.ID, UserMessage: "go", Status: protocol.TurnStatusRunning, Source: source})
		if err != nil {
			t.Fatal(err)
		}
		tok, err := d.authn.IssueTurnTokenForUser(ctx, d.teamWS.ID, d.creator.ID, d.owner.CaptainID, tr.ID, "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	token := captainTurn(nil)
	type answer struct {
		protocol.Thread
		Crew *protocol.CrewSandbox `json:"crewSandbox"`
	}
	create := func(token, choice string, more map[string]any) (int, answer, string) {
		t.Helper()
		body := map[string]any{"title": "crew", "captainId": d.owner.CaptainID, "projectId": d.owner.ProjectID, "runOn": "cloud"}
		if choice != "" {
			body["sandbox"] = choice
		}
		for k, v := range more {
			body[k] = v
		}
		rec := d.do(token, d.teamWS.ID, http.MethodPost, "/api/threads", body)
		var out answer
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String()
	}
	works := func(thread string) bool {
		t.Helper()
		ok, err := d.store.ThreadWorksInSandbox(ctx, d.st.Row.ID, thread)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	for _, choice := range []string{"", "new"} {
		if code, out, raw := create(token, choice, nil); code != http.StatusCreated || out.Crew != nil || works(out.ID) {
			t.Fatalf("%q: %d %s", choice, code, raw)
		}
	}
	code, out, raw := create(token, "share", nil)
	if code != http.StatusCreated || out.Crew == nil || !out.Crew.Shared || out.Crew.With == "" || !works(out.ID) {
		t.Fatalf("share: %d %s", code, raw)
	}
	if out.Branch == d.owner.Branch || out.Branch == "" || out.Branch == "main" {
		t.Fatalf("it works on branch %q", out.Branch)
	}
	// Three work there now, and nobody has set another limit.
	if code, out, raw := create(token, "share", nil); code != http.StatusCreated || out.Crew == nil || out.Crew.Shared || !strings.Contains(out.Crew.Why, "3 crew") || works(out.ID) {
		t.Fatalf("a fourth: %d %s", code, raw)
	}
	if rec := d.do(d.adminTok, d.teamWS.ID, http.MethodPatch, "/api/cloud/crew-per-sandbox", map[string]any{"crew": 5}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"crewPerSandbox":5`) {
		t.Fatalf("set the limit: %d %s", rec.Code, rec.Body)
	}
	if code, out, raw := create(token, d.owner.Code, nil); code != http.StatusCreated || out.Crew == nil || !out.Crew.Shared || out.Crew.With != d.owner.Code || !works(out.ID) {
		t.Fatalf("with the owner thread: %d %s", code, raw)
	}
	if code, _, raw := create(token, "TH-999999", nil); code != http.StatusNotFound {
		t.Fatalf("with nobody: %d %s", code, raw)
	}
	if code, _, raw := create(d.creatorTok, "share", map[string]any{"captainId": ""}); code != http.StatusBadRequest {
		t.Fatalf("no crew: %d %s", code, raw)
	}
	// A message from outside started this turn.
	outside := captainTurn(&protocol.MessageSource{Kind: protocol.MessageSourceConnector})
	if code, out, raw := create(outside, "share", nil); code != http.StatusCreated || out.Crew == nil || out.Crew.Shared || !strings.Contains(out.Crew.Why, "from outside") || works(out.ID) {
		t.Fatalf("for a message from outside: %d %s", code, raw)
	}
}

func TestWhoSetsHowManyCrewShareASandbox(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git", nil)
	set := func(token string, body map[string]any) int {
		t.Helper()
		return d.do(token, d.teamWS.ID, http.MethodPatch, "/api/cloud/crew-per-sandbox", body).Code
	}
	for who, tc := range map[string]struct {
		token string
		want  int
	}{"owner": {d.creatorTok, 200}, "admin": {d.adminTok, 200}, "member": {d.editorTok, 403}, "outsider": {d.outsideTok, 403}} {
		if got := set(tc.token, map[string]any{"crew": 2}); got != tc.want && !(who == "outsider" && got >= 400) {
			t.Errorf("%s: %d, want %d", who, got, tc.want)
		}
	}
	for _, n := range []int{-1, 6, 100} {
		if got := set(d.adminTok, map[string]any{"crew": n}); got != http.StatusUnprocessableEntity {
			t.Errorf("%d crew: %d", n, got)
		}
	}
	if n, isSet, err := d.svc.CrewPerSandbox(context.Background(), d.teamWS.ID); err != nil || n != 2 || !isSet {
		t.Errorf("stored %d %v %v", n, isSet, err)
	}
	if got := set(d.adminTok, map[string]any{"crew": 0}); got != http.StatusOK {
		t.Errorf("back to unset: %d", got)
	}
	if n, isSet, err := d.svc.CrewPerSandbox(context.Background(), d.teamWS.ID); err != nil || n != 3 || isSet {
		t.Errorf("unset: %d %v %v", n, isSet, err)
	}
}
