package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestDeviceSharingPermissions(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	admin, member, other := f.ownerSess, f.memberSess, f.erinSess
	req := func(who, method, path string, body any, status int) string {
		t.Helper()
		res := f.do(who, method, path, body)
		f.mustStatus(res, status, method+" "+path)
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	create := func(owner string) (string, string) {
		t.Helper()
		id, _ := newDeviceNodeID("device")
		n, err := f.store.CreatePairedDevice(ctx, db.PairedDeviceRow{NodeID: id, WorkspaceID: f.team.ID, Kind: "device", OwnerUserID: owner, Name: "Studio"})
		if err != nil {
			t.Fatal(err)
		}
		tgt, err := f.store.EnsureDeviceTarget(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		return id, tgt.ID
	}
	visible := func(who, id string, want bool) {
		t.Helper()
		for _, path := range []string{"/api/devices", "/api/nodes", "/api/targets"} {
			got := strings.Contains(req(who, "GET", path, nil, 200), id)
			if got != want {
				t.Fatalf("%s includes %s = %v, want %v", path, id, got, want)
			}
		}
		status := 404
		if want {
			status = 200
		}
		body := req(who, "GET", "/api/nodes/"+id, nil, status)
		if want {
			var node protocol.NodeInfo
			if err := json.Unmarshal([]byte(body), &node); err != nil || node.ID != id {
				t.Fatalf("get node: %s, %v", body, err)
			}
		}
	}
	personal, privateTarget := create(f.member.ID)
	for _, scope := range []string{"workspace", "shared", "selected"} {
		body := map[string]any{"access": scope}
		for _, path := range []string{"/api/devices/setup-keys", "/api/devices/ssh", "/api/devices/enroll"} {
			req(member, http.MethodPost, path, body, 403)
		}
		req(member, "PATCH", "/api/nodes/"+personal, body, 403)
	}
	visible(member, personal, true)
	for _, who := range []string{admin, other} {
		visible(who, personal, false)
		req(who, "PATCH", "/api/devices/"+personal, map[string]string{"name": "hidden"}, 404)
		req(who, "DELETE", "/api/nodes/"+personal, nil, 404)
		req(who, "GET", "/api/targets/"+privateTarget+"/dirs", nil, 404)
		req(who, "POST", "/api/threads", map[string]string{"title": "test", "targetId": privateTarget}, 404)
	}
	id, target := create(f.owner.ID)
	patch := "/api/devices/" + id
	req(admin, "PATCH", patch, map[string]any{"access": "workspace", "sharingVersion": 1}, 200)
	visible(other, id, true)
	visible(member, id, true)
	req(member, "PATCH", patch, map[string]any{"name": "forbidden"}, 403)
	req(member, "PATCH", "/api/targets/"+target, map[string]any{"name": "forbidden"}, 403)
	req(member, "PUT", patch+"/members", map[string]any{"memberUserIds": []string{f.member.ID}}, 403)
	req(admin, "PUT", patch+"/members", map[string]any{"memberUserIds": []string{f.member.ID}, "sharingVersion": 2}, 200)
	visible(member, id, true)
	visible(other, id, false)
	visible(admin, id, true)
	if body := req(member, "GET", patch, nil, 200); strings.Contains(body, "memberUserIds") || !strings.Contains(body, `"memberCount":1`) {
		t.Fatal(body)
	}
	req(other, "GET", "/api/targets/"+target+"/dirs", nil, 404)
	req(other, "GET", patch+"/facts", nil, 404)
	req(other, "POST", "/api/threads", map[string]string{"title": "test", "targetId": target}, 404)
	req(other, "POST", "/api/workstreams", map[string]string{"name": "test", "runOn": "target", "targetId": target}, 404)
	req(admin, "PUT", patch+"/members", map[string]any{"memberUserIds": []string{"unknown"}, "sharingVersion": 3}, 400)
	th := protocol.Thread{TargetID: target, WorkspaceID: f.team.ID}
	if !f.srv.turnSenderMayUseThreadDevice(ctx, th, f.member.ID) || f.srv.turnSenderMayUseThreadDevice(ctx, th, f.erin.ID) {
		t.Fatal("sender authorization")
	}
	// A currently connected socket sees only the statuses for its own audience.
	invited, peer := f.events(member), f.events(other)
	for _, kind := range []string{"node.status", "node.updated", "target.status", "target.updated"} {
		ev := protocol.WorkspaceEvent{Type: kind, WorkspaceID: f.team.ID}
		if strings.HasPrefix(kind, "node") {
			ev.NodeID = id
		} else {
			ev.TargetID = target
		}
		f.hub.BroadcastWorkspaceEvent(ev)
		if got := readFrame(t, invited); got["type"] != kind {
			t.Fatal(got)
		}
		f.barrier(peer, kind)
	}
	if err := f.store.SetWorkspaceMemberRole(ctx, f.team.ID, f.erin.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	visible(other, id, true)
	visible(other, personal, false)
	if err := f.store.RemoveWorkspaceMember(ctx, f.team.ID, f.member.ID, f.owner.ID); err != nil {
		t.Fatal(err)
	}
	stale := map[string]any{"memberUserIds": []string{f.member.ID}, "sharingVersion": 3}
	req(admin, "PUT", patch+"/members", stale, 409)
	p := auth.Principal{UserID: f.member.ID, WorkspaceID: f.team.ID, Role: auth.RoleAdmin}
	if f.srv.nodeUsableBy(ctx, p, id) || f.srv.turnSenderMayUseThreadDevice(ctx, th, f.member.ID) {
		t.Fatal("stale principal retained access")
	}
	if err := f.store.AddWorkspaceMember(ctx, f.team.ID, f.member.ID, "member"); err != nil {
		t.Fatal(err)
	}
	req(admin, "PUT", patch+"/members", stale, 409)
	if f.srv.nodeUsableBy(ctx, p, id) {
		t.Fatal("rejoining resurrected an invitation")
	}
	req(admin, "PATCH", patch, map[string]any{"access": "personal", "sharingVersion": 4}, 200)
	visible(other, id, false)
	req(admin, "DELETE", "/api/nodes/"+id, nil, 200)
	visible(admin, id, false)
}

func TestDeviceSharingSetupKey(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	var key setupKeyResp
	res := f.do(f.ownerSess, "POST", "/api/devices/setup-keys", map[string]any{"access": "selected", "memberUserIds": []string{f.member.ID}})
	f.mustStatus(res, 201, "mint selected")
	if err := json.NewDecoder(res.Body).Decode(&key); err != nil {
		t.Fatal(err)
	}
	res = f.do(f.ownerSess, "POST", "/api/devices/pair/start", map[string]string{"hostname": "builder", "setupKey": key.Key})
	f.mustStatus(res, 201, "pair selected")
	var start startApprovedResp
	if err := json.NewDecoder(res.Body).Decode(&start); err != nil {
		t.Fatal(err)
	}
	pair, err := f.store.GetDevicePairing(ctx, start.PairingID)
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.store.GetPairedDevice(ctx, pair.NodeID)
	if err != nil || n.Access != "selected" || len(n.MemberUserIDs) != 1 || n.MemberUserIDs[0] != f.member.ID || n.OwnerUserID != f.owner.ID {
		t.Fatalf("%+v %v", n, err)
	}
	var legacy string
	if err := f.store.Pool().QueryRow(ctx, "SELECT access FROM nodes WHERE id=$1", n.NodeID).Scan(&legacy); err != nil || legacy != "personal" {
		t.Fatalf("legacy access %s: %v", legacy, err)
	}
	f.mustStatus(f.do(f.erinSess, "GET", "/api/devices/"+n.NodeID, nil), 404, "uninvited")
	f.mustStatus(f.do(f.memberSess, "GET", "/api/devices/"+n.NodeID, nil), 200, "invited")
}

func TestDeviceSharingRevokesLiveShell(t *testing.T) {
	f := newDeviceShellFixture(t)
	th := f.createThread(f.tgtShared, "workspace", []string{f.bob.ID, f.carol.ID})
	path := "/ws/threads/" + th.ID + "/shell"
	allow := func(ids ...string) {
		t.Helper()
		n, err := f.store.GetPairedDevice(context.Background(), f.sharedNodeID)
		if err != nil {
			t.Fatal(err)
		}
		r := f.do(f.aliceTok, f.wsA.ID, "PUT", "/api/nodes/"+f.sharedNodeID+"/members", map[string]any{"memberUserIds": ids, "sharingVersion": n.SharingVersion})
		defer r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("sharing: %d", r.StatusCode)
		}
	}
	allow(f.bob.ID)
	if c, r, err := dialShellWS(t, f.ts.URL, path, f.carolTok, f.wsA.ID); err == nil {
		c.Close()
		t.Fatal("uninvited editor opened Shell")
	} else if r == nil || (r.StatusCode != 403 && r.StatusCode != 404) {
		t.Fatalf("unexpected denial: %v %v", r, err)
	}
	c, _, err := dialShellWS(t, f.ts.URL, path, f.bobTok, f.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, messages := readShellUntil(t, c, "", 5*time.Second)
	for _, m := range messages {
		if m.Type == "ready" && m.PID != 0 {
			allow(f.carol.ID)
			waitForShellPIDDead(t, m.PID, 3*time.Second)
			return
		}
	}
	t.Fatal("invited editor never got a PTY")
}

func TestDeviceSharingEnrollmentAndSSH(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	res := f.do(f.memberSess, "POST", "/api/devices/enroll", map[string]string{"fingerprint": "studio", "hostname": "Studio"})
	f.mustStatus(res, 200, "default enrollment")
	var enrolled struct{ Device pairedDevice }
	if err := json.NewDecoder(res.Body).Decode(&enrolled); err != nil {
		t.Fatal(err)
	}
	if enrolled.Device.Access != "personal" || enrolled.Device.OwnerUserID != f.member.ID {
		t.Fatalf("unexpected scope: %+v", enrolled.Device)
	}
	f.mustStatus(f.do(f.ownerSess, "GET", "/api/devices/"+enrolled.Device.NodeID, nil), 404, "private enrollment")

	box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	f.store.SetSecretSealer(box)
	target, device, err := f.store.CreateSSHHost(ctx, db.SSHHostInput{
		WorkspaceID: f.team.ID, OwnerUserID: f.owner.ID, Name: "Builder", Host: "builder.invalid",
		PrivateKey: []byte("fixture"), Access: db.DeviceSelected, MemberUserIDs: []string{f.member.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if device.Access != db.DeviceSelected || len(device.MemberUserIDs) != 1 {
		t.Fatalf("missing SSH invitation: %+v", device)
	}
	path := "/api/devices/" + device.NodeID
	f.mustStatus(f.do(f.memberSess, "GET", path, nil), 200, "invited SSH viewer")
	f.mustStatus(f.do(f.memberSess, "DELETE", path, nil), 403, "SSH management")
	f.mustStatus(f.do(f.erinSess, "GET", path, nil), 404, "private SSH")
	f.mustStatus(f.do(f.erinSess, "GET", "/api/targets/"+target.ID+"/dirs", nil), 404, "private SSH folders")
}

func TestDeviceSharingSetupKeyRechecksRole(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	if err := f.store.SetWorkspaceMemberRole(ctx, f.team.ID, f.member.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	var key setupKeyResp
	res := f.do(f.memberSess, "POST", "/api/devices/setup-keys", map[string]any{"access": "workspace"})
	f.mustStatus(res, 201, "mint as admin")
	if err := json.NewDecoder(res.Body).Decode(&key); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetWorkspaceMemberRole(ctx, f.team.ID, f.member.ID, "member"); err != nil {
		t.Fatal(err)
	}
	res = f.do(f.memberSess, "POST", "/api/devices/pair/start", map[string]string{"hostname": "builder", "setupKey": key.Key})
	f.mustStatus(res, 403, "role changed before pairing")
}

func TestDeviceSharingOfflineRemoval(t *testing.T) {
	f := newWSFixture(t)
	id, err := newDeviceNodeID("device")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.store.CreatePairedDevice(context.Background(), db.PairedDeviceRow{
		NodeID: id, WorkspaceID: f.team.ID, OwnerUserID: f.owner.ID, Kind: "device", Name: "Studio",
		Access: db.DeviceSelected, MemberUserIDs: []string{f.member.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	invited, peer := f.events(f.memberSess), f.events(f.erinSess)
	f.mustStatus(f.do(f.ownerSess, "DELETE", "/api/nodes/"+id, nil), 200, "remove offline device")
	frame := readFrame(t, invited)
	if frame["type"] != "devices.changed" || frame["nodeId"] != nil || frame["targetId"] != nil {
		t.Fatalf("expected a neutral refresh event: %v", frame)
	}
	f.barrier(peer, "devices.changed")
}
