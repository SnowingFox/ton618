package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

type setupKeyRespWithID struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	Access    string `json:"access"`
	ExpiresAt string `json:"expiresAt"`
	ServerURL string `json:"serverUrl"`
}

type setupKeyStatusResp struct {
	ID            string        `json:"id"`
	Status        string        `json:"status"`
	NodeID        string        `json:"nodeId"`
	AlreadyPaired bool          `json:"alreadyPaired"`
	Device        *pairedDevice `json:"device"`
	ExpiresAt     string        `json:"expiresAt"`
}

type setupKeyRedeemResp struct {
	SetupKeyID    string `json:"setupKeyId"`
	NodeID        string `json:"nodeId"`
	Name          string `json:"name"`
	AlreadyPaired bool   `json:"alreadyPaired"`
}

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// pairDeviceWithSetupKey mints a setup key as userTok, pairs a device, and returns the key id,
// new node id, and node bearer token.
func pairDeviceWithSetupKey(t *testing.T, f *jwtDeviceFixture, userTok, hostname, name string) (keyID, nodeID, nodeToken string) {
	t.Helper()
	return pairDeviceWithSetupKeyAccess(t, f, userTok, hostname, name, "personal", nil)
}

func pairDeviceWithSetupKeyAccess(
	t *testing.T,
	f *jwtDeviceFixture,
	userTok, hostname, name, access string,
	members []string,
) (keyID, nodeID, nodeToken string) {
	t.Helper()
	body := map[string]any{"access": access}
	if len(members) > 0 {
		body["memberUserIds"] = members
	}
	keyRec := f.do(t, userTok, "", http.MethodPost, "/api/devices/setup-keys", body)
	if keyRec.Code != http.StatusCreated {
		t.Fatalf("create setup key (%s): %d %s", access, keyRec.Code, keyRec.Body.String())
	}
	sk := decodeBody[setupKeyRespWithID](t, keyRec)
	if sk.ID == "" || !strings.HasPrefix(sk.Key, setupKeyPrefix) {
		t.Fatalf("unexpected setup key response: %+v", sk)
	}
	startRec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
		"hostname": hostname, "os": "darwin", "arch": "arm64", "name": name, "setupKey": sk.Key,
	})
	if startRec.Code != http.StatusCreated {
		t.Fatalf("pair/start: %d %s", startRec.Code, startRec.Body.String())
	}
	started := decodeBody[startApprovedResp](t, startRec)
	pollRec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/poll", map[string]string{
		"pairingId": started.PairingID, "pollSecret": started.PollSecret,
	})
	if pollRec.Code != http.StatusOK {
		t.Fatalf("pair/poll: %d %s", pollRec.Code, pollRec.Body.String())
	}
	polled := decodeBody[pollResp](t, pollRec)
	if polled.Status != "approved" || polled.NodeID == "" || polled.Token == "" {
		t.Fatalf("unexpected poll: %+v", polled)
	}
	return sk.ID, polled.NodeID, polled.Token
}

func TestSetupKeyRedeemAlreadyPairedResolves(t *testing.T) {
	f := newJWTDeviceFixture(t)

	// Initial pairing marks the first setup key as paired (alreadyPaired=false).
	firstKeyID, nodeID, nodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-victim", "Work Mac")
	firstStatusRec := f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+firstKeyID, nil)
	if firstStatusRec.Code != http.StatusOK {
		t.Fatalf("first setup key status: %d %s", firstStatusRec.Code, firstStatusRec.Body.String())
	}
	firstStatus := decodeBody[setupKeyStatusResp](t, firstStatusRec)
	if firstStatus.Status != setupKeyStatusPaired || firstStatus.AlreadyPaired || firstStatus.NodeID != nodeID || firstStatus.Device == nil || firstStatus.Device.Name != "Work Mac" {
		t.Fatalf("first setup key status = %+v", firstStatus)
	}

	// Mint a second setup key for the same user and workspace.
	rec := f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("second setup key: %d %s", rec.Code, rec.Body.String())
	}
	sk := decodeBody[setupKeyRespWithID](t, rec)

	// Pending before redemption.
	pendingRec := f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+sk.ID, nil)
	if pendingRec.Code != http.StatusOK {
		t.Fatalf("pending status: %d %s", pendingRec.Code, pendingRec.Body.String())
	}
	if st := decodeBody[setupKeyStatusResp](t, pendingRec); st.Status != setupKeyStatusPending || st.NodeID != "" {
		t.Fatalf("pending status = %+v", st)
	}

	// Another user cannot inspect victim's setup key status.
	if foreignGet := f.do(t, f.malloryTok, "", http.MethodGet, "/api/devices/setup-keys/"+sk.ID, nil); foreignGet.Code != http.StatusNotFound {
		t.Fatalf("mallory GET setup key status = %d, want 404", foreignGet.Code)
	}

	// Already-paired daemon redeems the key using its node token and gets a minimal ack (M3).
	redeemRec := f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": sk.Key})
	if redeemRec.Code != http.StatusOK {
		t.Fatalf("redeem: %d %s", redeemRec.Code, redeemRec.Body.String())
	}
	var rawRedeem map[string]any
	if err := json.Unmarshal(redeemRec.Body.Bytes(), &rawRedeem); err != nil {
		t.Fatal(err)
	}
	if _, hasDevice := rawRedeem["device"]; hasDevice {
		t.Fatalf("redeem response must be minimal (no full device payload): %v", rawRedeem)
	}
	if _, hasMembers := rawRedeem["memberUserIds"]; hasMembers {
		t.Fatalf("redeem response must not expose memberUserIds: %v", rawRedeem)
	}
	redeemed := decodeBody[setupKeyRedeemResp](t, redeemRec)
	if redeemed.SetupKeyID != sk.ID || redeemed.NodeID != nodeID || redeemed.Name != "Work Mac" || !redeemed.AlreadyPaired {
		t.Fatalf("redeemed = %+v", redeemed)
	}

	// Dialog status check immediately resolves to the existing device.
	resolvedRec := f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+sk.ID, nil)
	if resolvedRec.Code != http.StatusOK {
		t.Fatalf("resolved status: %d %s", resolvedRec.Code, resolvedRec.Body.String())
	}
	resolved := decodeBody[setupKeyStatusResp](t, resolvedRec)
	if resolved.Status != setupKeyStatusAlreadyPaired || !resolved.AlreadyPaired || resolved.NodeID != nodeID || resolved.Device == nil || resolved.Device.Name != "Work Mac" {
		t.Fatalf("resolved = %+v", resolved)
	}

	// Single-use: reusing the redeemed key via redeem OR pair/start is rejected.
	againRec := f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": sk.Key})
	if againRec.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, againRec).Code != "invalid_setup_key" {
		t.Fatalf("re-redeem = %d %s", againRec.Code, againRec.Body.String())
	}
	startRec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "mbp", "setupKey": sk.Key})
	if startRec.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, startRec).Code != "invalid_setup_key" {
		t.Fatalf("pair/start with redeemed key = %d %s", startRec.Code, startRec.Body.String())
	}

	// Node token is still forbidden on every other REST API route.
	if who := f.do(t, nodeTok, "", http.MethodGet, "/api/auth/whoami", nil); who.Code != http.StatusForbidden {
		t.Fatalf("node token whoami = %d, want 403", who.Code)
	}
	if devs := f.do(t, nodeTok, "", http.MethodGet, "/api/devices", nil); devs.Code != http.StatusForbidden {
		t.Fatalf("node token devices = %d, want 403", devs.Code)
	}
}

