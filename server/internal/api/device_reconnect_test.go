package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-367: a computer that pairs again proves it is the same one with the node token of its
// earlier pairing, and then keeps its device id (and with it its projects, folders and threads).

// repairInput is one pairing as the daemon sends it.
type repairInput struct {
	as       string // who approves (session token)
	access   string // "" = personal
	name     string
	host     string
	proof    bool   // the daemon announces that it can prove an earlier pairing
	version  string // what the daemon calls itself; never decides anything
	previous []string
	byCode   bool // approve by typing the code instead of a setup key
}

type repairResult struct {
	NodeID      string `json:"nodeId"`
	Token       string `json:"token"`
	Status      string `json:"status"`
	Reconnected bool   `json:"reconnected"`
	Access      string `json:"access"`
	pairingID   string
	keyID       string
}

func (f *jwtDeviceFixture) startPairing(t *testing.T, in repairInput) (startResp, string) {
	t.Helper()
	if in.access == "" {
		in.access = "personal"
	}
	if in.host == "" {
		in.host = "rv121-mac"
	}
	body := map[string]any{"hostname": in.host, "os": "darwin", "arch": "arm64", "name": in.host, "previousTokens": in.previous}
	if in.proof {
		body["deviceProof"] = true
	}
	if in.version != "" {
		body["daemonVersion"] = in.version
	}
	keyID := ""
	if !in.byCode {
		key := decodeBody[setupKeyRespWithID](t, f.do(t, in.as, "", http.MethodPost, "/api/devices/setup-keys", map[string]any{"access": in.access}))
		body["setupKey"], keyID = key.Key, key.ID
	}
	f.srv.pairing = newPairingState() // the per-minute limit is not what these tests are about
	rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("pair/start: %d %s", rec.Code, rec.Body)
	}
	for _, tok := range in.previous {
		if strings.Contains(rec.Body.String(), tok) {
			t.Fatal("pair/start echoed an earlier token")
		}
	}
	return decodeBody[startResp](t, rec), keyID
}

func (f *jwtDeviceFixture) pairAgain(t *testing.T, in repairInput) repairResult {
	t.Helper()
	started, keyID := f.startPairing(t, in)
	if in.byCode {
		if in.access == "" {
			in.access = "personal"
		}
		rec := f.approve(t, in.as, started, in.access, in.name, "")
		var refused confirmBody
		if rec.Code == http.StatusConflict {
			refused = decodeBody[confirmBody](t, rec)
			rec = f.approve(t, in.as, started, in.access, in.name, refused.EarlierDevice.NodeID)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("approve: %d %s", rec.Code, rec.Body)
		}
		out := f.claimPairing(t, started, keyID)
		if out.Reconnected != (refused.EarlierDevice.NodeID == out.NodeID) {
			t.Fatalf("kept device %v, but the approver was asked about %+v", out.Reconnected, refused)
		}
		return out
	}
	return f.claimPairing(t, started, keyID)
}

// confirmBody is the refusal that names the earlier device before anything is approved.
type confirmBody struct {
	Code          string        `json:"code"`
	Message       string        `json:"message"`
	Hostname      string        `json:"hostname"`
	EarlierDevice earlierDevice `json:"earlierDevice"`
}

func (f *jwtDeviceFixture) approve(t *testing.T, as string, started startResp, access, name, earlier string) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, as, "", http.MethodPost, "/api/devices/pairings/"+started.Code+"/approve", map[string]any{"access": access, "name": name, "earlierDevice": earlier})
}

func (f *jwtDeviceFixture) claimPairing(t *testing.T, started startResp, keyID string) repairResult {
	t.Helper()
	rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/poll", map[string]string{"pairingId": started.PairingID, "pollSecret": started.PollSecret})
	out := decodeBody[repairResult](t, rec)
	if out.Status != "approved" || out.NodeID == "" || out.Token == "" {
		t.Fatalf("poll: %d %s", rec.Code, rec.Body)
	}
	out.pairingID, out.keyID = started.PairingID, keyID
	return out
}

