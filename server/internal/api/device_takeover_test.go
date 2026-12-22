package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// TON-367: the rules for giving a computer an existing device id, one test per rule. Other owner,
// other workspace, revoked and expired tokens and removed devices are also in
// TestPairingAgainWithoutProofIsANewDevice.

func (f *jwtDeviceFixture) waitTokenRevoked(t *testing.T, token string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !f.tokenRevoked(t, token); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the token was never revoked")
		}
	}
}

// A token nobody used for 30 days proves nothing; one used a moment earlier still does.
func TestTakeoverRefusedAfter30DaysUnused(t *testing.T) {
	f := newJWTDeviceFixture(t)
	for _, tc := range []struct {
		name    string
		lastUse time.Duration
		kept    bool
	}{{"30 days and a minute", 30*24*time.Hour + time.Minute, false}, {"30 days less an hour", 30*24*time.Hour - time.Hour, true}} {
		first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
		row, err := f.store.GetNodeTokenBySecretHash(context.Background(), auth.HashSecret(first.Token))
		if err != nil {
			t.Fatal(err)
		}
		if err := f.store.TouchNodeToken(context.Background(), row.ID, time.Now().Add(-tc.lastUse)); err != nil {
			t.Fatal(err)
		}
		again := f.pairAgain(t, repairInput{as: f.victimTok, proof: true, previous: []string{first.Token}})
		if (again.NodeID == first.NodeID) != tc.kept {
			t.Errorf("%s: kept the device = %v, want %v", tc.name, again.NodeID == first.NodeID, tc.kept)
		}
	}
}

// The same pair/start sent twice. With a setup key the second is refused (single use). With a code
// both wait, and once the first one's token is in use the second can no longer take the device.
func TestTakeoverRequestSentTwice(t *testing.T) {
	f := newJWTDeviceFixture(t)
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	key := decodeBody[setupKeyRespWithID](t, f.do(t, f.victimTok, "", http.MethodPost, "/api/devices/setup-keys", map[string]any{"access": "personal"}))
	body := map[string]any{"hostname": "rv121-mac", "os": "darwin", "arch": "arm64", "deviceProof": true, "previousTokens": []string{first.Token}, "setupKey": key.Key}
	started := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", body)
	if started.Code != http.StatusCreated {
		t.Fatalf("pair/start: %d %s", started.Code, started.Body)
	}
	if rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/start", body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("the same request again: %d %s, want 401", rec.Code, rec.Body)
	}
	second := f.claimPairing(t, decodeBody[startResp](t, started), key.ID)
	if second.NodeID != first.NodeID {
		t.Fatal("the first request lost the device")
	}

	in := repairInput{as: f.victimTok, proof: true, previous: []string{second.Token}, byCode: true}
	one, _ := f.startPairing(t, in)
	two, _ := f.startPairing(t, in)
	if rec := f.approve(t, f.victimTok, one, "personal", "", first.NodeID); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	if rec := f.approve(t, f.victimTok, one, "personal", "", first.NodeID); rec.Code != http.StatusConflict {
		t.Fatalf("approving the same pairing twice: %d %s, want 409", rec.Code, rec.Body)
	}
	winner := f.claimPairing(t, one, "")
	if rec := f.do(t, "", "", http.MethodPost, "/api/devices/pair/poll", map[string]string{"pairingId": one.PairingID, "pollSecret": one.PollSecret}); strings.Contains(rec.Body.String(), "ton_nt_") {
		t.Fatal("a second poll handed out a token again")
	}
	if err := f.useToken(t, winner.Token); err != nil {
		t.Fatal(err)
	}
	f.waitTokenRevoked(t, second.Token)
	if rec := f.approve(t, f.victimTok, two, "personal", "", first.NodeID); rec.Code != http.StatusConflict || decodeBody[confirmBody](t, rec).Code != "device_changed" {
		t.Fatalf("the copy of the request took the device: %d %s", rec.Code, rec.Body)
	}
	if rec := f.approve(t, f.victimTok, two, "personal", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("approve the copy as a new device: %d %s", rec.Code, rec.Body)
	}
	if got := f.claimPairing(t, two, ""); got.NodeID == first.NodeID || got.Reconnected {
		t.Fatal("the copy of the request got the device")
	}
	if f.useToken(t, winner.Token) != nil {
		t.Fatal("the copy disturbed the winner's token")
	}
}