func TestSetupKeyRedeemRejectsExpiredUsedAndForeignKeys(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()

	_, _, victimNodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-victim", "Victim Mac")
	_, _, malloryNodeTok := pairDeviceWithSetupKey(t, f, f.malloryTok, "mbp-mallory", "Mallory Mac")

	// 1. Expired setup key is rejected on redeem and reads expired on status check.
	expiredGrant := setupKeyGrant{
		ID:          "sk-expired-test",
		WorkspaceID: f.wsVictim.ID,
		UserID:      f.victim.ID,
		Access:      deviceAccessPrivate,
		ExpiresAt:   time.Now().UTC().Add(-time.Minute),
	}
	expiredKey, err := f.srv.mintSetupKey(ctx, expiredGrant)
	if err != nil {
		t.Fatalf("mint expired key: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM device_setup_keys WHERE id = $1`, expiredGrant.ID)
	})
	expRec := f.do(t, victimNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": expiredKey})
	if expRec.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, expRec).Code != "invalid_setup_key" {
		t.Fatalf("expired redeem = %d %s", expRec.Code, expRec.Body.String())
	}
	expStatusRec := f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+expiredGrant.ID, nil)
	if expStatusRec.Code != http.StatusOK || decodeBody[setupKeyStatusResp](t, expStatusRec).Status != setupKeyStatusExpired {
		t.Fatalf("expired status = %d %s", expStatusRec.Code, expStatusRec.Body.String())
	}

	// 2. Unknown / malformed key is rejected.
	badRec := f.do(t, victimNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": "ton_dk_not_real"})
	if badRec.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, badRec).Code != "invalid_setup_key" {
		t.Fatalf("unknown key redeem = %d %s", badRec.Code, badRec.Body.String())
	}

	// 3. Key already used via pair/start is rejected on redeem.
	usedKeyRec := f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"})
	usedKey := decodeBody[setupKeyRespWithID](t, usedKeyRec)
	if rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "mbp-2", "setupKey": usedKey.Key}); rec.Code != http.StatusCreated {
		t.Fatalf("pair/start: %d %s", rec.Code, rec.Body.String())
	}
	usedRedeem := f.do(t, victimNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": usedKey.Key})
	if usedRedeem.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, usedRedeem).Code != "invalid_setup_key" {
		t.Fatalf("used key redeem = %d %s", usedRedeem.Code, usedRedeem.Body.String())
	}

	// 4. Foreign workspace key is rejected with 403 setup_key_mismatch WITHOUT consuming it.
	malloryKeyRec := f.do(t, f.malloryTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"})
	malloryKey := decodeBody[setupKeyRespWithID](t, malloryKeyRec)
	crossWS := f.do(t, victimNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": malloryKey.Key})
	if crossWS.Code != http.StatusForbidden || decodeBody[apiErrorBody](t, crossWS).Code != "setup_key_mismatch" {
		t.Fatalf("cross-workspace redeem = %d %s", crossWS.Code, crossWS.Body.String())
	}
	if rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "fresh-ws", "setupKey": malloryKey.Key}); rec.Code != http.StatusCreated {
		t.Fatalf("fresh pair after cross-workspace mismatch = %d %s", rec.Code, rec.Body.String())
	}

	// 5. Foreign user in the SAME workspace (mate in wsMallory) is rejected with 403 setup_key_mismatch WITHOUT consuming it.
	mateKeyRec := f.do(t, f.mateTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"})
	if mateKeyRec.Code != http.StatusCreated {
		t.Fatalf("mate setup key: %d %s", mateKeyRec.Code, mateKeyRec.Body.String())
	}
	mateKey := decodeBody[setupKeyRespWithID](t, mateKeyRec)
	crossUser := f.do(t, malloryNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": mateKey.Key})
	if crossUser.Code != http.StatusForbidden || decodeBody[apiErrorBody](t, crossUser).Code != "setup_key_mismatch" {
		t.Fatalf("cross-user redeem = %d %s", crossUser.Code, crossUser.Body.String())
	}
	if spy := f.do(t, f.malloryTok, "", http.MethodGet, "/api/devices/setup-keys/"+mateKey.ID, nil); spy.Code != http.StatusNotFound {
		t.Fatalf("mallory GET mate setup key status = %d, want 404", spy.Code)
	}
	if rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "fresh-mate", "setupKey": mateKey.Key}); rec.Code != http.StatusCreated {
		t.Fatalf("fresh pair after cross-user mismatch = %d %s", rec.Code, rec.Body.String())
	}

	// 6. Non-device callers and untrusted machine listener are rejected.
	validKey := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))
	if anon := f.do(t, "", "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": validKey.Key}); anon.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous redeem = %d, want 401", anon.Code)
	}
	if userCall := f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": validKey.Key}); userCall.Code != http.StatusForbidden {
		t.Fatalf("user session redeem = %d, want 403", userCall.Code)
	}
	machineTok, err := f.authSvc.IssueNodeToken(ctx, f.wsVictim.ID, "machine-m1", "machine", "m1", 1, 0)
	if err != nil {
		t.Fatalf("issue machine token: %v", err)
	}
	if machCall := f.do(t, machineTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": validKey.Key}); machCall.Code != http.StatusForbidden {
		t.Fatalf("machine node redeem = %d, want 403", machCall.Code)
	}
	if machinePathAllowed("/api/devices/setup-keys") || machinePathAllowed("/api/devices/setup-keys/redeem") || machinePathAllowed("/api/devices/setup-keys/abc") {
		t.Fatal("setup-keys routes must be blocked on the untrusted machine listener")
	}
}