// useToken is the daemon connecting with a token: the server accepts it or not.
func (f *jwtDeviceFixture) useToken(t *testing.T, token string) error {
	t.Helper()
	_, err := f.authSvc.ResolveToken(context.Background(), token)
	return err
}

func (f *jwtDeviceFixture) tokenRevoked(t *testing.T, token string) bool {
	t.Helper()
	row, err := f.store.GetNodeTokenBySecretHash(context.Background(), auth.HashSecret(token))
	if err != nil {
		t.Fatal(err)
	}
	return row.RevokedAt != nil
}

func TestPairingAgainKeepsTheDeviceAndItsProjects(t *testing.T) {
	for name, byCode := range map[string]bool{"setup key": false, "typed code": true} {
		t.Run(name, func(t *testing.T) {
			f := newJWTDeviceFixture(t)
			ctx := context.Background()
			first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true, byCode: byCode})
			if first.Reconnected {
				t.Fatal("a first pairing is not a reconnect")
			}
			tgt := db.DeviceTargetID(first.NodeID)
			proj, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.wsVictim.ID, Name: "web", Slug: "web-" + randomHex(4), TargetID: tgt, Cwd: "/Users/ada/dev/web"})
			if err != nil {
				t.Fatal(err)
			}
			other, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.wsVictim.ID, Name: "api", Slug: "api-" + randomHex(4), RepoURL: "https://github.com/acme/api.git"})
			if err != nil {
				t.Fatal(err)
			}
			if err := f.store.PutProjectCheckoutPath(ctx, other.ID, tgt, "/Users/ada/dev/api", false); err != nil {
				t.Fatal(err)
			}
			thr, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: f.wsVictim.ID, CreatedByUserID: f.victim.ID, ProjectID: proj.ID, TargetID: tgt, Cwd: "/Users/ada/dev/web"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.UpdatePairedDevice(ctx, first.NodeID, "Studio Mac", ""); err != nil {
				t.Fatal(err)
			}

			again := f.pairAgain(t, repairInput{as: f.victimTok, proof: true, previous: []string{first.Token}, byCode: byCode})
			if again.NodeID != first.NodeID || !again.Reconnected || again.Token == first.Token {
				t.Fatalf("paired again as %+v, want device %s with a new token", again, first.NodeID)
			}
			if dev, _ := f.store.GetPairedDevice(ctx, first.NodeID); dev.Name != "Studio Mac" || dev.OwnerUserID != f.victim.ID || dev.Access != "personal" {
				t.Fatalf("device = %+v, want it unchanged", dev)
			}
			if p, _ := f.store.GetProject(ctx, proj.ID); p.TargetID != tgt || p.Cwd != "/Users/ada/dev/web" {
				t.Fatalf("project moved: %+v", p)
			}
			if path, _, err := f.store.GetProjectCheckoutPath(ctx, other.ID, tgt); err != nil || path != "/Users/ada/dev/api" {
				t.Fatalf("folder path = %q (%v)", path, err)
			}
			if th, _ := f.store.GetThread(ctx, thr.ID); th.TargetID != tgt {
				t.Fatalf("thread moved: %+v", th)
			}

			// The earlier token stays valid until the new one is used, then stops working.
			if f.tokenRevoked(t, first.Token) {
				t.Fatal("the earlier token was revoked before the new one connected")
			}
			if err := f.useToken(t, again.Token); err != nil {
				t.Fatalf("the new token is refused: %v", err)
			}
			for deadline := time.Now().Add(5 * time.Second); !f.tokenRevoked(t, first.Token); time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the earlier token still works after the new one connected")
				}
			}
			if f.useToken(t, first.Token) == nil || f.useToken(t, again.Token) != nil {
				t.Fatal("want only the new token to work")
			}
		})
	}
}

