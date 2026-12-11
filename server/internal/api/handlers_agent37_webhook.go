package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/machines/providers/agent37"
)

// agent37WebhookPath receives agent37's instance.status.updated webhook. It is public (no
// session or API key: agent37 cannot send one) and authenticated by the Standard Webhooks
// signature with TON618_AGENT37_WEBHOOK_SECRET. Register it on agent37 with
// `POST /v1/webhooks {"url": "<TON618_PUBLIC_URL>/api/machines/providers/agent37/webhook"}`.
const agent37WebhookPath = "/api/machines/providers/agent37/webhook"

// mountAgent37Webhook mounts the webhook only when its secret is configured.
func (s *Server) mountAgent37Webhook(api chi.Router) {
	if strings.TrimSpace(s.cfg.Agent37.WebhookSecret) == "" {
		return
	}
	api.Post(strings.TrimPrefix(agent37WebhookPath, "/api"), s.handleAgent37Webhook)
}

// POST /api/machines/providers/agent37/webhook (public; Standard Webhooks signature). An
// instance of a ton618 machine that went down (failed, stopped, force-slept, deleted) is handed
// to the controller, which recovers the machine at once if it is ready and idle. Everything
// else is acknowledged and ignored. agent37 retries a non-2xx answer twice within ~6s and needs
// an answer within 5s, so the handler never waits on the recovery.
func (s *Server) handleAgent37Webhook(w http.ResponseWriter, r *http.Request) {
	secret := strings.TrimSpace(s.cfg.Agent37.WebhookSecret)
	if secret == "" {
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
		return
	}
	body, err := readLimitedBody(r, 256<<10)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "could not read the body")
		return
	}
	if err := agent37.VerifyWebhook(secret, r.Header, body, time.Now()); err != nil {
		code := "invalid_signature"
		if errors.Is(err, agent37.ErrWebhookStale) {
			code = "stale_webhook"
		}
		writeError(w, http.StatusUnauthorized, code, err.Error())
		return
	}
	ev, ok, err := agent37.ParseStatusEvent(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	handled := false
	if ok && ev.Down() && ev.MachineID != "" && s.instanceEvents != nil {
		s.instanceEvents.OnInstanceDown(ev.MachineID, ev.Generation, ev.Reason())
		handled = true
	}
	writeJSON(w, http.StatusOK, map[string]bool{"received": true, "handled": handled})
}
