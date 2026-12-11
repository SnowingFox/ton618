package api

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines/providers/agent37"
)

type instanceDownRecorder struct {
	mu    sync.Mutex
	downs []string
}

func (s *instanceDownRecorder) OnInstanceDown(machineID string, generation int64, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.downs = append(s.downs, machineID+"#"+strconv.FormatInt(generation, 10)+" "+reason)
}

func (s *instanceDownRecorder) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.downs...)
}

func TestAgent37Webhook(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("api-test-webhook-key"))
	sink := &instanceDownRecorder{}
	cfg := config.Config{AuthMode: "jwt", Agent37: config.Agent37Config{WebhookSecret: secret}}
	h := NewServer(Dependencies{Config: cfg, InstanceEvents: sink}).Router()

	post := func(body string, ts time.Time, sign string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, agent37WebhookPath, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("webhook-id", "msg_1")
		req.Header.Set("webhook-timestamp", strconv.FormatInt(ts.Unix(), 10))
		sig, err := agent37.SignWebhook(sign, "msg_1", ts.Unix(), []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("webhook-signature", sig)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	event := func(status, machine string) string {
		return `{"type":"instance.status.updated","timestamp":"2026-12-12T00:00:00.000Z","data":{"id":"ab12cd34ef","status":"` + status +
			`","previous_status":"running","status_reason":{"code":"provisioning_failed","message":"container exited"},"name":"x","metadata":{"ton618_machine":"` +
			machine + `","ton618_gen":"4","ton618_scope":"srv-a"}}}`
	}

	// Valid signature (no session, jwt mode): a failed instance of a machine is dispatched.
	if rec := post(event("failed", "m-1"), time.Now(), secret); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"handled":true`) {
		t.Fatalf("valid: %d %s", rec.Code, rec.Body)
	}
	if got := sink.got(); len(got) != 1 || !strings.HasPrefix(got[0], "m-1#4 agent37 instance ab12cd34ef failed") {
		t.Fatalf("dispatch: %v", got)
	}
	// Stopped is dispatched too; running, or an instance ton618 does not own, is acknowledged only.
	post(event("stopped", "m-2"), time.Now(), secret)
	if rec := post(event("running", "m-3"), time.Now(), secret); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"handled":false`) {
		t.Fatalf("running: %d %s", rec.Code, rec.Body)
	}
	post(event("failed", ""), time.Now(), secret)
	if got := sink.got(); len(got) != 2 || !strings.HasPrefix(got[1], "m-2#4") {
		t.Fatalf("dispatch after filters: %v", got)
	}
	// Bad signature and stale timestamp are refused without dispatch.
	other := "whsec_" + base64.StdEncoding.EncodeToString([]byte("someone-else"))
	if rec := post(event("failed", "m-9"), time.Now(), other); rec.Code != 401 || !strings.Contains(rec.Body.String(), "invalid_signature") {
		t.Fatalf("bad signature: %d %s", rec.Code, rec.Body)
	}
	if rec := post(event("failed", "m-9"), time.Now().Add(-10*time.Minute), secret); rec.Code != 401 || !strings.Contains(rec.Body.String(), "stale_webhook") {
		t.Fatalf("stale: %d %s", rec.Code, rec.Body)
	}
	if len(sink.got()) != 2 {
		t.Fatalf("refused events dispatched: %v", sink.got())
	}
	// Other event types are acknowledged and ignored.
	if rec := post(`{"type":"instance.created","data":{}}`, time.Now(), secret); rec.Code != 200 {
		t.Fatalf("other type: %d", rec.Code)
	}

	// Without a secret the route does not exist (and never authenticates anything).
	plain := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt"}, InstanceEvents: sink}).Router()
	req := httptest.NewRequest(http.MethodPost, agent37WebhookPath, strings.NewReader(event("failed", "m-1")))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	plain.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unconfigured route: %d %s", rec.Code, rec.Body)
	}
	// The machine listener never serves it.
	if machinePathAllowed(agent37WebhookPath) {
		t.Fatal("machine listener allows the agent37 webhook")
	}
}
