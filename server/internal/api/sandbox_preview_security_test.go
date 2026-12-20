package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

// TestSandboxPreviewQuotasRateAndConcurrencyCaps verifies M-6:
//   - per-thread active preview count quota -> 429 preview_quota_exceeded;
//   - per-workspace HTML storage byte budget -> 413 preview_storage_quota_exceeded;
//   - per-workspace creation rate limit -> 429 preview_rate_limited;
//   - concurrent proxy stream cap -> 429 preview_concurrency_limit WITH PreviewSandboxCSP.
func TestSandboxPreviewQuotasRateAndConcurrencyCaps(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs

	holdUpstream := make(chan struct{})
	inUpstream := make(chan struct{}, 2)

	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_quota_test",
		Desktop: true,
		PortHandler: func(w http.ResponseWriter, r *http.Request, _ *e2btest.Sandbox, _ int) {
			inUpstream <- struct{}{}
			<-holdUpstream
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("ok"))
		},
	})
	defer e2bSrv.Close()

	svcID := fmt.Sprintf("svc_quota_%d", time.Now().UnixNano())
	drv, err := e2b.New(e2b.Config{
		APIKey: "e2b_quota_test", APIURL: e2bSrv.URL, SandboxURL: e2bSrv.URL,
		Template: "ton618-agent", Desktop: "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "e2b-quota", Provider: "e2b", Enabled: true, Source: "db",
		Config: json.RawMessage(`{}`), APIKey: "e2b_quota_test",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: f.store, Config: cfg, Scope: "quota-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("other service")
				}
				return drv, nil
			},
		},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		NoPrepare: true,
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("set cloud thread: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	turnTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, th.ID, "turn-q", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// Tight test budgets to exercise every M-6 cap deterministically.
	f.srv.previewLimits = newPreviewLimiter(PreviewQuotas{
		MaxActivePerThread:        2,
		MaxActivePerWorkspace:     10,
		MaxWorkspaceHTMLBytes:     120,
		CreateRateMax:             4,
		CreateRateWindow:          time.Minute,
		MaxConcurrentPerPreview:   1,
		MaxConcurrentPerWorkspace: 4,
		MaxWebSocketsPerPreview:   1,
		RevokedRowRetention:       time.Hour,
	})

	// 1. HTML workspace byte quota (120 bytes): 80-byte HTML passes, second 80-byte HTML -> 413!
	html80 := "<!doctype html><html><body>" + strings.Repeat("a", 40) + "</body></html>"
	r1 := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
		"kind": "html", "filePath": "a.html", "html": html80, "title": "A",
	})
	if r1.Code != http.StatusCreated {
		t.Fatalf("first HTML preview = %d %s", r1.Code, r1.Body)
	}
	r2 := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
		"kind": "html", "filePath": "b.html", "html": html80, "title": "B",
	})
	if r2.Code != http.StatusRequestEntityTooLarge || !strings.Contains(r2.Body.String(), "preview_storage_quota_exceeded") {
		t.Fatalf("byte quota breach = %d %s, want 413 preview_storage_quota_exceeded", r2.Code, r2.Body)
	}

	// 2. Per-thread active count quota (2): port preview takes slot #2, slot #3 -> 429 preview_quota_exceeded!
	pRec := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
		"kind": "port", "port": 8787, "title": "Live Port",
	})
	if pRec.Code != http.StatusCreated {
		t.Fatalf("port preview = %d %s", pRec.Code, pRec.Body)
	}
	var portPrev protocol.SandboxPreview
	_ = json.Unmarshal(pRec.Body.Bytes(), &portPrev)

	r3 := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
		"kind": "port", "port": 8080, "title": "Over Quota",
	})
	if r3.Code != http.StatusTooManyRequests || !strings.Contains(r3.Body.String(), "preview_quota_exceeded") {
		t.Fatalf("thread count quota breach = %d %s, want 429 preview_quota_exceeded", r3.Code, r3.Body)
	}

	// 3. Per-workspace creation rate limit (4 in window): 5th attempt -> 429 preview_rate_limited!
	r4 := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
		"kind": "port", "port": 8081, "title": "Rate Limited",
	})
	if r4.Code != http.StatusTooManyRequests || !strings.Contains(r4.Body.String(), "preview_rate_limited") {
		t.Fatalf("rate limit breach = %d %s, want 429 preview_rate_limited", r4.Code, r4.Body)
	}

	// 4. Concurrent proxy stream cap (1 per preview): hold 1st request in upstream, 2nd gets 429 + PreviewSandboxCSP!
	doneFirst := make(chan int, 1)
	go func() {
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPrev.ID+"/", nil))
		doneFirst <- resp.Code
	}()
	select {
	case <-inUpstream:
	case <-time.After(5 * time.Second):
		t.Fatal("first proxy request did not reach upstream")
	}

	secondResp := httptest.NewRecorder()
	f.router.ServeHTTP(secondResp, httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPrev.ID+"/", nil))
	close(holdUpstream)
	if secondResp.Code != http.StatusTooManyRequests || !strings.Contains(secondResp.Body.String(), "preview_concurrency_limit") {
		t.Fatalf("concurrency cap breach = %d %s, want 429 preview_concurrency_limit", secondResp.Code, secondResp.Body)
	}
	assertMandatoryPreviewHeaders(t, "429 concurrency cap", secondResp.Header())

	if code := <-doneFirst; code != http.StatusOK {
		t.Fatalf("first held proxy request = %d, want 200", code)
	}
}
