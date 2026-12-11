package agent37

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// testWebhookSecret is a Standard Webhooks secret: "whsec_" + base64 of the key bytes.
var testWebhookSecret = "whsec_" + base64.StdEncoding.EncodeToString([]byte("agent37-test-webhook-key-32bytes"))

func signedHeaders(t *testing.T, secret, id string, ts int64, body []byte) http.Header {
	t.Helper()
	sig, err := SignWebhook(secret, id, ts, body)
	if err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	h.Set("webhook-id", id)
	h.Set("webhook-timestamp", strconv.FormatInt(ts, 10))
	h.Set("webhook-signature", sig)
	return h
}

func TestVerifyWebhook(t *testing.T) {
	now := time.Unix(1_794_940_800, 0)
	body := []byte(`{"type":"instance.status.updated","timestamp":"2026-11-17T18:40:00.123Z","data":{"id":"ab12cd34ef","status":"failed"}}`)

	h := signedHeaders(t, testWebhookSecret, "msg_1", now.Unix(), body)
	if err := VerifyWebhook(testWebhookSecret, h, body, now); err != nil {
		t.Fatalf("valid: %v", err)
	}
	// Several signatures (key rotation): any v1 match passes.
	h2 := h.Clone()
	h2.Set("webhook-signature", "v1,AAAA v2,zzz "+h.Get("webhook-signature"))
	if err := VerifyWebhook(testWebhookSecret, h2, body, now); err != nil {
		t.Fatalf("multi-signature: %v", err)
	}
	// The body is covered.
	if err := VerifyWebhook(testWebhookSecret, h, append([]byte(nil), append(body, ' ')...), now); !errors.Is(err, ErrWebhookSignature) {
		t.Fatalf("tampered body: %v", err)
	}
	// Another secret fails.
	other := "whsec_" + base64.StdEncoding.EncodeToString([]byte("another-key"))
	if err := VerifyWebhook(other, h, body, now); !errors.Is(err, ErrWebhookSignature) {
		t.Fatalf("wrong secret: %v", err)
	}
	// The id and timestamp are covered.
	h3 := h.Clone()
	h3.Set("webhook-id", "msg_2")
	if err := VerifyWebhook(testWebhookSecret, h3, body, now); !errors.Is(err, ErrWebhookSignature) {
		t.Fatalf("swapped id: %v", err)
	}
	// Stale or future timestamps (> 5 min) are refused even when correctly signed.
	for _, skew := range []time.Duration{-6 * time.Minute, 6 * time.Minute} {
		hs := signedHeaders(t, testWebhookSecret, "msg_1", now.Add(skew).Unix(), body)
		if err := VerifyWebhook(testWebhookSecret, hs, body, now); !errors.Is(err, ErrWebhookStale) {
			t.Fatalf("skew %s: %v", skew, err)
		}
	}
	if err := VerifyWebhook(testWebhookSecret, signedHeaders(t, testWebhookSecret, "msg_1", now.Add(-4*time.Minute).Unix(), body), body, now); err != nil {
		t.Fatalf("within tolerance: %v", err)
	}
	// Missing headers and a missing secret fail.
	if err := VerifyWebhook(testWebhookSecret, http.Header{}, body, now); !errors.Is(err, ErrWebhookSignature) {
		t.Fatalf("no headers: %v", err)
	}
	if err := VerifyWebhook("", h, body, now); err == nil {
		t.Fatal("empty secret must fail")
	}
	if err := VerifyWebhook("whsec_!!!", h, body, now); err == nil {
		t.Fatal("non-base64 secret must fail")
	}
}

func TestParseStatusEvent(t *testing.T) {
	body := []byte(`{"type":"instance.status.updated","timestamp":"2026-11-17T18:40:00.123Z","data":{
		"id":"ab12cd34ef","status":"failed","previous_status":"running",
		"status_reason":{"code":"provisioning_failed","message":"container exited","operation":"restart","at":1794940800},
		"name":"ton618-4f6c0d8e-g3","metadata":{"ton618_machine":"m-1","ton618_gen":"3","ton618_scope":"srv-a"}}}`)
	ev, ok, err := ParseStatusEvent(body)
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if ev.InstanceID != "ab12cd34ef" || ev.Status != "failed" || ev.PreviousStatus != "running" || ev.MachineID != "m-1" ||
		ev.Generation != 3 || ev.Scope != "srv-a" || ev.ReasonCode != "provisioning_failed" || ev.At.IsZero() || !ev.Down() {
		t.Fatalf("event: %+v", ev)
	}
	if r := ev.Reason(); r != "agent37 instance ab12cd34ef failed (was running): provisioning_failed: container exited" {
		t.Fatalf("reason %q", r)
	}
	for status, down := range map[string]bool{"failed": true, "stopped": true, "sleeping": true, "deleted": true, "running": false, "starting": false, "provisioning": false} {
		if (StatusEvent{Status: status}).Down() != down {
			t.Fatalf("Down(%s)", status)
		}
	}
	// First event of a new instance: previous_status null, no metadata.
	ev, ok, err = ParseStatusEvent([]byte(`{"type":"instance.status.updated","timestamp":"x","data":{"id":"z","status":"provisioning","previous_status":null,"status_reason":null,"name":null,"metadata":null}}`))
	if err != nil || !ok || ev.MachineID != "" || ev.PreviousStatus != "" {
		t.Fatalf("first event: %+v %v %v", ev, ok, err)
	}
	// Other event types are ignored; garbage is an error.
	if _, ok, err := ParseStatusEvent([]byte(`{"type":"instance.created","data":{}}`)); ok || err != nil {
		t.Fatalf("other type: %v %v", ok, err)
	}
	if _, _, err := ParseStatusEvent([]byte(`nope`)); err == nil {
		t.Fatal("garbage")
	}
	if _, _, err := ParseStatusEvent([]byte(`{"type":"instance.status.updated","data":{"status":"failed"}}`)); err == nil {
		t.Fatal("event without id")
	}
}