// TestSetupKeyAtomicClaimAcrossExpiryAndDelay verifies H1: controlled clock expiry during a
// delayed membership check rejects both consumers, and a concurrent redeem vs pair/start race
// yields strictly one winner whose resolution status is never overwritten by the loser.
func TestSetupKeyAtomicClaimAcrossExpiryAndDelay(t *testing.T) {
	t.Run("redeem expires during delayed validation", func(t *testing.T) {
		f := newJWTDeviceFixture(t)
		var clockMu sync.Mutex
		now := time.Now().UTC() // the cleanup of old keys goes by the real clock
		f.srv.setupKeyClock = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		_, _, nodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-clk", "Clock Mac")
		sk := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))

		// Simulate slow DB work where the setup key expires just before the final atomic claim.
		f.srv.setupKeyBeforeClaim = func(context.Context) {
			clockMu.Lock()
			now = now.Add(setupKeyTTL + time.Minute)
			clockMu.Unlock()
		}
		rec := f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": sk.Key})
		if rec.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, rec).Code != "invalid_setup_key" {
			t.Fatalf("expired-during-validation redeem = %d %s, want 401 invalid_setup_key", rec.Code, rec.Body.String())
		}
		st := decodeBody[setupKeyStatusResp](t, f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+sk.ID, nil))
		if st.Status != setupKeyStatusExpired || st.NodeID != "" {
			t.Fatalf("status after expired claim = %+v, want expired with no node", st)
		}
	})

	t.Run("pair/start expires during delayed validation", func(t *testing.T) {
		f := newJWTDeviceFixture(t)
		var clockMu sync.Mutex
		now := time.Now().UTC() // the cleanup of old keys goes by the real clock
		f.srv.setupKeyClock = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		sk := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))

		f.srv.setupKeyBeforeClaim = func(context.Context) {
			clockMu.Lock()
			now = now.Add(setupKeyTTL + time.Minute)
			clockMu.Unlock()
		}
		rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
			"hostname": "mbp-late", "os": "darwin", "arch": "arm64", "name": "Late Mac", "setupKey": sk.Key,
		})
		if rec.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, rec).Code != "invalid_setup_key" {
			t.Fatalf("expired-during-validation pair/start = %d %s, want 401 invalid_setup_key", rec.Code, rec.Body.String())
		}
		st := decodeBody[setupKeyStatusResp](t, f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+sk.ID, nil))
		if st.Status != setupKeyStatusExpired || st.NodeID != "" {
			t.Fatalf("status after expired pair/start = %+v", st)
		}
	})

	t.Run("concurrent redeem vs pair/start race has one winner and preserves winning status", func(t *testing.T) {
		f := newJWTDeviceFixture(t)
		_, existingNodeID, nodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-race2", "Existing Mac")
		sk := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))

		// Barrier ensures BOTH consumers complete peek + DB validation before either executes
		// the atomic final claim (simulating an arbitrarily slow membership check / lock expiry).
		var arrived atomic.Int32
		release := make(chan struct{})
		f.srv.setupKeyBeforeClaim = func(context.Context) {
			if arrived.Add(1) == 2 {
				close(release)
			}
			<-release
		}

		var redeemCode, pairCode int
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			redeemCode = f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": sk.Key}).Code
		}()
		go func() {
			defer wg.Done()
			pairCode = f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
				"hostname": "mbp-rival", "os": "darwin", "arch": "arm64", "name": "Rival Mac", "setupKey": sk.Key,
			}).Code
		}()
		wg.Wait()

		redeemWon := redeemCode == http.StatusOK && pairCode == http.StatusUnauthorized
		pairWon := pairCode == http.StatusCreated && redeemCode == http.StatusUnauthorized
		if !redeemWon && !pairWon {
			t.Fatalf("expected strictly one winner, got redeem=%d pair=%d", redeemCode, pairCode)
		}

		st := decodeBody[setupKeyStatusResp](t, f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+sk.ID, nil))
		if redeemWon {
			if st.Status != setupKeyStatusAlreadyPaired || st.NodeID != existingNodeID {
				t.Fatalf("redeem won but status = %+v (want already_paired %s)", st, existingNodeID)
			}
		} else {
			if st.Status != setupKeyStatusPaired || st.NodeID == "" || st.NodeID == existingNodeID {
				t.Fatalf("pair/start won but status = %+v (want paired new node != %s)", st, existingNodeID)
			}
		}
	})
}

