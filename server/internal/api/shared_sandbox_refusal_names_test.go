package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A thread that has to leave a shared sandbox, with work that can't be saved: only the sandbox's person reads which file it is,
// in the answer and in the history. Its turn says it to every reader of the thread, so that text has no name (TON-641).
func TestOnlyThePersonReadsWhyAThreadCannotLeave(t *testing.T) {
	d := newSavedDisk(t)
	d.write(d.joinDir, leftName, "KEY=1\n")
	d.git(d.joinDir, "add", "-f", leftName)
	d.git(d.joinDir, "commit", "-qm", "oops")
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.owner.ID) // so they no longer fit
	_, err := d.ensure(d.joined)
	var ge *sandbox.GateError
	if !errors.As(err, &ge) || !strings.Contains(err.Error(), leftName) {
		t.Fatalf("setup: its next turn: %v", err)
	}
	if got := ge.ForEverybody(); strings.Contains(got, leftName) || !strings.HasSuffix(got, "The sandbox's owner can see why in Cloud history") {
		t.Errorf("the turn says %q", got)
	}
	for who, p := range map[string]struct {
		token string
		mine  bool
	}{"the person": {d.creatorTok, true}, "an editor": {d.editorTok, false}, "an admin": {d.adminTok, false}} {
		rec := d.do(p.token, d.teamWS.ID, http.MethodPost, "/api/threads/"+d.joined.ID+"/sandbox/wake", map[string]any{"source": "manual"})
		if rec.Code < 400 {
			t.Errorf("%s wakes it: %d %.300s", who, rec.Code, rec.Body)
		}
		if raw := rec.Body.String(); strings.Contains(raw, leftName) != p.mine || (who != "an admin" && !strings.Contains(raw, protocol.CloudErrWorkElsewhere)) {
			t.Errorf("%s: %d %.400s", who, rec.Code, raw)
		}
		events := d.do(p.token, d.teamWS.ID, http.MethodGet, "/api/cloud/sandboxes/"+d.st.Row.ID+"/events", nil).Body.String()
		if strings.Contains(events, leftName) != p.mine {
			t.Errorf("%s, the history: %.400s", who, events)
		}
	}
	r := (&http.Request{Header: http.Header{}}).WithContext(t.Context()) // nobody is signed in
	if got := d.srv.wakeProblem(r, err); strings.Contains(got, leftName) {
		t.Errorf("nobody: %q", got)
	}
	if got := d.srv.wakeProblem(r, errors.New("no room")); got != "no room" {
		t.Errorf("another problem: %q", got)
	}
}
