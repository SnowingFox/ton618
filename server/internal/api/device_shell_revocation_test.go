//go:build unix

package api

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestDeviceSharingRevokesDetachedAndStartingShells(t *testing.T) {
	for _, mode := range []string{"invitation", "workspace"} {
		t.Run(mode, func(t *testing.T) {
			f := newDeviceShellFixture(t)
			defer f.srv.CloseInteractiveShells("test_cleanup")
			th := f.createThread(f.tgtShared, "workspace", []string{f.bob.ID, f.carol.ID})
			manager := &f.srv.shellSessions.device
			setInvites := func(ids ...string) {
				t.Helper()
				d, err := f.store.GetPairedDevice(t.Context(), f.sharedNodeID)
				if err != nil {
					t.Fatal(err)
				}
				res := f.do(f.aliceTok, f.wsA.ID, "PUT", "/api/devices/"+d.NodeID+"/members", map[string]any{"sharingVersion": d.SharingVersion, "memberUserIds": ids})
				defer res.Body.Close()
				if res.StatusCode != 200 {
					t.Fatalf("set invitations: %d", res.StatusCode)
				}
			}
			setInvites(f.bob.ID, f.carol.ID)
			// Close each panel and wait for both socket unregistration and detach.
			detach := func(tok, uid string) uint32 {
				t.Helper()
				c, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+th.ID+"/shell", tok, f.wsA.ID)
				if err != nil {
					t.Fatal(err)
				}
				_, ctrls := readShellUntil(t, c, "", 5*time.Second)
				var pid uint32
				for _, message := range ctrls {
					if message.Type == "ready" {
						pid = message.PID
					}
				}
				_ = c.Close()
				if pid == 0 {
					t.Fatal("missing shell PID")
				}
				key := deviceShellKey{threadID: th.ID, userID: uid}
				for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
					manager.mu.Lock()
					slot := manager.byKey[key]
					detached := false
					if slot != nil && slot.session != nil {
						slot.session.mu.Lock()
						detached = slot.session.attached == nil && slot.session.detachTimer != nil && !slot.session.closed
						slot.session.mu.Unlock()
					}
					manager.mu.Unlock()
					ws := &f.srv.cloudWS
					ws.mu.Lock()
					for e := range ws.entries {
						if e.userID == uid && e.threadID == th.ID {
							detached = false
						}
					}
					ws.mu.Unlock()
					if detached {
						return pid
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatal("session did not enter the reconnect grace period")
				return 0
			}
			bobPID := detach(f.bobTok, f.bob.ID)
			carolPID := detach(f.carolTok, f.carol.ID)
			// Hold a second start in flight. A late StartPTY result must be discarded.
			key := deviceShellKey{threadID: "pending", userID: f.bob.ID}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			pending := &deviceShellSlot{workspaceID: f.wsA.ID, nodeID: f.sharedNodeID, cancelStart: cancel}
			if _, _, ok := manager.acquire(key, 0, pending); !ok {
				t.Fatal("cannot reserve pending start")
			}
			if mode == "invitation" {
				setInvites(f.carol.ID)
			} else {
				if err := f.store.RemoveWorkspaceMember(t.Context(), f.wsA.ID, f.bob.ID, f.alice.ID); err != nil {
					t.Fatal(err)
				}
				f.srv.afterMemberRemoved(t.Context(), f.wsA.ID, f.bob.ID)
			}
			if ctx.Err() == nil || manager.install(key, pending, &deviceShellSession{key: key}) {
				t.Fatal("revoked startup survived")
			}
			waitForShellPIDDead(t, bobPID, 3*time.Second)
			c, _, err := dialShellWS(t, f.ts.URL, fmt.Sprintf("/ws/threads/%s/shell?pid=%d", th.ID, carolPID), f.carolTok, f.wsA.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_, ctrls := readShellUntil(t, c, "", 5*time.Second)
			for _, m := range ctrls {
				if m.Type == "ready" && m.PID == carolPID && m.Reattached {
					return
				}
			}
			t.Fatal("unaffected member lost the original PTY")
		})
	}
}