// TestSetupKeyRedeemScopeAndLiveRole verifies M2 & M3: live admin demotion, selected-member
// validation, scope conflict preservation, and role-based deviceForCaller projection.
func TestSetupKeyRedeemScopeAndLiveRole(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()

	// Promote mate to admin temporarily so we can test admin->member demotion cleanly on their owned device.
	if _, err := f.store.Pool().Exec(ctx,
		`UPDATE workspace_members SET role = 'admin' WHERE workspace_id = $1 AND user_id = $2`,
		f.wsMallory.ID, f.mate.ID); err != nil {
		t.Fatalf("promote mate: %v", err)
	}
	// Mint fresh sessions after role promotion.
	mateAdminTok, _, _, err := f.authSvc.CreateSessionWithKind(ctx, f.wsMallory.ID, f.mate.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Personal device + shared key -> 409 setup_key_scope_conflict (device stays personal, key unconsumed).
	_, persNodeID, persNodeTok := pairDeviceWithSetupKeyAccess(t, f, mateAdminTok, "mate-pers", "Mate Personal", "personal", nil)
	sharedKey := decodeBody[setupKeyRespWithID](t, f.do(t, mateAdminTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "shared"}))
	if rec := f.do(t, persNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": sharedKey.Key}); rec.Code != http.StatusConflict || decodeBody[apiErrorBody](t, rec).Code != "setup_key_scope_conflict" {
		t.Fatalf("shared key on personal device = %d %s, want 409 setup_key_scope_conflict", rec.Code, rec.Body.String())
	}
	if dev, err := f.store.GetPairedDevice(ctx, persNodeID); err != nil || dev.Access != "personal" {
		t.Fatalf("personal device scope mutated: %+v (%v)", dev, err)
	}

	// 2. Shared device + personal key -> 409 setup_key_scope_conflict; shared device + shared key -> 200 OK.
	_, sharedNodeID, sharedNodeTok := pairDeviceWithSetupKeyAccess(t, f, mateAdminTok, "mate-shared", "Mate Shared", "shared", nil)
	persKey := decodeBody[setupKeyRespWithID](t, f.do(t, mateAdminTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))
	if rec := f.do(t, sharedNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": persKey.Key}); rec.Code != http.StatusConflict || decodeBody[apiErrorBody](t, rec).Code != "setup_key_scope_conflict" {
		t.Fatalf("personal key on shared device = %d %s, want 409 setup_key_scope_conflict", rec.Code, rec.Body.String())
	}
	// The unconsumed sharedKey from step 1 now matches the shared device!
	if rec := f.do(t, sharedNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": sharedKey.Key}); rec.Code != http.StatusOK {
		t.Fatalf("shared key on shared device = %d %s, want 200", rec.Code, rec.Body.String())
	}
	_ = sharedNodeID

	// 3. Selected device ([mallory, mate]):
	//    - matching selected key ([mallory, mate]) -> 200 OK
	//    - different member set ([mallory]) -> 409 setup_key_scope_conflict
	//    - status projection matches GET /api/devices/{nodeId} for admin (includes memberUserIds)
	//      and omits memberUserIds after demotion to member (M3)!
	_, selNodeID, selNodeTok := pairDeviceWithSetupKeyAccess(t, f, mateAdminTok, "mate-sel", "Mate Selected", "selected", []string{f.mallory.ID, f.mate.ID})

	diffSelKey := decodeBody[setupKeyRespWithID](t, f.do(t, mateAdminTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]any{
		"access": "selected", "memberUserIds": []string{f.mallory.ID},
	}))
	if rec := f.do(t, selNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": diffSelKey.Key}); rec.Code != http.StatusConflict || decodeBody[apiErrorBody](t, rec).Code != "setup_key_scope_conflict" {
		t.Fatalf("changed selected invites = %d %s, want 409 setup_key_scope_conflict", rec.Code, rec.Body.String())
	}

	matchSelKey := decodeBody[setupKeyRespWithID](t, f.do(t, mateAdminTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]any{
		"access": "selected", "memberUserIds": []string{f.mate.ID, f.mallory.ID}, // order-insensitive set match
	}))
	if rec := f.do(t, selNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": matchSelKey.Key}); rec.Code != http.StatusOK {
		t.Fatalf("matching selected key = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Admin caller sees memberUserIds on both GET /devices/{id} and GET /setup-keys/{id}.
	adminDetail := decodeBody[pairedDevice](t, f.do(t, mateAdminTok, "", http.MethodGet, "/api/devices/"+selNodeID, nil))
	adminStatus := decodeBody[setupKeyStatusResp](t, f.do(t, mateAdminTok, "", http.MethodGet, "/api/devices/setup-keys/"+matchSelKey.ID, nil))
	if len(adminDetail.MemberUserIDs) != 2 || len(adminStatus.Device.MemberUserIDs) != 2 {
		t.Fatalf("admin should see memberUserIds on both detail (%v) and status (%v)", adminDetail.MemberUserIDs, adminStatus.Device.MemberUserIDs)
	}

	// Mint another shared key BEFORE demoting mate to member, then demote mate.
	preDemoteSharedKey := decodeBody[setupKeyRespWithID](t, f.do(t, mateAdminTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "shared"}))
	if _, err := f.store.Pool().Exec(ctx,
		`UPDATE workspace_members SET role = 'member' WHERE workspace_id = $1 AND user_id = $2`,
		f.wsMallory.ID, f.mate.ID); err != nil {
		t.Fatalf("demote mate: %v", err)
	}

	// Demoted member's pre-demotion shared key is rejected with 403 forbidden (NOT setup_key_mismatch, NOT 200).
	demoteRec := f.do(t, sharedNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": preDemoteSharedKey.Key})
	if demoteRec.Code != http.StatusForbidden || decodeBody[apiErrorBody](t, demoteRec).Code != "forbidden" {
		t.Fatalf("demoted admin shared key = %d %s, want 403 forbidden", demoteRec.Code, demoteRec.Body.String())
	}

	// Demoted member (still in node_members) sees the selected device without memberUserIds (M3).
	memberDetail := decodeBody[pairedDevice](t, f.do(t, f.mateTok, "", http.MethodGet, "/api/devices/"+selNodeID, nil))
	memberStatus := decodeBody[setupKeyStatusResp](t, f.do(t, f.mateTok, "", http.MethodGet, "/api/devices/setup-keys/"+matchSelKey.ID, nil))
	if len(memberDetail.MemberUserIDs) != 0 || memberStatus.Device == nil || len(memberStatus.Device.MemberUserIDs) != 0 {
		t.Fatalf("non-admin must NOT see memberUserIds: detail=%v status=%+v", memberDetail.MemberUserIDs, memberStatus.Device)
	}
}

// TestSetupKeyRedeemDBLookupErrorNotMismatch verifies M1 & M7: a DB lookup error during selected
// device verification returns a retryable 500 with a generic message, never 403 setup_key_mismatch.
func TestSetupKeyRedeemDBLookupErrorNotMismatch(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()

	_, selNodeID, _ := pairDeviceWithSetupKeyAccess(t, f, f.malloryTok, "err-sel", "Err Selected", "selected", []string{f.mallory.ID})
	sk := decodeBody[setupKeyRespWithID](t, f.do(t, f.malloryTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]any{
		"access": "selected", "memberUserIds": []string{f.mallory.ID},
	}))
	dev, err := f.store.GetPairedDevice(ctx, selNodeID)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.srv.redeemSetupKeyForDevice(canceled, sk.Key, dev); err == nil || errors.Is(err, errSetupKeyMismatch) {
		t.Fatalf("cancelled DB lookup must return a storage error, not mismatch: err=%v", err)
	}
	if _, err := f.store.DeviceAllowsChecked(canceled, selNodeID, f.wsMallory.ID, f.mallory.ID); err == nil {
		t.Fatal("DeviceAllowsChecked must propagate DB errors instead of returning false")
	}
}

// failingStatusKV fails SetValue for status keys to verify M5 (KV fallback never discards status write errors).
type failingStatusKV struct {
	*kv.Memory
}

func (f *failingStatusKV) SetValue(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if strings.HasPrefix(key, setupKeyStatusKV) {
		return errors.New("injected kv status failure")
	}
	return f.Memory.SetValue(ctx, key, val, ttl)
}

