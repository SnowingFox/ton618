package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func reviewedDevice(t *testing.T, f *wsFixture, access string, ids ...string) db.PairedDeviceRow {
	t.Helper()
	id, err := newDeviceNodeID("device")
	if err != nil {
		t.Fatal(err)
	}
	dev, err := f.store.CreatePairedDevice(t.Context(), db.PairedDeviceRow{NodeID: id, WorkspaceID: f.team.ID, Kind: "device", Name: "Builder", OwnerUserID: f.owner.ID, Access: access, MemberUserIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	return dev
}

func TestDeviceSharingStaleAdmin(t *testing.T) {
	f := newWSFixture(t)
	ctx := t.Context()
	if err := f.store.SetWorkspaceMemberRole(ctx, f.team.ID, f.erin.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	n := reviewedDevice(t, f, db.DeviceSelected, f.member.ID)
	path := "/api/devices/" + n.NodeID
	read := func(token string) pairedDevice {
		t.Helper()
		res := f.do(token, "GET", path, nil)
		f.mustStatus(res, 200, "read roster")
		var out pairedDevice
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first, second := read(f.ownerSess), read(f.erinSess)
	if first.SharingVersion == 0 || first.SharingVersion != second.SharingVersion {
		t.Fatal("missing base version")
	}
	f.mustStatus(f.do(f.ownerSess, "PUT", path+"/members", map[string]any{"memberUserIds": []string{}, "sharingVersion": first.SharingVersion}), 200, "remove")
	stale := map[string]any{"access": "selected", "memberUserIds": []string{f.member.ID, f.erin.ID}, "sharingVersion": second.SharingVersion, "name": "stale"}
	f.mustStatus(f.do(f.erinSess, "PATCH", path, stale), 409, "stale invitation")
	f.mustStatus(f.do(f.erinSess, "PUT", path+"/members", map[string]any{"memberUserIds": []string{f.member.ID}}), 409, "missing revision")
	// Even when both requests read their row before either writes, SQL must reject the loser.
	if _, err := f.store.ConfigureDevice(ctx, n, f.erin.ID, "stale", db.DeviceSelected, []string{f.member.ID}); !errors.Is(err, db.ErrDeviceSharingConflict) {
		t.Fatalf("CAS: %v", err)
	}
	current := read(f.erinSess)
	if current.SharingVersion <= second.SharingVersion || current.Name != n.Name || len(current.MemberUserIDs) != 0 || f.store.DeviceAllows(ctx, n.NodeID, f.team.ID, f.member.ID) {
		t.Fatalf("stale edit applied: %+v", current)
	}
	f.mustStatus(f.do(f.erinSess, "PATCH", path, map[string]any{"access": "shared", "sharingVersion": current.SharingVersion}), 200, "new decision")
}

func TestDeviceSharingConcurrentWriters(t *testing.T) {
	f := newWSFixture(t)
	n := reviewedDevice(t, f, db.DeviceSelected)
	errs := make(chan error, 2)
	start := make(chan struct{})
	for _, uid := range []string{f.member.ID, f.erin.ID} {
		go func() {
			<-start
			_, err := f.store.ConfigureDevice(t.Context(), n, f.owner.ID, "", db.DeviceSelected, []string{uid})
			errs <- err
		}()
	}
	close(start)
	a, b := <-errs, <-errs
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, db.ErrDeviceSharingConflict) || b != nil {
		t.Fatalf("wanted one commit and one conflict: %v, %v", a, b)
	}
	after, err := f.store.GetPairedDevice(t.Context(), n.NodeID)
	if err != nil || after.SharingVersion != n.SharingVersion+1 || len(after.MemberUserIDs) != 1 {
		t.Fatalf("concurrent update: %+v %v", after, err)
	}
}

func TestDeviceSharingProjectRedaction(t *testing.T) {
	for _, access := range []string{"personal", "selected"} {
		t.Run(access, func(t *testing.T) {
			f := newWSFixture(t)
			ctx := context.Background()
			var ids []string
			if access == "selected" {
				ids = []string{f.member.ID}
			}
			n := reviewedDevice(t, f, access, ids...)
			target, err := f.store.EnsureDeviceTarget(ctx, n)
			if err != nil {
				t.Fatal(err)
			}
			p, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.team.ID, Name: "Library", TargetID: target.ID, Cwd: "/home/owner/private-library"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = f.store.Pool().Exec(ctx, "DELETE FROM projects WHERE id=$1", p.ID) })
			if err := f.store.PutProjectCheckoutPath(ctx, p.ID, f.target.ID, "/visible/checkout", false); err != nil {
				t.Fatal(err)
			}
			check := func(token string, visible bool) {
				t.Helper()
				for _, path := range []string{"/api/projects", "/api/projects/" + p.ID, "/api/bootstrap"} {
					res := f.do(token, "GET", path, nil)
					f.mustStatus(res, 200, path)
					var rows []protocol.Project
					dec := json.NewDecoder(res.Body)
					switch path {
					case "/api/bootstrap":
						var bootstrap struct{ Projects []protocol.Project }
						if err := dec.Decode(&bootstrap); err != nil {
							t.Fatal(err)
						}
						rows = bootstrap.Projects
					case "/api/projects":
						if err := dec.Decode(&rows); err != nil {
							t.Fatal(err)
						}
					default:
						var row protocol.Project
						if err := dec.Decode(&row); err != nil {
							t.Fatal(err)
						}
						rows = []protocol.Project{row}
					}
					index := slices.IndexFunc(rows, func(row protocol.Project) bool { return row.ID == p.ID })
					if index < 0 {
						t.Fatalf("%s: missing project", path)
					}
					got := rows[index]
					if visible {
						if got.TargetID != p.TargetID || got.Cwd != p.Cwd || len(got.Locations) != 2 {
							t.Fatalf("%s: lost primary: %+v", path, got)
						}
					} else {
						if got.TargetID != "" || got.Cwd != "" || len(got.Locations) != 1 || got.Locations[0].TargetID != f.target.ID {
							t.Fatalf("%s: restricted: %+v", path, got)
						}
						raw, _ := json.Marshal(got)
						if bytes.Contains(raw, []byte(p.TargetID)) || bytes.Contains(raw, []byte("private-library")) {
							t.Fatalf("%s: leaked location", path)
						}
					}
				}
			}
			check(f.ownerSess, true)
			check(f.memberSess, access == "selected")
			if access == "selected" {
				if _, err := f.store.ConfigureDevice(ctx, n, f.owner.ID, "", access, nil); err != nil {
					t.Fatal(err)
				}
				check(f.memberSess, false)
			}
			check(f.ownerSess, true)
		})
	}
}

func TestDeviceSharingSSHNodeStatus(t *testing.T) {
	for _, scope := range []string{"personal", "shared", "selected"} {
		t.Run(scope, func(t *testing.T) {
			f := newWSFixture(t)
			ctx := t.Context()
			box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
			if err != nil {
				t.Fatal(err)
			}
			f.store.SetSecretSealer(box)
			token := f.memberSess
			var ids []string
			if scope == "selected" {
				ids = []string{f.member.ID}
			}
			if scope == "personal" {
				token = f.ownerSess
			}
			target, n, err := f.store.CreateSSHHost(ctx, db.SSHHostInput{WorkspaceID: f.team.ID, OwnerUserID: f.owner.ID, Access: scope, MemberUserIDs: ids, Name: "Build", Host: "build.invalid", PrivateKey: []byte("fixture"), HostKey: "fixture-host"})
			if err != nil {
				t.Fatal(err)
			}
			check := func(online bool, needsKey bool) {
				t.Helper()
				read := func(path string, out any) {
					res := f.do(token, "GET", path, nil)
					f.mustStatus(res, 200, path)
					if err := json.NewDecoder(res.Body).Decode(out); err != nil {
						t.Fatal(err)
					}
				}
				var list []protocol.NodeInfo
				var node protocol.NodeInfo
				var device pairedDevice
				read("/api/nodes", &list)
				read("/api/nodes/"+n.NodeID, &node)
				read("/api/devices/"+n.NodeID, &device)
				idx := slices.IndexFunc(list, func(x protocol.NodeInfo) bool { return x.ID == n.NodeID })
				if idx < 0 || list[idx].Status != node.Status || (node.Status == protocol.NodeStatusOnline) != online || device.Online != online || device.SSH == nil || device.SSH.NeedsKey != needsKey || node.LastSeenAt != list[idx].LastSeenAt || node.LastSeenAt != device.LastSeenAt || node.LastSeenAt == "" {
					t.Fatalf("inconsistent SSH status: %+v %+v %+v", list, node, device)
				}
			}
			check(true, false)
			if _, err := f.store.UpdateTargetProbe(ctx, target.ID, protocol.TargetStatusError, "unreachable", nil); err != nil {
				t.Fatal(err)
			}
			check(false, false)
			if _, err := f.store.Pool().Exec(ctx, "UPDATE execution_targets SET ssh_key_enc=NULL,status='online' WHERE id=$1", target.ID); err != nil {
				t.Fatal(err)
			}
			check(false, true)
		})
	}
}
