package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/gorilla/websocket"
)

// TH-2784: a sharing change must reach the users who just gained access as well as the
// ones who lost it, so mounted project lists refresh in both directions without navigation.
// The event stays neutral: no device ID, target ID or status.
func TestDeviceSharingChangeNotifiesBothAudiences(t *testing.T) {
	f := newWSFixture(t)
	n := reviewedDevice(t, f, db.DeviceSelected)
	path := "/api/devices/" + n.NodeID
	version := func() int64 {
		t.Helper()
		res := f.do(f.ownerSess, "GET", path, nil)
		f.mustStatus(res, 200, "read device")
		var out pairedDevice
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.SharingVersion
	}
	// Status frames for the device's target may arrive first for someone who can see it;
	// skip those and require the neutral refresh event.
	neutral := func(conn *websocket.Conn, step string) {
		t.Helper()
		for range 6 {
			frame := readFrame(t, conn)
			kind, _ := frame["type"].(string)
			if kind != "devices.changed" {
				if strings.HasPrefix(kind, "target.") || strings.HasPrefix(kind, "node.") {
					continue
				}
				t.Fatalf("%s: unexpected frame %v", step, frame)
			}
			if frame["nodeId"] != nil || frame["targetId"] != nil || frame["node"] != nil || frame["target"] != nil {
				t.Fatalf("%s: devices.changed must be neutral, got %v", step, frame)
			}
			f.barrier(conn, step+"-drained")
			return
		}
		t.Fatalf("%s: no devices.changed", step)
	}
	invite := func(ids ...string) {
		t.Helper()
		body := map[string]any{"memberUserIds": append([]string{}, ids...), "sharingVersion": version()}
		f.mustStatus(f.do(f.ownerSess, "PUT", path+"/members", body), 200, "set invitations")
	}

	max, erin := f.events(f.memberSess), f.events(f.erinSess)

	// Re-grant: Max was not in the audience before the write, only after it.
	invite(f.member.ID)
	neutral(max, "grant")
	f.barrier(erin, "grant")

	// Removal: Max loses access and still hears about it.
	invite()
	neutral(max, "removal")
	f.barrier(erin, "removal")

	// Grant again, then widen to the whole workspace: Erin is newly entitled, Max stays.
	invite(f.member.ID)
	neutral(max, "regrant")
	f.barrier(erin, "regrant")
	body := map[string]any{"access": "workspace", "sharingVersion": version()}
	f.mustStatus(f.do(f.ownerSess, "PATCH", path, body), 200, "share with workspace")
	neutral(erin, "workspace")
	neutral(max, "workspace")
}

func TestUnionUserIDs(t *testing.T) {
	got := unionUserIDs([]string{"a", "b", ""}, []string{"b", "c", "a"})
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("union = %v", got)
	}
	if got := unionUserIDs(nil, nil); len(got) != 0 {
		t.Fatalf("empty union = %v", got)
	}
}