func TestSetupKeyKVStatusWriteFailureSurfaced(t *testing.T) {
	fkv := &failingStatusKV{Memory: kv.NewMemory()}
	srv := NewServer(Dependencies{KV: fkv})
	ctx := context.Background()
	grant := setupKeyGrant{
		ID:          "sk-kv-fail",
		WorkspaceID: "ws-1",
		UserID:      "u-1",
		Access:      deviceAccessPrivate,
		ExpiresAt:   time.Now().UTC().Add(10 * time.Minute),
	}
	key := setupKeyPrefix + "kvfailsecret"
	raw, _ := json.Marshal(grant)
	if err := fkv.Memory.SetValue(ctx, setupKeyKV+sha256Hex(key), raw, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.claimSetupKeyAtomic(ctx, key, setupKeySourceKV, setupKeyStatusAlreadyPaired, "device-1"); err == nil {
		t.Fatal("expected KV status write failure to be surfaced, not silently discarded")
	}
}

func TestSetupKeyRedeemRevokedNodeAllowsFreshPair(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()

	// Case A: full revocation via DELETE /api/devices/{nodeId} (revokes node token + row).
	_, oldNodeID, oldNodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-revoked", "Old Mac")
	if del := f.do(t, f.victimTok, "", http.MethodDelete, "/api/devices/"+oldNodeID, nil); del.Code != http.StatusOK {
		t.Fatalf("revoke device: %d %s", del.Code, del.Body.String())
	}
	freshKey := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))
	redeemRec := f.do(t, oldNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": freshKey.Key})
	if redeemRec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token redeem = %d %s, want 401", redeemRec.Code, redeemRec.Body.String())
	}
	if decodeBody[apiErrorBody](t, redeemRec).Code == "invalid_setup_key" {
		t.Fatalf("revoked node must not report invalid_setup_key: %s", redeemRec.Body.String())
	}
	// The setup key was NOT consumed, so pairing fresh (e.g. with --force) succeeds with the same key.
	startRec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
		"hostname": "mbp-revoked", "os": "darwin", "arch": "arm64", "name": "Re-paired Mac", "setupKey": freshKey.Key,
	})
	if startRec.Code != http.StatusCreated {
		t.Fatalf("fresh pair after token revoke = %d %s", startRec.Code, startRec.Body.String())
	}
	started := decodeBody[startApprovedResp](t, startRec)
	polled := decodeBody[pollResp](t, f.do(t, "", "", http.MethodPost, "/api/devices/pair/poll", map[string]string{
		"pairingId": started.PairingID, "pollSecret": started.PollSecret,
	}))
	if polled.NodeID == "" || polled.NodeID == oldNodeID || polled.Token == "" {
		t.Fatalf("expected brand new node on re-pair, got %+v (old=%s)", polled, oldNodeID)
	}

	// Case B: node row marked revoked in DB while token row is still active.
	_, dbRevNodeID, dbRevNodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-dbrev", "DB Revoked Mac")
	if _, err := f.store.RevokePairedDevice(ctx, dbRevNodeID); err != nil {
		t.Fatalf("db revoke device: %v", err)
	}
	freshKey2 := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))
	dbRevRec := f.do(t, dbRevNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": freshKey2.Key})
	if dbRevRec.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, dbRevRec).Code != "node_revoked" {
		t.Fatalf("db-revoked redeem = %d %s, want 401 node_revoked", dbRevRec.Code, dbRevRec.Body.String())
	}
	// Key still unconsumed and works for fresh pair.
	if rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
		"hostname": "mbp-dbrev", "os": "darwin", "arch": "arm64", "name": "Re-paired Mac 2", "setupKey": freshKey2.Key,
	}); rec.Code != http.StatusCreated {
		t.Fatalf("fresh pair after db revoke = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSetupKeyRedeemConcurrentSingleUse(t *testing.T) {
	f := newJWTDeviceFixture(t)
	_, _, nodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-race", "Race Mac")
	sk := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))

	const workers = 6
	results := make([]int, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			rec := f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": sk.Key})
			results[idx] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()

	okCount, unauthCount := 0, 0
	for _, code := range results {
		switch code {
		case http.StatusOK:
			okCount++
		case http.StatusUnauthorized:
			unauthCount++
		default:
			t.Fatalf("unexpected concurrent status %d (all=%v)", code, results)
		}
	}
	if okCount != 1 || unauthCount != workers-1 {
		t.Fatalf("concurrent single-use results = %v (want 1x200, %dx401)", results, workers-1)
	}
}

func TestSetupKeyRedeemSwitchAccountKeepsOldNodeUntouched(t *testing.T) {
	f := newJWTDeviceFixture(t)

	// Old account (victim) paired this Mac previously.
	_, oldNodeID, oldNodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "shared-mac", "Old Account Mac")

	// New account (mallory, modeling a fresh SSO signup on the same server) mints a setup key.
	ssoKeyRec := f.do(t, f.malloryTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"})
	if ssoKeyRec.Code != http.StatusCreated {
		t.Fatalf("new account setup key: %d %s", ssoKeyRec.Code, ssoKeyRec.Body.String())
	}
	ssoKey := decodeBody[setupKeyRespWithID](t, ssoKeyRec)

	// Daemon first tries to redeem with old account's node token -> 403 setup_key_mismatch, key unconsumed.
	redeemRec := f.do(t, oldNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": ssoKey.Key})
	if redeemRec.Code != http.StatusForbidden || decodeBody[apiErrorBody](t, redeemRec).Code != "setup_key_mismatch" {
		t.Fatalf("cross-account redeem = %d %s, want 403 setup_key_mismatch", redeemRec.Code, redeemRec.Body.String())
	}
	if st := decodeBody[setupKeyStatusResp](t, f.do(t, f.malloryTok, "", http.MethodGet, "/api/devices/setup-keys/"+ssoKey.ID, nil)); st.Status != setupKeyStatusPending {
		t.Fatalf("key should remain pending after mismatch, got %+v", st)
	}

	// Daemon falls through to pair fresh with the same key for the new account.
	startRec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
		"hostname": "shared-mac", "os": "darwin", "arch": "arm64", "name": "New SSO Mac", "setupKey": ssoKey.Key,
	})
	if startRec.Code != http.StatusCreated {
		t.Fatalf("fresh pair after account switch: %d %s", startRec.Code, startRec.Body.String())
	}
	started := decodeBody[startApprovedResp](t, startRec)
	polled := decodeBody[pollResp](t, f.do(t, "", "", http.MethodPost, "/api/devices/pair/poll", map[string]string{
		"pairingId": started.PairingID, "pollSecret": started.PollSecret,
	}))
	if polled.NodeID == "" || polled.NodeID == oldNodeID || polled.Token == "" {
		t.Fatalf("expected new node for new account, got %+v (old=%s)", polled, oldNodeID)
	}

	// New account's onboarding / Add a device dialog resolves to the new node (alreadyPaired=false).
	newStatusRec := f.do(t, f.malloryTok, "", http.MethodGet, "/api/devices/setup-keys/"+ssoKey.ID, nil)
	if newStatusRec.Code != http.StatusOK {
		t.Fatalf("new account setup key status: %d %s", newStatusRec.Code, newStatusRec.Body.String())
	}
	newStatus := decodeBody[setupKeyStatusResp](t, newStatusRec)
	if newStatus.Status != setupKeyStatusPaired || newStatus.AlreadyPaired || newStatus.NodeID != polled.NodeID || newStatus.Device == nil || newStatus.Device.Name != "New SSO Mac" {
		t.Fatalf("new account resolved status = %+v", newStatus)
	}

	// Old account's node was NOT revoked or deleted — it simply goes offline when the daemon restarts.
	oldDev, err := f.store.GetPairedDevice(context.Background(), oldNodeID)
	if err != nil || oldDev.RevokedAt != nil || oldDev.WorkspaceID != f.wsVictim.ID {
		t.Fatalf("old account node should remain intact and unrevoked: %+v (%v)", oldDev, err)
	}
}

