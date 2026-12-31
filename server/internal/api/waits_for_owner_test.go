package api

import (
	"encoding/json"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What another person set off in a captain is shown to its owner and to nobody else, until it is read (TON-499).
func TestOnlyTheOwnerSeesWhatWaitsForThem(t *testing.T) {
	f := newSharingFixture(t)
	captain, crew := f.thread("workspace", false), f.thread("workspace", false)
	mustExecAPI(t, f.store, `UPDATE threads SET is_captain = TRUE WHERE id = $1`, captain.ID)
	mustExecAPI(t, f.store, `UPDATE users SET name = 'Bob' WHERE id = $1`, f.editor.ID)
	his, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: crew.ID, UserID: f.creator.ID, CausedBy: f.editor.ID, UserMessage: "work", Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []db.Note{
		{Message: "hers", Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadCode: "TH-1", NoReply: true}},
		{Message: "the update", ForOwner: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate, Items: []protocol.MessageSourceItem{{ThreadID: crew.ID, ThreadCode: crew.Code, Status: "completed", TurnID: his.ID}}}},
		{Message: "a message", ForOwner: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: crew.ID, ThreadCode: crew.Code, TurnID: his.ID}},
		{Message: "unknown", ForOwner: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceOutcome}},
	} {
		n.ThreadID, n.WorkspaceID, n.UserID = captain.ID, captain.WorkspaceID, f.creator.ID
		if _, err := f.store.PutNote(f.ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	sees := func(token string) []protocol.WaitsForOwner {
		t.Helper()
		var d protocol.ThreadDetail
		if rec := f.do(token, "", "GET", "/api/threads/"+captain.ID, nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &d) != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return d.WaitsForOwner
	}
	for name, token := range map[string]string{"an editor": f.editorTok, "a viewer": f.viewerTok} {
		if got := sees(token); len(got) != 0 {
			t.Errorf("%s sees %+v", name, got)
		}
	}
	got := sees(f.creatorTok)
	if len(got) != 3 {
		t.Fatalf("the owner sees %+v, want 3", got)
	}
	for i, want := range []protocol.WaitsForOwner{
		{Kind: protocol.MessageSourceCrewUpdate, ThreadCode: crew.Code, Status: "completed", PersonName: "Bob"},
		{Kind: protocol.MessageSourceThread, ThreadCode: crew.Code, PersonName: "Bob"},
		{Kind: protocol.MessageSourceOutcome},
	} {
		if want.ID = got[i].ID; got[i] != want {
			t.Errorf("%d: %+v, want %+v", i, got[i], want)
		}
	}
	taken, err := f.store.TakeNotes(f.ctx, captain.ID, "tu-read", f.creator.ID, nil, db.NoteChoice{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, n := range taken {
		ids = append(ids, n.ID)
	}
	if err := f.store.NotesRead(f.ctx, captain.ID, "tu-read", ids); err != nil {
		t.Fatal(err)
	}
	if got := sees(f.creatorTok); len(got) != 0 {
		t.Errorf("after reading: %+v", got)
	}
}
