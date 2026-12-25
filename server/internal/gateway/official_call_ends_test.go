package gateway_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/officialgw"
)

// Every way a paid call can end (TON-490), with the real gateway and ledger. What is booked depends only on what is known at
// the end: the provider's final cost, that it surely cost nothing, or neither. Never on how the bytes came or who waited.

type callEnd struct {
	name     string
	known    string // cost | nothing | "" (nobody knows)
	cost     int64  // what the provider asks
	endpoint string // "" = chat/completions
	json     bool   // not streamed
	reads    func(io.Reader) io.Reader
	leaves   string // when the caller goes: "" | "before the headers" | "at the first byte"
	answer   func(w http.ResponseWriter, r *http.Request, payload string)
}

func inOneRead(r io.Reader) io.Reader {
	b, _ := io.ReadAll(r)
	return bytes.NewReader(b)
}

func send(w http.ResponseWriter, s string) {
	_, _ = io.WriteString(w, s)
	w.(http.Flusher).Flush()
}

func breakOff() { panic(http.ErrAbortHandler) }

func answers(s string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, _ *http.Request, _ string) { send(w, s) }
}

func refuses(status int, body string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		send(w, body)
	}
}

const (
	someText = `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n"
	theCost  = 80_160
)

func callEnds() []callEnd {
	wholeThen := func(end func()) func(http.ResponseWriter, *http.Request, string) {
		return func(w http.ResponseWriter, _ *http.Request, payload string) { send(w, payload); end() }
	}
	return []callEnd{
		{name: "in one read", known: "cost", cost: theCost, reads: inOneRead},
		{name: "byte by byte", known: "cost", cost: theCost, reads: iotest.OneByteReader},
		{name: "JSON in one read", known: "cost", cost: theCost, json: true, reads: inOneRead},
		{name: "JSON byte by byte", known: "cost", cost: theCost, json: true, reads: iotest.OneByteReader},
		{name: "messages", known: "cost", cost: theCost, endpoint: "messages", reads: iotest.HalfReader},
		{name: "messages JSON", known: "cost", cost: theCost, endpoint: "messages", json: true, reads: iotest.HalfReader},
		{name: "responses", known: "cost", cost: theCost, endpoint: "responses", reads: iotest.HalfReader},
		{name: "responses JSON", known: "cost", cost: theCost, endpoint: "responses", json: true, reads: iotest.HalfReader},
		{name: "it cost nothing", known: "cost", cost: 0},
		{name: "it cost more than was held", known: "cost", cost: 170_000},
		{name: "the caller leaves before the headers", known: "cost", cost: theCost, leaves: "before the headers"},
		{name: "the caller leaves at the first byte", known: "cost", cost: theCost, leaves: "at the first byte", reads: iotest.OneByteReader},
		{name: "the caller of a JSON answer leaves", known: "cost", cost: theCost, json: true, leaves: "before the headers"},
		{name: "it breaks off after the cost", known: "cost", cost: theCost, answer: wholeThen(breakOff)},

		{name: "refused: bad request", known: "nothing", answer: refuses(400, `{"error":{"message":"no"}}`)},
		{name: "refused: busy", known: "nothing", answer: refuses(429, `{"error":{"code":429,"message":"slow down"}}`)},
		{name: "refused: no provider could begin", known: "nothing", answer: refuses(502, `{"error":{"code":502,"message":"OpenRouter: x (HTTP 502)"}}`)},
		{name: "refused: magpie got no connection", known: "nothing", answer: refuses(502, `{"error":{"code":null,"message":"OpenRouter: Post \"https://a\": dial tcp 1.2.3.4:443: connect: connection refused"}}`)},
		{name: "refused: nobody listens", known: "nothing"},
		{name: "refused, and the caller has left", known: "nothing", leaves: "before the headers", answer: refuses(429, `{}`)},

		{name: "breaks before the headers", answer: func(http.ResponseWriter, *http.Request, string) { breakOff() }},
		{name: "breaks after the headers", answer: func(w http.ResponseWriter, _ *http.Request, _ string) { send(w, ""); breakOff() }},
		{name: "breaks after the headers of a JSON answer", json: true, answer: func(w http.ResponseWriter, _ *http.Request, _ string) { send(w, ""); breakOff() }},
		{name: "breaks in the text", answer: func(w http.ResponseWriter, _ *http.Request, _ string) { send(w, someText); breakOff() }},
		{name: "breaks in the usage", answer: func(w http.ResponseWriter, _ *http.Request, p string) {
			send(w, p[:strings.Index(p, `"cost"`)])
			breakOff()
		}},
		{name: "breaks in a JSON answer", json: true, answer: func(w http.ResponseWriter, _ *http.Request, p string) { send(w, p[:len(p)-3]); breakOff() }},
		{name: "breaks after the caller has left", leaves: "at the first byte", answer: func(w http.ResponseWriter, _ *http.Request, _ string) { send(w, someText); breakOff() }},
		{name: "ends without a usage", answer: answers(someText + "data: [DONE]\n\n")},
		{name: "ends without a cost", answer: answers(someText + `data: {"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":2000}}` + "\n\n")},
		{name: "the cost is no number", answer: answers(someText + `data: {"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":2000,"cost":"?"}}` + "\n\n")},
		{name: "an error in the answer", answer: answers(someText + `data: {"error":{"message":"connection lost mid-reply"}}` + "\n\ndata: [DONE]\n\n")},
		{name: "magpie lost the provider", answer: refuses(502, `{"error":{"code":null,"message":"OpenRouter: Post \"https://a\": read tcp 1.2.3.4: connection reset by peer"}}`)},
		{name: "out of time before the headers", answer: func(_ http.ResponseWriter, r *http.Request, _ string) { <-r.Context().Done() }},
		{name: "out of time in the text", answer: func(w http.ResponseWriter, r *http.Request, _ string) { send(w, someText); <-r.Context().Done() }},
	}
}

// payload is a complete answer: 2,000 tokens in far more text than that, and the cost where each API puts it.
func (e callEnd) payload() string {
	text, usd := strings.Repeat("example ", 2_000), fmt.Sprintf("%.6f", float64(e.cost)/1e6)
	switch {
	case e.endpoint == "messages" && e.json:
		return fmt.Sprintf(`{"type":"message","content":[{"type":"text","text":%q}],"usage":{"input_tokens":20,"output_tokens":2000,"cost":%s}}`, text, usd)
	case e.endpoint == "messages":
		return fmt.Sprintf("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":20,\"output_tokens\":0}}}\n\n"+
			"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n"+
			"data: {\"type\":\"message_delta\",\"usage\":{\"input_tokens\":20,\"output_tokens\":2000,\"cost\":%s}}\n\ndata: {\"type\":\"message_stop\"}\n\n", text, usd)
	case e.endpoint == "responses" && e.json:
		return fmt.Sprintf(`{"status":"completed","output":[{"content":[{"text":%q}]}],"usage":{"input_tokens":20,"output_tokens":2000,"cost":%s}}`, text, usd)
	case e.endpoint == "responses":
		return fmt.Sprintf("data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n"+
			"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":20,\"output_tokens\":2000,\"cost\":%s}}}\n\n", text, usd)
	case e.json:
		return fmt.Sprintf(`{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":20,"completion_tokens":2000,"cost":%s}}`, text, usd)
	}
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":2000,\"cost\":%s}}\n\ndata: [DONE]\n\n", text, usd)
}