func TestSetupKeyRedeemBroadcastsToMinterOnly(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()

	nodeID, err := newDeviceNodeID("device")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreatePairedDevice(ctx, db.PairedDeviceRow{
		NodeID: nodeID, WorkspaceID: f.team.ID, Name: "Olive Studio", Hostname: "olive-studio",
		OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: f.owner.ID,
	}); err != nil {
		t.Fatal(err)
	}
	nodeTok, err := f.authSvc.IssueNodeToken(ctx, f.team.ID, nodeID, "device", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = f.store.Pool().Exec(c, `DELETE FROM node_tokens WHERE node_id = $1`, nodeID)
		_, _ = f.store.Pool().Exec(c, `DELETE FROM nodes WHERE id = $1`, nodeID)
	})

	ownerWS := f.events(f.ownerSess)
	memberWS := f.events(f.memberSess)

	reqKey, _ := http.NewRequest(http.MethodPost, f.ts.URL+"/api/devices/setup-keys", strings.NewReader(`{"access":"personal"}`))
	reqKey.Header.Set("Authorization", "Bearer "+f.ownerSess)
	reqKey.Header.Set("Content-Type", "application/json")
	reqKey.Header.Set(WorkspaceHeader, f.team.ID)
	respKey, err := http.DefaultClient.Do(reqKey)
	if err != nil {
		t.Fatal(err)
	}
	defer respKey.Body.Close()
	if respKey.StatusCode != http.StatusCreated {
		t.Fatalf("create setup key = %d", respKey.StatusCode)
	}
	var sk setupKeyRespWithID
	if err := json.NewDecoder(respKey.Body).Decode(&sk); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]string{"setupKey": sk.Key})
	reqRedeem, _ := http.NewRequest(http.MethodPost, f.ts.URL+"/api/devices/setup-keys/redeem", bytes.NewReader(body))
	reqRedeem.Header.Set("Authorization", "Bearer "+nodeTok)
	reqRedeem.Header.Set("Content-Type", "application/json")
	respRedeem, err := http.DefaultClient.Do(reqRedeem)
	if err != nil {
		t.Fatal(err)
	}
	defer respRedeem.Body.Close()
	if respRedeem.StatusCode != http.StatusOK {
		t.Fatalf("redeem = %d", respRedeem.StatusCode)
	}

	ev := readFrame(t, ownerWS)
	if ev["type"] != "device.pairing" || ev["status"] != setupKeyStatusAlreadyPaired || ev["nodeId"] != nodeID {
		t.Fatalf("owner ws event = %v", ev)
	}
	f.barrier(memberWS, "no-redeem")
}

func TestSetupKeyRedeemLocalMode(t *testing.T) {
	store := openAPITestDB(t)
	cfg := config.Config{
		AuthMode:   "local",
		LocalTrust: "loopback",
		PublicURL:  "http://127.0.0.1:8618",
	}
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	srv := NewServer(Dependencies{
		Config:      cfg,
		DB:          store,
		Auth:        authSvc,
		KV:          kvMem,
		RealtimeHub: realtime.NewHub(store),
		NodeHub:     node.NewNodeHub(db.DefaultWorkspaceID, nil),
	})
	h := srv.Router()

	localReq := func(method, path, bearer string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		req.RemoteAddr = "127.0.0.1:5000"
		req.Host = "127.0.0.1:8618"
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	sk1Rec := localReq(http.MethodPost, "/api/devices/setup-keys", "", map[string]string{"access": "personal"})
	if sk1Rec.Code != http.StatusCreated {
		t.Fatalf("local setup key 1: %d %s", sk1Rec.Code, sk1Rec.Body.String())
	}
	sk1 := decodeBody[setupKeyRespWithID](t, sk1Rec)
	startRec := localReq(http.MethodPost, "/api/devices/pair/start", "", map[string]string{
		"hostname": "local-mbp", "os": "darwin", "arch": "arm64", "name": "Local Mac", "setupKey": sk1.Key,
	})
	if startRec.Code != http.StatusCreated {
		t.Fatalf("local pair/start: %d %s", startRec.Code, startRec.Body.String())
	}
	started := decodeBody[startApprovedResp](t, startRec)
	pollRec := localReq(http.MethodPost, "/api/devices/pair/poll", "", map[string]string{
		"pairingId": started.PairingID, "pollSecret": started.PollSecret,
	})
	if pollRec.Code != http.StatusOK {
		t.Fatalf("local pair/poll: %d %s", pollRec.Code, pollRec.Body.String())
	}
	polled := decodeBody[pollResp](t, pollRec)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM device_setup_keys WHERE id = $1`, sk1.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM device_pairings WHERE id = $1`, started.PairingID)
		_, _ = store.Pool().Exec(c, `DELETE FROM execution_targets WHERE id = $1`, db.DeviceTargetID(polled.NodeID))
		_, _ = store.Pool().Exec(c, `DELETE FROM node_tokens WHERE node_id = $1`, polled.NodeID)
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = $1`, polled.NodeID)
	})

	sk2Rec := localReq(http.MethodPost, "/api/devices/setup-keys", "", map[string]string{"access": "personal"})
	if sk2Rec.Code != http.StatusCreated {
		t.Fatalf("local setup key 2: %d %s", sk2Rec.Code, sk2Rec.Body.String())
	}
	sk2 := decodeBody[setupKeyRespWithID](t, sk2Rec)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM device_setup_keys WHERE id = $1`, sk2.ID)
	})
	redeem := localReq(http.MethodPost, "/api/devices/setup-keys/redeem", polled.Token, map[string]string{"setupKey": sk2.Key})
	if redeem.Code != http.StatusOK {
		t.Fatalf("local redeem: %d %s", redeem.Code, redeem.Body.String())
	}
	status := localReq(http.MethodGet, "/api/devices/setup-keys/"+sk2.ID, "", nil)
	if status.Code != http.StatusOK {
		t.Fatalf("local status: %d %s", status.Code, status.Body.String())
	}
	// Local status check.
	st := decodeBody[setupKeyStatusResp](t, status)
	if st.Status != setupKeyStatusAlreadyPaired || !st.AlreadyPaired || st.NodeID != polled.NodeID {
		t.Fatalf("local resolved status = %+v", st)
	}
}