// Everything that is not proof gives a new id, and the old device stays as it was.
func TestPairingAgainWithoutProofIsANewDevice(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	pair := func(as string) repairResult { return f.pairAgain(t, repairInput{as: as, proof: true}) }

	ofMallory := func(token string) repairInput {
		return repairInput{as: f.malloryTok, proof: true, previous: []string{token}}
	}
	expired := pair(f.victimTok)
	if _, err := f.store.Pool().Exec(ctx, `UPDATE node_tokens SET expires_at = NOW() - INTERVAL '1 minute' WHERE secret_hash = $1`, auth.HashSecret(expired.Token)); err != nil {
		t.Fatal(err)
	}
	removed := pair(f.victimTok)
	if rec := f.do(t, f.victimTok, "", http.MethodDelete, "/api/devices/"+removed.NodeID, nil); rec.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	removedRowOnly := pair(f.victimTok)
	if _, err := f.store.RevokePairedDevice(ctx, removedRowOnly.NodeID); err != nil {
		t.Fatal(err)
	}
	tokenRevoked := pair(f.victimTok)
	if err := f.authSvc.RevokeNodeTokens(ctx, tokenRevoked.NodeID); err != nil {
		t.Fatal(err)
	}
	otherWS := pair(f.victimTok)
	sameHost := pair(f.victimTok)
	// mate is a member of mallory's workspace: same workspace, other owner.
	ofMate := f.pairAgain(t, repairInput{as: f.mateTok, proof: true})
	machineTok, err := f.authSvc.IssueNodeToken(ctx, f.wsVictim.ID, sameHost.NodeID, "machine", "m1", 1, 0)
	if err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		old repairResult
		in  repairInput
	}{
		"same host name, no token":       {sameHost, repairInput{as: f.victimTok, proof: true}},
		"unknown token":                  {sameHost, repairInput{as: f.victimTok, proof: true, previous: []string{auth.NodeTokenPrefix + "guess"}}},
		"device id as the token":         {sameHost, repairInput{as: f.victimTok, proof: true, previous: []string{sameHost.NodeID}}},
		"a machine's token":              {sameHost, repairInput{as: f.victimTok, proof: true, previous: []string{machineTok}}},
		"old daemon":                     {sameHost, repairInput{as: f.victimTok}},
		"old daemon named v0.2.7":        {sameHost, repairInput{as: f.victimTok, version: "v0.2.7"}},
		"revoked token":                  {tokenRevoked, repairInput{as: f.victimTok, proof: true, previous: []string{tokenRevoked.Token}}},
		"expired token":                  {expired, repairInput{as: f.victimTok, proof: true, previous: []string{expired.Token}}},
		"removed device":                 {removed, repairInput{as: f.victimTok, proof: true, previous: []string{removed.Token}}},
		"removed device, token row left": {removedRowOnly, repairInput{as: f.victimTok, proof: true, previous: []string{removedRowOnly.Token}}},
		"other owner, other workspace":   {otherWS, ofMallory(otherWS.Token)},
		"other owner, same workspace":    {ofMate, ofMallory(ofMate.Token)},
	} {
		for _, byCode := range []bool{false, true} {
			in := tc.in
			in.byCode = byCode
			before, _ := f.store.GetPairedDevice(ctx, tc.old.NodeID)
			got := f.pairAgain(t, in)
			if got.NodeID == tc.old.NodeID || got.Reconnected {
				t.Errorf("%s (code=%v): kept device %s without proof", name, byCode, tc.old.NodeID)
			}
			after, _ := f.store.GetPairedDevice(ctx, tc.old.NodeID)
			if after.OwnerUserID != before.OwnerUserID || after.WorkspaceID != before.WorkspaceID || (after.RevokedAt == nil) != (before.RevokedAt == nil) || after.SharingVersion != before.SharingVersion {
				t.Errorf("%s (code=%v): the old device changed from %+v to %+v", name, byCode, before, after)
			}
		}
	}
	if f.tokenRevoked(t, otherWS.Token) || f.tokenRevoked(t, ofMate.Token) {
		t.Error("someone else's pairing revoked the token it presented")
	}
}