// booked is what the ledger says about a person, their workspace and the service.
type booked struct{ free, credits, service, holds, entries int64 }

func (e *e2e) booked(t *testing.T, user, req string) (b booked) {
	t.Helper()
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT
		(SELECT COALESCE(SUM(micros), 0) FROM model_free_use WHERE user_id = $1)::bigint,
		(SELECT COALESCE(SUM(balance_micros), 0) FROM billing_accounts WHERE workspace_id = $2)::bigint,
		(SELECT COALESCE(SUM(micros), 0) FROM model_free_months)::bigint,
		(SELECT COUNT(*) FROM billing_model_holds WHERE id = $3) + (SELECT COUNT(*) FROM model_free_holds WHERE id = $3),
		(SELECT COUNT(DISTINCT split_part(idempotency_key, '#', 1)) FROM billing_ledger WHERE workspace_id = $2 AND idempotency_key LIKE 'gw:' || $3 || '%')
	`, user, e.ws, req).Scan(&b.free, &b.credits, &b.service, &b.holds, &b.entries); err != nil {
		t.Fatal(err)
	}
	return b
}

// leaver is a caller who is gone: writing to them fails.
type leaver struct {
	*httptest.ResponseRecorder
	leave context.CancelFunc
}

func (l *leaver) Write([]byte) (int, error) { l.leave(); return 0, io.ErrClosedPipe }

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEveryEndOfAPaidCall(t *testing.T) {
	routes, err := officialgw.LoadRoutes("../../../deploy/lighthouse/gateway/routes.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, payer := range []struct {
		name            string
		allowance, left int64 // of the free allowance
		credits         int64
	}{
		{"the allowance pays", 1_000_000, 1_000_000, 0},
		{"credits pay", 1_000_000, 0, 2_000_000},
		{"both pay", 1_000_000, 100, 2_000_000},
		{"a server without an allowance", 0, 0, 2_000_000},
	} {
		for _, end := range callEnds() {
			t.Run(payer.name+"/"+end.name, func(t *testing.T) {
				e := newE2E(t)
				user, req := "free-"+e.ws, "end-"+e.ws
				t.Cleanup(func() {
					_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM model_free_use WHERE user_id = $1`, user)
				})
				if payer.credits > 0 {
					if _, err := e.ledger.TopUp(t.Context(), e.ws, payer.credits, "", billing.Actor{}, ""); err != nil {
						t.Fatal(err)
					}
				}
				e.ledger.SetModelFree(billing.ModelFreeLimits{PersonMicros: payer.allowance, ServiceMicros: 1 << 40, MaxOutputTokens: 16_000})
				if used := payer.allowance - payer.left; used > 0 {
					paidCallUse(t, e, user, used)
				}
				before := e.booked(t, user, req)

				var held int64
				payload := end.payload()
				provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.Copy(io.Discard, r.Body)
					if err := e.store.Pool().QueryRow(context.Background(), `SELECT (SELECT COALESCE(SUM(micros), 0) FROM billing_model_holds WHERE id = $1)::bigint
						+ (SELECT COALESCE(SUM(micros), 0) FROM model_free_holds WHERE id = $1)::bigint`, req).Scan(&held); err != nil {
						t.Error(err)
					}
					w.Header().Set("Content-Type", map[bool]string{true: "application/json", false: "text/event-stream"}[end.json])
					if end.answer == nil {
						send(w, payload)
						return
					}
					end.answer(w, r, payload)
				}))
				defer provider.Close()
				if end.name == "refused: nobody listens" {
					provider.Close()
				}

				ctx, leave := context.WithCancel(t.Context())
				defer leave()
				client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
					if end.leaves == "before the headers" {
						leave()
					}
					resp, err := http.DefaultTransport.RoundTrip(r)
					if err == nil && end.reads != nil {
						resp.Body = struct {
							io.Reader
							io.Closer
						}{end.reads(resp.Body), resp.Body}
					}
					return resp, err
				})}
				limit := time.Minute
				if strings.HasPrefix(end.name, "out of time") {
					limit = 200 * time.Millisecond
				}
				token, key := strings.Repeat("s", 48), []byte(strings.Repeat("f", 48))
				g := officialgw.New(officialgw.Config{MagpieURL: provider.URL, Keys: officialgw.Keys{Shared: "test-only"}, Client: client, ServiceToken: token,
					PrincipalKey: key, Routes: routes, Ledger: &officialgw.HTTPLedger{BaseURL: e.server.URL, Token: token}, AnswerTimeout: limit})
				signed, err := gatewayapi.SignPrincipal(gatewayapi.Principal{WorkspaceID: e.ws, UserID: user, RequestID: req, Tier: gatewayapi.TierShared,
					Expires: time.Now().Add(time.Minute).Unix()}, key)
				if err != nil {
					t.Fatal(err)
				}
				endpoint := end.endpoint
				if endpoint == "" {
					endpoint = "chat/completions"
				}
				body := fmt.Sprintf(`{"model":"openai/gpt-6.3-astra","stream":%t,"max_tokens":4000,"messages":[{"role":"user","content":"A short question"}]}`, !end.json)
				call := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/"+endpoint, strings.NewReader(body))
				call.Header.Set("Authorization", "Bearer "+token)
				call.Header.Set(gatewayapi.PrincipalHeader, signed)
				rec := httptest.NewRecorder()
				var w http.ResponseWriter = rec
				if end.leaves != "" {
					w = &leaver{ResponseRecorder: rec, leave: leave}
				}
				g.Handler().ServeHTTP(w, call)

				after := e.booked(t, user, req)
				got := booked{free: after.free - before.free, credits: before.credits - after.credits, service: after.service - before.service, holds: after.holds, entries: after.entries}
				var want booked
				switch end.known {
				case "cost":
					want.free = min(end.cost, payer.left)
					want.credits, want.service, want.entries = end.cost-want.free, want.free, 1
				case "":
					if held == 0 {
						t.Fatal("nothing was held")
					}
					want.service, want.entries = held, 1
				}
				if got != want {
					t.Errorf("booked %+v, want %+v (held %d)", got, want, held)
				}
				if end.known == "cost" && end.leaves == "" && rec.Body.String() != payload {
					t.Errorf("the caller got %d of %d bytes", rec.Body.Len(), len(payload))
				}
			})
		}
	}
}