// TestSetupKeyLegacyKVHonorsSharedLeaseDuringMixedGeneration reproduces H1: an old-generation
// consumer holding kvKey+":lock" (between GetValue and DeleteValue) must block the updated
// consumer from also claiming the same legacy KV grant.
func TestSetupKeyLegacyKVHonorsSharedLeaseDuringMixedGeneration(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	_, _, nodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-h1", "H1 Mac")

	// Seed a legacy KV-only grant (as minted by base 7d06c3fe before 084_device_setup_keys).
	legacyKey := setupKeyPrefix + "legacy_mixed_gen_" + randomHex(8)
	kvKey := setupKeyKV + sha256Hex(legacyKey)
	grant := setupKeyGrant{
		WorkspaceID: f.wsVictim.ID,
		UserID:      f.victim.ID,
		Access:      deviceAccessPrivate,
		ExpiresAt:   time.Now().UTC().Add(10 * time.Minute),
	}
	raw, _ := json.Marshal(grant)
	if err := f.srv.kvValues().SetValue(ctx, kvKey, raw, 10*time.Minute); err != nil {
		t.Fatal(err)
	}

	// Simulate the old binary (7d06c3fe) acquiring the legacy shared lease and reading the grant,
	// paused before DeleteValue.
	leaseTok, err := f.srv.kv.TryLock(ctx, kvKey+":lock", 10*time.Second)
	if err != nil {
		t.Fatalf("old gen TryLock: %v", err)
	}
	defer func() { _ = f.srv.kv.Unlock(context.Background(), kvKey+":lock", leaseTok) }()

	// While old gen holds the lease, BOTH new redeem and new pair/start must fail with 401.
	if rec := f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": legacyKey}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("H1: new redeem bypassed old-gen shared lease: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
		"hostname": "mbp-h1-new", "os": "darwin", "arch": "arm64", "name": "H1 New", "setupKey": legacyKey,
	}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("H1: new pair/start bypassed old-gen shared lease: %d %s", rec.Code, rec.Body.String())
	}

	// Old gen finishes its DeleteValue and unlocks -> grant is gone for everyone.
	if err := f.srv.kvValues().DeleteValue(ctx, kvKey); err != nil {
		t.Fatal(err)
	}
	_ = f.srv.kv.Unlock(ctx, kvKey+":lock", leaseTok)
	if rec := f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": legacyKey}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after old-gen delete, redeem = %d, want 401", rec.Code)
	}
}

// TestSetupKeyRedeemSameAccountVisibilityDenialNeverSwitches reproduces M10: a demoted creator
// excluded from their selected device's member list gets a non-switching denial, never
// 403 setup_key_mismatch.
func TestSetupKeyRedeemSameAccountVisibilityDenialNeverSwitches(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()

	// Promote mate to admin so mate can create a selected device with ONLY mallory invited.
	if _, err := f.store.Pool().Exec(ctx,
		`UPDATE workspace_members SET role = 'admin' WHERE workspace_id = $1 AND user_id = $2`,
		f.wsMallory.ID, f.mate.ID); err != nil {
		t.Fatal(err)
	}
	mateAdminTok, _, _, err := f.authSvc.CreateSessionWithKind(ctx, f.wsMallory.ID, f.mate.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	_, _, selNodeTok := pairDeviceWithSetupKeyAccess(t, f, mateAdminTok, "m10-sel", "M10 Selected", "selected", []string{f.mallory.ID})

	// Demote mate back to member: mate still owns the row & belongs to wsMallory, but is NOT in node_members.
	if _, err := f.store.Pool().Exec(ctx,
		`UPDATE workspace_members SET role = 'member' WHERE workspace_id = $1 AND user_id = $2`,
		f.wsMallory.ID, f.mate.ID); err != nil {
		t.Fatal(err)
	}

	// Mate mints a personal key in wsMallory and tries to redeem it on that device.
	mateKey := decodeBody[setupKeyRespWithID](t, f.do(t, f.mateTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))
	rec := f.do(t, selNodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": mateKey.Key})
	errBody := decodeBody[apiErrorBody](t, rec)
	if rec.Code != http.StatusForbidden || errBody.Code != "device_access_denied" {
		t.Fatalf("M10: demoted creator excluded from selected list got %d %+v, want 403 device_access_denied (never setup_key_mismatch)", rec.Code, errBody)
	}
	// Key stays unconsumed so the user can recover with --force if desired.
	if st := decodeBody[setupKeyStatusResp](t, f.do(t, f.mateTok, "", http.MethodGet, "/api/devices/setup-keys/"+mateKey.ID, nil)); st.Status != setupKeyStatusPending {
		t.Fatalf("M10: key should stay pending after visibility denial, got %+v", st)
	}
}

// TestSetupKeyStatusTransientDBErrorReturnsRetryable503 reproduces M6: a temporary lookup failure
// on a resolved setup key must return HTTP 503 (retryable), never HTTP 200 "expired".
func TestSetupKeyStatusTransientDBErrorReturnsRetryable503(t *testing.T) {
	f := newJWTDeviceFixture(t)
	_, nodeID, nodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-m6", "M6 Mac")
	sk := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))
	if rec := f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": sk.Key}); rec.Code != http.StatusOK {
		t.Fatalf("redeem: %d %s", rec.Code, rec.Body.String())
	}

	// Simulate a transient DB outage on the device lookup while status exists in KV/DB.
	origDB := f.srv.db
	_ = f.srv.writeKVSetupKeyStatus(context.Background(), setupKeyStatus{
		ID:          sk.ID,
		WorkspaceID: f.wsVictim.ID,
		UserID:      f.victim.ID,
		Status:      setupKeyStatusAlreadyPaired,
		NodeID:      nodeID,
		ExpiresAt:   time.Now().UTC().Add(10 * time.Minute),
	}, 10*time.Minute)
	f.srv.db = nil
	// With auth already resolved in context, handleGetSetupKeyStatus must return 503, NOT 200 expired.
	req := httptest.NewRequest(http.MethodGet, "/api/devices/setup-keys/"+sk.ID, nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{
		Kind: auth.PrincipalUser, WorkspaceID: f.wsVictim.ID, UserID: f.victim.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll},
	}))
	recFail := httptest.NewRecorder()
	f.srv.Router().ServeHTTP(recFail, req)
	f.srv.db = origDB

	if recFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("M6: transient device lookup error returned %d %s, want 503 (never 200 expired)", recFail.Code, recFail.Body.String())
	}
	if strings.Contains(recFail.Body.String(), nodeID) || strings.Contains(recFail.Body.String(), "M6 Mac") {
		t.Fatalf("M6: 503 must not leak device data: %s", recFail.Body.String())
	}

	// Subsequent healthy lookup recovers cleanly with 200 already_paired.
	recOK := f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/setup-keys/"+sk.ID, nil)
	if recOK.Code != http.StatusOK {
		t.Fatalf("recovery lookup: %d %s", recOK.Code, recOK.Body.String())
	}
	st := decodeBody[setupKeyStatusResp](t, recOK)
	if st.Status != setupKeyStatusAlreadyPaired || st.NodeID != nodeID || st.Device == nil {
		t.Fatalf("recovery status = %+v", st)
	}
}

