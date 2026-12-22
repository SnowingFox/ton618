package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The thread detail says onlyViewer to the creator of a thread that nobody else can see now, and
// to nobody else. The sample ad under an answer depends on it.
func TestThreadDetailSaysWhenOnlyTheCreatorCanSeeIt(t *testing.T) {
	f := newInviteLinkFixture(t)
	olive, nia := f.users["olive"].ID, f.users["nia"].ID
	thread := func(ws, creator, visibility string, editors ...string) string {
		t.Helper()
		id := randomHex(6)
		if _, err := f.store.UpsertNode(f.ctx, protocol.NodeInfo{ID: "node-" + id, WorkspaceID: ws, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
			t.Fatalf("node: %v", err)
		}
		target := "tgt-" + id
		if _, err := f.store.CreateTarget(f.ctx, protocol.ExecutionTarget{ID: target, WorkspaceID: ws, NodeID: "node-" + id, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}); err != nil {
			t.Fatalf("target: %v", err)
		}
		th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: target, CreatedByUserID: creator, Visibility: visibility,
			EditorUserIDs: editors, Title: "Only viewer", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle})
		if err != nil {
			t.Fatalf("thread: %v", err)
		}
		return th.ID
	}
	expect := func(what, who, id string, want bool) {
		t.Helper()
		rec := f.do(who, http.MethodGet, "/api/threads/"+id, nil)
		var detail protocol.ThreadDetail
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %v %s", what, rec.Code, err, rec.Body)
		}
		if detail.OnlyViewer != want {
			t.Errorf("%s: onlyViewer = %v, want %v", what, detail.OnlyViewer, want)
		}
	}

	// A team with three members.
	expect("private in a team", "olive", thread(f.team.ID, olive, "private"), true)
	shared := thread(f.team.ID, olive, "private", f.users["max"].ID)
	expect("private with an editor, to its creator", "olive", shared, false)
	expect("private with an editor, to the editor", "max", shared, false)
	open := thread(f.team.ID, olive, "workspace")
	expect("open in a team, to its creator", "olive", open, false)
	expect("open in a team, to a member", "max", open, false)

	// Nia alone in her own workspace.
	ws := f.personal["nia"].ID
	id := thread(ws, nia, "workspace")
	expect("open in a workspace of one", "nia", id, true)

	inv := f.do("nia", http.MethodPost, "/api/workspaces/"+ws+"/invitations", map[string]any{"email": f.users["ola"].Email, "role": "member"})
	var invitation invitationDTO
	if err := json.Unmarshal(inv.Body.Bytes(), &invitation); err != nil || inv.Code != http.StatusCreated {
		t.Fatalf("invitation: %d %s", inv.Code, inv.Body)
	}
	expect("with an open invitation", "nia", id, false)
	if err := f.store.RevokeWorkspaceInvitation(f.ctx, ws, invitation.ID); err != nil {
		t.Fatal(err)
	}
	expect("after the invitation is revoked", "nia", id, true)

	link := f.do("nia", http.MethodPost, "/api/workspaces/"+ws+"/invite-links", map[string]any{"role": "member"})
	var dto inviteLinkDTO
	if err := json.Unmarshal(link.Body.Bytes(), &dto); err != nil || link.Code != http.StatusCreated {
		t.Fatalf("invite link: %d %s", link.Code, link.Body)
	}
	expect("with a live invite link", "nia", id, false)
	if err := f.store.RevokeWorkspaceInviteLink(f.ctx, ws, dto.ID); err != nil {
		t.Fatal(err)
	}
	expect("after the link is revoked", "nia", id, true)

	if err := f.store.AddWorkspaceMember(f.ctx, ws, f.users["ola"].ID, "member"); err != nil {
		t.Fatal(err)
	}
	expect("with a second member", "nia", id, false)
}