// Two pairings with the same proof approved at the same time: one device, and once both tokens
// were tried only one is left.
func TestTakeoverByTwoPairingsAtOnce(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	in := repairInput{as: f.victimTok, proof: true, previous: []string{first.Token}, byCode: true}
	var started [2]startResp
	for i := range started {
		started[i], _ = f.startPairing(t, in)
	}
	var codes [2]int
	var wg sync.WaitGroup
	for i := range started {
		wg.Go(func() { codes[i] = f.approve(t, f.victimTok, started[i], "personal", "", first.NodeID).Code })
	}
	wg.Wait()
	var tokens []string
	for i, code := range codes {
		if code == http.StatusConflict {
			continue // lost the race: nothing was approved
		}
		if code != http.StatusOK {
			t.Fatalf("approve: %v", codes)
		}
		got := f.claimPairing(t, started[i], "")
		if got.NodeID != first.NodeID {
			t.Fatalf("a second device %s was made", got.NodeID)
		}
		tokens = append(tokens, got.Token)
	}
	if len(tokens) == 0 {
		t.Fatalf("both approvals failed: %v", codes)
	}
	for _, tok := range tokens {
		row, _ := f.store.GetNodeTokenBySecretHash(ctx, auth.HashSecret(tok))
		if err := f.store.TouchNodeToken(ctx, row.ID, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	live := 0
	for _, tok := range append(tokens, first.Token) {
		if !f.tokenRevoked(t, tok) {
			live++
		}
	}
	if live != 1 {
		t.Fatalf("%d tokens of the device still work, want 1", live)
	}
}

// A config copied to a second computer: the approver sees both host names before anything
// happens. Once approved, the first computer loses its connection and its token, also for a
// server that restarted, and can't take the device back with it.
func TestTakeoverByACopiedConfig(t *testing.T) {
	f := newJWTDeviceFixture(t)
	hub := f.srv.nodeHub
	hub.SetAuthenticator(f.authSvc.NodeAuthenticator())
	ts := httptest.NewServer(f.router)
	defer ts.Close()
	connect := func(nodeID, token string) (*node.DaemonClient, <-chan error) {
		c := node.NewDaemonClient(node.DaemonConfig{ServerWSURL: "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes", NodeID: nodeID, Kind: "device", Version: "test", Token: token, Logger: discardLogger()})
		done := make(chan error, 1)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go func() { done <- c.RunOnce(ctx) }()
		return c, done
	}
	waitConnected := func(c *node.DaemonClient) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !c.Connected(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the daemon never connected")
			}
		}
	}

	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true, host: "rv121-first"})
	original, dropped := connect(first.NodeID, first.Token)
	waitConnected(original)

	started, _ := f.startPairing(t, repairInput{as: f.victimTok, proof: true, host: "rv121-second", previous: []string{first.Token}, byCode: true})
	rec := f.approve(t, f.victimTok, started, "personal", "", "")
	asked := decodeBody[confirmBody](t, rec)
	if rec.Code != http.StatusConflict || asked.Code != "confirm_earlier_device" || asked.EarlierDevice.NodeID != first.NodeID ||
		asked.EarlierDevice.Hostname != "rv121-first" || asked.Hostname != "rv121-second" ||
		!strings.Contains(asked.Message, "rv121-first") || !strings.Contains(asked.Message, "rv121-second") {
		t.Fatalf("approve: %d %+v, want both host names", rec.Code, asked)
	}
	if p, _ := f.store.GetDevicePairing(context.Background(), started.PairingID); p.Status != db.PairingPending || !original.Connected() {
		t.Fatal("something happened before the approver confirmed")
	}
	if rec := f.approve(t, f.victimTok, started, "personal", "", first.NodeID); rec.Code != http.StatusOK {
		t.Fatalf("confirmed approve: %d %s", rec.Code, rec.Body)
	}
	second := f.claimPairing(t, started, "")
	copied, _ := connect(second.NodeID, second.Token)
	waitConnected(copied)
	select {
	case <-dropped:
	case <-time.After(5 * time.Second):
		t.Fatal("the first computer kept its connection")
	}
	f.waitTokenRevoked(t, first.Token)
	if _, again := connect(first.NodeID, first.Token); <-again == nil {
		t.Fatal("the first computer connected again with its old token")
	}
	if !copied.Connected() {
		t.Fatal("the first computer pushed the second one out")
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	restarted := auth.NewService(f.store, kv.NewMemory(), cfg, auth.Options{})
	if _, err := restarted.ResolveToken(context.Background(), first.Token); err == nil {
		t.Fatal("the old token works again after a server restart")
	}
	if _, err := restarted.ResolveToken(context.Background(), second.Token); err != nil {
		t.Fatalf("the new token doesn't survive a restart: %v", err)
	}
	if back := f.pairAgain(t, repairInput{as: f.victimTok, proof: true, host: "rv121-first", previous: []string{first.Token}}); back.NodeID == first.NodeID {
		t.Fatal("the first computer took the device back with its dead token")
	}
}

