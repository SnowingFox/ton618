package gateway_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type modelAnswer struct {
	thread, turn string
	status       int
	wait         time.Duration
}

// waitFixture is a provider that answers with status and Retry-After: as a member's own route, and as the Official gateway.
func waitFixture(t *testing.T, status int, retryAfter string) (*httptest.Server, func() []modelAnswer) {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(provider.Close)
	var mu sync.Mutex
	var got []modelAnswer
	gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		Auth:       fakeAuth{"ton_tt_openai": openaiTurn, "ton_tt_official": officialTurn, "ton_sk_good": keyPrincipal},
		Billing:    &fakeBilling{},
		BYOKClient: &http.Client{},
		Routes: func(context.Context, string, string, string) (gateway.RouteTarget, error) {
			return gateway.RouteTarget{Kind: protocol.RouteKindBYOK, BaseURL: provider.URL + "/v1", APIKey: "sk", Provider: "openai"}, nil
		},
		OnTurnModelAnswer: func(thread, turn string, status int, wait time.Duration) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, modelAnswer{thread, turn, status, wait})
		},
	})
	gw.SetRemoteOfficial(&gateway.RemoteOfficial{URL: provider.URL, Token: strings.Repeat("t", 48), PrincipalKey: []byte(strings.Repeat("p", 48))})
	r := chi.NewRouter()
	gw.Mount(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, func() []modelAnswer {
		mu.Lock()
		defer mu.Unlock()
		return append([]modelAnswer(nil), got...)
	}
}

func askModel(t *testing.T, srv *httptest.Server, token, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(`{"model":"deepseek/deepseek-v4-pro-0813","messages":[]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp
}

// TON-459: a running turn is told how its model call was answered, and for how long the agent was really asked to wait.
func TestTurnIsToldOfTheProvidersWait(t *testing.T) {
	const byok, official = "/gateway/r/byok-openai/v1/chat/completions", "/gateway/official/v1/chat/completions"
	for _, tc := range []struct {
		name, token, path string
		status            int
		retryAfter        string
		wantTurn          string
		wantWait          time.Duration
	}{
		{"own key, 429", "ton_tt_openai", byok, 429, "600", "tu3", 10 * time.Minute},
		{"own key, 503", "ton_tt_openai", byok, 503, " 45 ", "tu3", 45 * time.Second},
		{"Official", "ton_tt_official", official, 429, "600", "tu1", 10 * time.Minute},
		{"an answer", "ton_tt_openai", byok, 200, "", "tu3", 0},
		{"no wait asked for", "ton_tt_openai", byok, 429, "", "tu3", 0},
		{"not a time", "ton_tt_openai", byok, 429, "1.5", "tu3", 0},
		{"negative", "ton_tt_openai", byok, 429, "-5", "tu3", 0},
		{"absurd", "ton_tt_openai", byok, 429, "9223372036854775807", "tu3", 366 * 24 * time.Hour},
		{"taken away on the way out", "ton_tt_openai", byok, 502, "600", "tu3", 0},
		{"an API key has no turn", "ton_sk_good", official, 429, "600", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, answers := waitFixture(t, tc.status, tc.retryAfter)
			resp := askModel(t, srv, tc.token, tc.path)
			got := answers()
			if tc.wantTurn == "" {
				if len(got) != 0 {
					t.Fatalf("told %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].turn != tc.wantTurn || got[0].status != resp.StatusCode && tc.status != 502 || got[0].wait != tc.wantWait {
				t.Fatalf("told %+v, the agent got %d", got, resp.StatusCode)
			}
			// What the turn shows is what the agent does: no header, no wait.
			if (resp.Header.Get("Retry-After") == "") != (tc.retryAfter == "" || tc.status == 502) {
				t.Errorf("the agent got Retry-After %q", resp.Header.Get("Retry-After"))
			}
		})
	}
}

// The other form of the header is a date.
func TestTurnIsToldOfAWaitUntilADate(t *testing.T) {
	srv, answers := waitFixture(t, 429, time.Now().Add(5*time.Minute).UTC().Format(http.TimeFormat))
	askModel(t, srv, "ton_tt_openai", "/gateway/r/byok-openai/v1/responses")
	if got := answers(); len(got) != 1 || got[0].wait < 4*time.Minute || got[0].wait > 5*time.Minute {
		t.Fatalf("told %+v", got)
	}
	srv, answers = waitFixture(t, 429, time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat))
	askModel(t, srv, "ton_tt_openai", "/gateway/r/byok-openai/v1/responses")
	if got := answers(); len(got) != 1 || got[0].wait != 0 {
		t.Fatalf("a date in the past: told %+v", got)
	}
}

// Listening doesn't hold a stream back: the first words arrive while the provider is still speaking.
func TestModelStreamIsNotHeldBack(t *testing.T) {
	more := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 2 {
			_, _ = io.WriteString(w, "data: "+strconv.Itoa(i)+"\n\n")
			w.(http.Flusher).Flush()
			if i == 0 {
				<-more
			}
		}
	}))
	defer provider.Close()
	gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{Auth: fakeAuth{"ton_tt_openai": openaiTurn}, Billing: &fakeBilling{}, BYOKClient: &http.Client{},
		OnTurnModelAnswer: func(string, string, int, time.Duration) {},
		Routes: func(context.Context, string, string, string) (gateway.RouteTarget, error) {
			return gateway.RouteTarget{Kind: protocol.RouteKindBYOK, BaseURL: provider.URL + "/v1", APIKey: "sk", Provider: "openai"}, nil
		}})
	r := chi.NewRouter()
	gw.Mount(r)
	srv := httptest.NewServer(r)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/gateway/r/byok-openai/v1/responses", strings.NewReader(`{"model":"m","stream":true}`))
	req.Header.Set("Authorization", "Bearer ton_tt_openai")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		close(more)
		t.Fatal(err)
	}
	defer resp.Body.Close()
	first := make([]byte, len("data: 0\n\n"))
	_, err = io.ReadFull(resp.Body, first)
	close(more)
	if err != nil || string(first) != "data: 0\n\n" {
		t.Fatalf("%q %v", first, err)
	}
}
