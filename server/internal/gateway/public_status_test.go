package gateway_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// statusFixture is a BYOK route whose provider answers with the status in the model's name, and "Retry-After: 60".
func statusFixture(t *testing.T, baseURL string) (*httptest.Server, *fakeSink) {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_, rest, _ := strings.Cut(string(raw), `"model":"s`)
		status, _ := strconv.Atoi(rest[:3])
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, "the provider's own words for %d", status)
	}))
	t.Cleanup(provider.Close)
	if baseURL == "" {
		baseURL = provider.URL + "/v1"
	}
	sink := &fakeSink{}
	gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{Auth: fakeAuth{"ton_tt_openai": openaiTurn}, Telemetry: sink, Billing: &fakeBilling{}, BYOKClient: &http.Client{},
		Routes: func(context.Context, string, string, string) (gateway.RouteTarget, error) {
			return gateway.RouteTarget{Kind: protocol.RouteKindBYOK, BaseURL: baseURL, APIKey: "sk", Provider: "openai"}, nil
		}})
	r := chi.NewRouter()
	gw.Mount(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, sink
}

func callModel(t *testing.T, srv *httptest.Server, model string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/gateway/r/byok-openai/v1/responses", strings.NewReader(`{"model":"`+model+`","input":"hi"}`))
	req.Header.Set("Authorization", "Bearer ton_tt_openai")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp, readAll(t, resp)
}

// A proxy in front of us replaces some answers and tells agents to wait a minute. Those leave as a 503 without that.
func TestModelErrorsReachTheAgent(t *testing.T) {
	srv, sink := statusFixture(t, "")
	for provider, want := range map[int]struct {
		status int
		retry  string
	}{
		502: {503, ""}, 504: {503, ""}, 520: {503, ""}, 521: {503, ""}, 524: {503, ""}, 530: {503, ""},
		503: {503, "60"}, 429: {429, "60"}, 529: {529, "60"}, 500: {500, "60"}, 400: {400, "60"}, 401: {401, "60"},
	} {
		before := len(sink.requests())
		resp, body := callModel(t, srv, fmt.Sprintf("s%d", provider))
		if resp.StatusCode != want.status || resp.Header.Get("Retry-After") != want.retry || body != fmt.Sprintf("the provider's own words for %d", provider) {
			t.Errorf("%d: got %d, Retry-After %q, %q", provider, resp.StatusCode, resp.Header.Get("Retry-After"), body)
		}
		waitFor(t, func() bool { return len(sink.requests()) > before })
		if got := sink.requests()[before].Status; got != provider {
			t.Errorf("%d was recorded as %d", provider, got)
		}
	}
}

// A model address that nobody answers at: the agent gets the reason, and we record the 502.
func TestDeadModelAddressSaysSo(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	srv, sink := statusFixture(t, gone.URL+"/v1")
	resp, body := callModel(t, srv, "any")
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "" || !strings.Contains(body, "upstream_unavailable") {
		t.Errorf("%d %q %q", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	waitFor(t, func() bool { return len(sink.requests()) == 1 })
	if got := sink.requests()[0].Status; got != http.StatusBadGateway {
		t.Errorf("recorded as %d", got)
	}
}

// The status goes out early and every part of a stream at once, also for callers that ask for a Flusher.
func TestPublicStatusKeepsStreams(t *testing.T) {
	next := make(chan struct{})
	srv := httptest.NewServer(gateway.PublicStatus(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		<-next
		_, _ = io.WriteString(w, "second")
		_ = http.NewResponseController(w).Flush()
	})))
	defer srv.Close()
	defer func() {
		select {
		case <-next:
		default:
			close(next)
		}
	}()
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != "first" {
		t.Fatalf("%q %v", buf, err)
	}
	close(next)
	if rest, err := io.ReadAll(resp.Body); err != nil || string(rest) != "second" || resp.StatusCode != http.StatusOK {
		t.Errorf("%d %q %v", resp.StatusCode, rest, err)
	}
}