// A removed device doesn't come back, also when its removal lands between the question and the
// confirmation; nothing is approved then.
func TestTakeoverOfADeviceRemovedAfterTheQuestion(t *testing.T) {
	f := newJWTDeviceFixture(t)
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	started, _ := f.startPairing(t, repairInput{as: f.victimTok, proof: true, previous: []string{first.Token}, byCode: true})
	if rec := f.approve(t, f.victimTok, started, "personal", "", ""); rec.Code != http.StatusConflict {
		t.Fatalf("approve: %d", rec.Code)
	}
	if rec := f.do(t, f.victimTok, "", http.MethodDelete, "/api/devices/"+first.NodeID, nil); rec.Code != http.StatusOK {
		t.Fatalf("remove: %d", rec.Code)
	}
	if rec := f.approve(t, f.victimTok, started, "personal", "", first.NodeID); rec.Code != http.StatusConflict {
		t.Fatalf("confirming a removed device: %d %s, want 409", rec.Code, rec.Body)
	}
	if dev, _ := f.store.GetPairedDevice(context.Background(), first.NodeID); dev.RevokedAt == nil {
		t.Fatal("the removed device came back")
	}
}

// Someone else who types the code is never told about the device, and can't name it either.
func TestTakeoverQuestionIsOnlyForTheOwner(t *testing.T) {
	f := newJWTDeviceFixture(t)
	first := f.pairAgain(t, repairInput{as: f.victimTok, proof: true})
	in := repairInput{proof: true, previous: []string{first.Token}, byCode: true}
	started, _ := f.startPairing(t, in)
	if rec := f.approve(t, f.malloryTok, started, "personal", "", first.NodeID); rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "earlierDevice") || strings.Contains(rec.Body.String(), "rv121-mac") {
		t.Fatalf("a stranger naming the device: %d %s", rec.Code, rec.Body)
	}
	if rec := f.approve(t, f.malloryTok, started, "personal", "", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), first.NodeID) {
		t.Fatalf("a stranger approving: %d %s, want a new device of theirs", rec.Code, rec.Body)
	}
	if f.tokenRevoked(t, first.Token) {
		t.Fatal("a stranger's approval revoked the owner's token")
	}
}

// The per-address limit answers before anything is looked up: this server has no database, so a
// request that got past the limit says 503.
func TestPairStartLimitRunsBeforeTokenLookups(t *testing.T) {
	h := NewServer(Dependencies{Config: config.Load()}).Router()
	for i := range pairStartPerMinute + 5 {
		want := http.StatusServiceUnavailable
		if i >= pairStartPerMinute {
			want = http.StatusTooManyRequests
		}
		rec := doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]any{"hostname": "x", "deviceProof": true, "previousTokens": []string{auth.NodeTokenPrefix + "guess"}})
		if rec.Code != want {
			t.Fatalf("request %d: %d %s, want %d", i+1, rec.Code, rec.Body, want)
		}
	}
}