// The same person in another workspace gets a device there; the first workspace keeps its own.
func TestPairingAgainInAnotherWorkspaceIsANewDevice(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	if err := f.store.AddWorkspaceMember(ctx, f.wsMallory.ID, f.victim.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	elsewhere, _, _, err := f.authSvc.CreateSessionWithKind(ctx, f.wsMallory.ID, f.victim.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	second := f.pairAgain(t, repairInput{as: elsewhere, proof: true, previous: []string{first.Token}})
	if second.NodeID == first.NodeID || second.Reconnected {
		t.Fatal("a device moved to another workspace")
	}
	// Both tokens on file: each workspace gets its own device back, whatever the order.
	back := f.pairAgain(t, repairInput{as: f.victimTok, proof: true, previous: []string{second.Token, first.Token}})
	if back.NodeID != first.NodeID {
		t.Fatalf("back in the first workspace as %s, want %s", back.NodeID, first.NodeID)
	}
}

// A device removed between the pairing's start and its approval does not come back.
func TestDeviceRemovedWhileItsPairingWaitsIsNotRestored(t *testing.T) {
	f := newJWTDeviceFixture(t)
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	started, _ := f.startPairing(t, repairInput{as: f.victimTok, proof: true, previous: []string{first.Token}, byCode: true})
	if rec := f.do(t, f.victimTok, "", http.MethodDelete, "/api/devices/"+first.NodeID, nil); rec.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/pairings/"+started.Code+"/approve", map[string]string{"access": "personal"}); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	if got := f.claimPairing(t, started, ""); got.NodeID == first.NodeID || got.Reconnected {
		t.Fatal("a removed device came back")
	}
}

// The last check runs in the approval's own transaction: a removal that lands after the device
// was picked wins, and nothing is half done.
func TestApprovalRechecksTheProofInItsTransaction(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	started, _ := f.startPairing(t, repairInput{as: f.victimTok, proof: true, previous: []string{first.Token}, byCode: true})
	dev, err := f.store.GetPairedDevice(ctx, first.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.RevokePairedDevice(ctx, first.NodeID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.ReconnectDevicePairing(ctx, started.PairingID, time.Now().UTC(), dev, ""); err != db.ErrReconnectRefused {
		t.Fatalf("err = %v, want ErrReconnectRefused", err)
	}
	if p, _ := f.store.GetDevicePairing(ctx, started.PairingID); p.Status != db.PairingPending {
		t.Fatalf("pairing = %s, want it still pending", p.Status)
	}
	if after, _ := f.store.GetPairedDevice(ctx, first.NodeID); after.RevokedAt == nil {
		t.Fatal("the removed device was restored")
	}
}

// A lost reply (the daemon never saved the new token) and a server restart before the claim both
// leave the computer able to prove itself.
func TestPairingAgainSurvivesALostReplyAndARestart(t *testing.T) {
	f := newJWTDeviceFixture(t)
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	f.pairAgain(t, repairInput{as: f.victimTok, proof: true, previous: []string{first.Token}}) // its reply is lost
	started, _ := f.startPairing(t, repairInput{as: f.victimTok, proof: true, previous: []string{first.Token}})
	f.srv.pairing = newPairingState() // the server restarts: the minted token is gone
	got := f.claimPairing(t, started, "")
	if got.NodeID != first.NodeID || !got.Reconnected {
		t.Fatalf("after a lost reply and a restart: %+v, want device %s", got, first.NodeID)
	}
	if f.tokenRevoked(t, first.Token) {
		t.Fatal("the restart cost the computer its proof")
	}
	if err := f.useToken(t, got.Token); err != nil {
		t.Fatalf("the new token is refused: %v", err)
	}
}

// Pairing again applies the sharing picked for it, with the same rights as the Devices page. A
// member can't change a workspace device's sharing, so theirs comes back as it was.
func TestPairingAgainKeepsSharingRules(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	shared := f.pairAgain(t, repairInput{as: f.malloryTok, access: "shared", proof: true})
	personal := f.pairAgain(t, repairInput{as: f.malloryTok, proof: true, previous: []string{shared.Token}})
	if dev, _ := f.store.GetPairedDevice(ctx, shared.NodeID); personal.NodeID != shared.NodeID || dev.Access != "personal" {
		t.Fatalf("an admin's device = %+v, want the same one, personal now", dev)
	}

	mine := f.pairAgain(t, repairInput{as: f.mateTok, proof: true})
	if _, err := f.store.UpdatePairedDevice(ctx, mine.NodeID, "", "shared"); err != nil {
		t.Fatal(err)
	}
	before, _ := f.store.GetPairedDevice(ctx, mine.NodeID)
	got := f.pairAgain(t, repairInput{as: f.mateTok, proof: true, previous: []string{mine.Token}})
	after, _ := f.store.GetPairedDevice(ctx, mine.NodeID)
	if got.NodeID != mine.NodeID || got.Access != "shared" || after.Access != "shared" || after.SharingVersion != before.SharingVersion {
		t.Fatalf("a member's shared device: %+v, %+v; want the same device, still shared", got, after)
	}
}

// A computer that had to be added as a new device says so, with the reason, until the old entry
// is removed. An old daemon can't send the proof at all.
func TestDeviceAddedAgainIsMarked(t *testing.T) {
	f := newJWTDeviceFixture(t)
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	device := func(id string) pairedDevice {
		t.Helper()
		for _, d := range decodeBody[[]pairedDevice](t, f.do(t, f.victimTok, "", http.MethodGet, "/api/devices", nil)) {
			if d.NodeID == id {
				return d
			}
		}
		t.Fatalf("device %s is not listed", id)
		return pairedDevice{}
	}
	if d := device(first.NodeID); d.AddedAgain != nil {
		t.Fatalf("a first pairing is marked: %+v", d.AddedAgain)
	}
	old := f.pairAgain(t, repairInput{as: f.victimTok})
	if m := device(old.NodeID).AddedAgain; m == nil || m.NodeID != first.NodeID || m.Reason != addedAgainOldDaemon || m.UpdateTo != "v0.2.8" {
		t.Fatalf("old daemon: mark = %+v", m)
	}
	// Only the announced capability counts: a daemon without it is old whatever it calls itself.
	// Once that device runs a release that has it, only the advice to update goes away.
	for version, updateTo := range map[string]string{"v0.2.7": "v0.2.8", "dev": "v0.2.8", "v0.2.8": "", "v0.10.0": ""} {
		if _, err := f.store.Pool().Exec(context.Background(), `UPDATE nodes SET version = $2 WHERE id = $1`, old.NodeID, version); err != nil {
			t.Fatal(err)
		}
		if m := device(old.NodeID).AddedAgain; m == nil || m.Reason != addedAgainOldDaemon || m.UpdateTo != updateTo {
			t.Fatalf("added by an old daemon, now on %s: mark = %+v, want update advice %q", version, m, updateTo)
		}
	}
	named := f.pairAgain(t, repairInput{as: f.victimTok, version: "v0.2.7"})
	if m := device(named.NodeID).AddedAgain; m == nil || m.Reason != addedAgainOldDaemon {
		t.Fatalf("an old daemon that calls itself v0.2.7: mark = %+v", m)
	}
	status := decodeBody[setupKeyStatusResp](t, f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+old.keyID, nil))
	if status.Device == nil || status.Device.AddedAgain == nil {
		t.Fatalf("the Add a device dialog doesn't get the mark: %+v", status)
	}
	noProof := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	if m := device(noProof.NodeID).AddedAgain; m == nil || m.Reason != addedAgainNoProof {
		t.Fatalf("no proof: mark = %+v", m)
	}
	otherHost := f.pairAgain(t, repairInput{as: f.victimTok, host: "rv121-other"})
	if m := device(otherHost.NodeID).AddedAgain; m != nil {
		t.Fatalf("another computer is marked: %+v", m)
	}
	stranger := f.pairAgain(t, repairInput{as: f.malloryTok})
	for _, d := range decodeBody[[]pairedDevice](t, f.do(t, f.malloryTok, "", http.MethodGet, "/api/devices", nil)) {
		if d.NodeID == stranger.NodeID && d.AddedAgain != nil {
			t.Fatalf("the mark names a stranger's device: %+v", d.AddedAgain)
		}
	}
	if rec := f.do(t, f.victimTok, "", http.MethodDelete, "/api/devices/"+first.NodeID, nil); rec.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if m := device(old.NodeID).AddedAgain; m != nil {
		t.Fatalf("still marked after the old entry was removed: %+v", m)
	}
}
