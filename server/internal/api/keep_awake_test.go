package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The switch is the owner's: nobody else sees it or can change it, admins on a shared device neither, and it is
// not there on a device that can't do it.
func TestKeepAwakeIsTheOwnersSwitch(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	device := func(access string, caps ...string) string {
		t.Helper()
		id, _ := newDeviceNodeID("device")
		if _, err := f.store.CreatePairedDevice(ctx, db.PairedDeviceRow{NodeID: id, WorkspaceID: f.team.ID, Kind: "device", OwnerUserID: f.member.ID, Name: "Studio", Access: access}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.UpsertNode(ctx, protocol.NodeInfo{ID: id, WorkspaceID: f.team.ID, Name: "Studio", OS: "darwin", Kind: "device", Capabilities: caps}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	shown := func(who, id string) *bool {
		t.Helper()
		res := f.do(who, http.MethodGet, "/api/nodes", nil)
		f.mustStatus(res, 200, "list nodes")
		var nodes []protocol.NodeInfo
		if err := json.NewDecoder(res.Body).Decode(&nodes); err != nil {
			t.Fatal(err)
		}
		for _, n := range nodes {
			if n.ID == id {
				return n.KeepAwake
			}
		}
		return nil
	}
	set := func(who, id string, body any, want int) {
		t.Helper()
		f.mustStatus(f.do(who, http.MethodPut, "/api/nodes/"+id+"/keep-awake", body), want, "set keep awake")
	}
	stored := func(id string) bool {
		t.Helper()
		n, err := f.store.GetNode(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return n.KeepAwakeOn
	}
	on := map[string]any{"on": true}

	mac := device("shared", "local", node.CapabilityKeepAwake)
	if got := shown(f.memberSess, mac); got == nil || *got {
		t.Fatalf("the owner sees %v, want the switch, off", got)
	}
	if shown(f.ownerSess, mac) != nil {
		t.Fatal("an admin sees the switch of somebody else's Mac")
	}
	set(f.ownerSess, mac, on, 404)
	set(f.memberSess, mac, map[string]any{}, 400)
	if stored(mac) {
		t.Fatal("switched on by somebody else")
	}
	set(f.memberSess, mac, on, 200)
	if got := shown(f.memberSess, mac); got == nil || !*got || !stored(mac) {
		t.Fatalf("after switching on: shown %v, stored %v", got, stored(mac))
	}
	// A new connection of the daemon keeps it.
	if _, err := f.store.UpsertNode(ctx, protocol.NodeInfo{ID: mac, WorkspaceID: f.team.ID, Name: "Studio", OS: "darwin", Kind: "device", Capabilities: []string{node.CapabilityKeepAwake}}); err != nil || !stored(mac) {
		t.Fatalf("a reconnect lost it (%v)", err)
	}
	set(f.memberSess, mac, map[string]any{"on": false}, 200)
	if stored(mac) {
		t.Fatal("still on")
	}

	old := device("personal", "local")
	if shown(f.memberSess, old) != nil {
		t.Fatal("a daemon that can't do it shows the switch")
	}
	set(f.memberSess, old, on, 404)
}