// TestSetupKeyHTTPClaimReevaluatesExpiryAfterRowLockWait verifies M8 at the HTTP layer for BOTH
// existing-device redemption and fresh pairing when a DB row lock delays the claim past expiry.
func TestSetupKeyHTTPClaimReevaluatesExpiryAfterRowLockWait(t *testing.T) {
	for _, mode := range []string{"redeem", "pair"} {
		t.Run(mode, func(t *testing.T) {
			f := newJWTDeviceFixture(t)
			ctx := context.Background()
			_, _, nodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-m8-"+mode, "M8 Mac")

			skID := "sk-http-m8-" + mode + "-" + randomHex(4)
			expiresAt := time.Now().UTC().Add(200 * time.Millisecond)
			key, err := f.srv.mintSetupKey(ctx, setupKeyGrant{
				ID:          skID,
				WorkspaceID: f.wsVictim.ID,
				UserID:      f.victim.ID,
				Access:      deviceAccessPrivate,
				ExpiresAt:   expiresAt,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM device_setup_keys WHERE id = $1`, skID)
			})

			// Hold the row lock across expiresAt starting right before the claim call.
			f.srv.setupKeyBeforeClaim = func(context.Context) {
				tx, txErr := f.store.Pool().Begin(context.Background())
				if txErr != nil {
					return
				}
				var locked string
				if err := tx.QueryRow(context.Background(), `SELECT id FROM device_setup_keys WHERE id = $1 FOR UPDATE`, skID).Scan(&locked); err != nil {
					_ = tx.Rollback(context.Background())
					return
				}
				go func() {
					time.Sleep(380 * time.Millisecond)
					_ = tx.Rollback(context.Background())
				}()
			}

			var rec *httptest.ResponseRecorder
			if mode == "redeem" {
				rec = f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": key})
			} else {
				rec = f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
					"hostname": "mbp-m8-late", "os": "darwin", "arch": "arm64", "name": "Late", "setupKey": key,
				})
			}
			if rec.Code != http.StatusUnauthorized || decodeBody[apiErrorBody](t, rec).Code != "invalid_setup_key" {
				t.Fatalf("M8 (%s): claim after row-lock wait past expiry = %d %s, want 401 invalid_setup_key", mode, rec.Code, rec.Body.String())
			}
		})
	}
}

// failingLockKV injects a transient backend error on TryLock (distinct from kv.ErrLockHeld) to verify L4.
type failingLockKV struct {
	*kv.Memory
	failLock atomic.Bool
}

func (f *failingLockKV) TryLock(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if f.failLock.Load() {
		return "", errors.New("redis connection refused")
	}
	return f.Memory.TryLock(ctx, key, ttl)
}

// TestSetupKeyLegacyKVTryLockOutageReturnsRetryable503 reproduces L4: a backend TryLock failure
// on a legacy KV grant must return HTTP 503 (never 401 invalid_setup_key), keep the grant intact,
// and allow a subsequent healthy request to succeed.
func TestSetupKeyLegacyKVTryLockOutageReturnsRetryable503(t *testing.T) {
	for _, mode := range []string{"redeem", "pair"} {
		t.Run(mode, func(t *testing.T) {
			f := newJWTDeviceFixture(t)
			ctx := context.Background()
			flk := &failingLockKV{Memory: kv.NewMemory()}
			f.srv.kv = flk

			_, _, nodeTok := pairDeviceWithSetupKey(t, f, f.victimTok, "mbp-l4-"+mode, "L4 Mac")

			// Seed a legacy KV grant directly in flk.
			legacyKey := setupKeyPrefix + "l4_outage_" + mode + "_" + randomHex(6)
			kvKey := setupKeyKV + sha256Hex(legacyKey)
			raw, _ := json.Marshal(setupKeyGrant{
				WorkspaceID: f.wsVictim.ID,
				UserID:      f.victim.ID,
				Access:      deviceAccessPrivate,
				ExpiresAt:   time.Now().UTC().Add(10 * time.Minute),
			})
			if err := flk.SetValue(ctx, kvKey, raw, 10*time.Minute); err != nil {
				t.Fatal(err)
			}

			// 1. Simulated KV backend outage during TryLock -> must return retryable 503, NOT 401.
			flk.failLock.Store(true)
			var failRec *httptest.ResponseRecorder
			if mode == "redeem" {
				failRec = f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": legacyKey})
			} else {
				failRec = f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
					"hostname": "mbp-l4-new", "os": "darwin", "arch": "arm64", "name": "L4 New", "setupKey": legacyKey,
				})
			}
			if failRec.Code != http.StatusServiceUnavailable {
				t.Fatalf("L4 (%s): transient TryLock backend error returned %d %s, want 503", mode, failRec.Code, failRec.Body.String())
			}
			// Grant must still exist in KV after the transient outage.
			if _, ok, err := flk.GetValue(ctx, kvKey); err != nil || !ok {
				t.Fatalf("L4 (%s): legacy grant should remain intact after 503 (ok=%v err=%v)", mode, ok, err)
			}

			// 2. Store recovers -> subsequent healthy request succeeds cleanly!
			flk.failLock.Store(false)
			var okRec *httptest.ResponseRecorder
			if mode == "redeem" {
				okRec = f.do(t, nodeTok, "", http.MethodPost, "/api/devices/setup-keys/redeem", map[string]string{"setupKey": legacyKey})
				if okRec.Code != http.StatusOK {
					t.Fatalf("L4 (redeem): recovery after outage returned %d %s, want 200", okRec.Code, okRec.Body.String())
				}
			} else {
				okRec = f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", map[string]string{
					"hostname": "mbp-l4-new", "os": "darwin", "arch": "arm64", "name": "L4 New", "setupKey": legacyKey,
				})
				if okRec.Code != http.StatusCreated {
					t.Fatalf("L4 (pair): recovery after outage returned %d %s, want 201", okRec.Code, okRec.Body.String())
				}
			}
		})
	}
}
