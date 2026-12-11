package agent37

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// WebhookTolerance is how far a webhook's timestamp may be from now (Standard Webhooks).
const WebhookTolerance = 5 * time.Minute

// EventInstanceStatusUpdated is the only event type agent37 sends today.
const EventInstanceStatusUpdated = "instance.status.updated"

var (
	// ErrWebhookSignature means the webhook signature is missing or does not match the secret.
	ErrWebhookSignature = errors.New("agent37 webhook: signature mismatch")
	// ErrWebhookStale means the webhook timestamp is outside WebhookTolerance (a replay).
	ErrWebhookStale = errors.New("agent37 webhook: timestamp outside the tolerance")
)

// VerifyWebhook checks a Standard Webhooks signature: HMAC-SHA256 over
// "{webhook-id}.{webhook-timestamp}.{body}" keyed with the base64-decoded secret after its
// "whsec_" prefix, matching any "v1,<base64>" entry of the space-separated webhook-signature
// header, with the timestamp within WebhookTolerance of now. body must be the raw request body.
func VerifyWebhook(secret string, h http.Header, body []byte, now time.Time) error {
	key, err := webhookKey(secret)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(h.Get("webhook-id"))
	ts := strings.TrimSpace(h.Get("webhook-timestamp"))
	sigs := strings.TrimSpace(h.Get("webhook-signature"))
	if id == "" || ts == "" || sigs == "" {
		return fmt.Errorf("%w: missing webhook-id, webhook-timestamp or webhook-signature", ErrWebhookSignature)
	}
	secs, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: bad webhook-timestamp", ErrWebhookSignature)
	}
	if d := now.Sub(time.Unix(secs, 0)); d > WebhookTolerance || d < -WebhookTolerance {
		return ErrWebhookStale
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id))
	mac.Write([]byte{'.'})
	mac.Write([]byte(ts))
	mac.Write([]byte{'.'})
	mac.Write(body)
	want := mac.Sum(nil)
	for _, entry := range strings.Fields(sigs) {
		version, sig, ok := strings.Cut(entry, ",")
		if !ok || version != "v1" {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(sig)
		if err != nil {
			continue
		}
		if subtle.ConstantTimeCompare(got, want) == 1 {
			return nil
		}
	}
	return ErrWebhookSignature
}

// SignWebhook returns the webhook-signature header value for body (tests and tooling).
func SignWebhook(secret, id string, ts int64, body []byte) (string, error) {
	key, err := webhookKey(secret)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "%s.%d.", id, ts)
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

func webhookKey(secret string) ([]byte, error) {
	s := strings.TrimPrefix(strings.TrimSpace(secret), "whsec_")
	if s == "" {
		return nil, errors.New("agent37 webhook: no secret configured (TON618_AGENT37_WEBHOOK_SECRET)")
	}
	key, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, errors.New("agent37 webhook: secret is not base64 after whsec_ (TON618_AGENT37_WEBHOOK_SECRET)")
	}
	return key, nil
}

// WebhookEvent is an agent37 webhook body.
type WebhookEvent struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"` // when the status changed (RFC 3339, ms)
	Data      json.RawMessage `json:"data"`
}

// StatusEvent is the data of an instance.status.updated event.
type StatusEvent struct {
	InstanceID     string
	Status         string
	PreviousStatus string
	ReasonCode     string
	ReasonMessage  string
	MachineID      string // metadata.ton618_machine ("" for instances ton618 did not create)
	Generation     int64  // metadata.ton618_gen (0 when absent)
	Scope          string // metadata.ton618_scope
	At             time.Time
}

// ParseStatusEvent decodes an instance.status.updated body. ok is false for other event types
// (agent37 may add some; ignore them).
func ParseStatusEvent(body []byte) (ev StatusEvent, ok bool, err error) {
	var env WebhookEvent
	if err := json.Unmarshal(body, &env); err != nil {
		return StatusEvent{}, false, fmt.Errorf("agent37 webhook: %w", err)
	}
	if env.Type != EventInstanceStatusUpdated {
		return StatusEvent{}, false, nil
	}
	var d struct {
		ID             string         `json:"id"`
		Status         string         `json:"status"`
		PreviousStatus *string        `json:"previous_status"`
		StatusReason   *statusReason  `json:"status_reason"`
		Metadata       map[string]any `json:"metadata"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		return StatusEvent{}, false, fmt.Errorf("agent37 webhook data: %w", err)
	}
	if d.ID == "" || d.Status == "" {
		return StatusEvent{}, false, errors.New("agent37 webhook: event without instance id or status")
	}
	ev = StatusEvent{
		InstanceID: d.ID, Status: d.Status,
		MachineID: metaString(d.Metadata, MetaMachine), Generation: metaInt(d.Metadata, MetaGeneration),
		Scope: metaString(d.Metadata, MetaScope),
	}
	if d.PreviousStatus != nil {
		ev.PreviousStatus = *d.PreviousStatus
	}
	if d.StatusReason != nil {
		ev.ReasonCode, ev.ReasonMessage = d.StatusReason.Code, d.StatusReason.Message
	}
	if t, err := time.Parse(time.RFC3339Nano, env.Timestamp); err == nil {
		ev.At = t
	}
	return ev, true, nil
}

// Down reports whether the event says the instance stopped running: failed, stopped, asleep
// (force-slept for non-payment; ton618's own sleeps happen while the machine is not ready) or
// deleted.
func (e StatusEvent) Down() bool {
	switch e.Status {
	case "failed", "stopped", "sleeping", "deleted":
		return true
	}
	return false
}

// Reason describes the event for the recovery telemetry.
func (e StatusEvent) Reason() string {
	r := "agent37 instance " + e.InstanceID + " " + e.Status
	if e.PreviousStatus != "" {
		r += " (was " + e.PreviousStatus + ")"
	}
	switch {
	case e.ReasonCode != "" && e.ReasonMessage != "":
		r += ": " + e.ReasonCode + ": " + e.ReasonMessage
	case e.ReasonCode != "" || e.ReasonMessage != "":
		r += ": " + e.ReasonCode + e.ReasonMessage
	}
	return r
}
