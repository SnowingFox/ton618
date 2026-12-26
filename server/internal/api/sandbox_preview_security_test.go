package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

// blockingBlobStore wraps a blobstore.Store to hold Get() reads open for deterministic concurrency testing (M-1).
type blockingBlobStore struct {
	blobstore.Store
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingBlobStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rc, err := b.Store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	b.once.Do(func() {
		close(b.entered)
		<-b.release
	})
	return rc, nil
}

// TestSandboxPreviewPanicAndWS101Headers verifies M-4:
//   - a panic inside a preview handler returns 500 WITH PreviewSandboxCSP + no-store;
//   - a WebSocket 101 Switching Protocols handshake carries PreviewSandboxCSP + no-store.
func TestSandboxPreviewPanicAndWS101Headers(t *testing.T) {
	h := previewSandboxHeadersMiddleware(previewRecoverMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom inside preview")
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sandbox-preview/SomeToken00000000000000000000001", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", rec.Code)
	}
	assertMandatoryPreviewHeaders(t, "panic 500", rec.Header())
}

// TestSandboxPreviewQuotasRateConcurrencyAndCleanup verifies M-1, M-2, M-3, M-4 (WS 101), M-5, and M-6:
//   - atomic per-thread & workspace HTML byte quotas under concurrent create race (M-2);
//   - cascade thread deletion + SweepOrphanPreviewBlobs reclaims orphaned HTML blobs (M-3);
//   - static HTML concurrent stream cap (M-1);
//   - WebSocket 101 mandatory headers (M-4) + real app-data idle timeout despite keepalive Pongs (M-5);
//   - captain turn token CANNOT revoke a controlled crew thread's preview (M-6).
func TestSandboxPreviewQuotasRateConcurrencyAndCleanup(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	innerBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = innerBlobs

	wsUpgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_quota_test",
		Desktop: true,
		PortHandler: func(w http.ResponseWriter, r *http.Request, _ *e2btest.Sandbox, _ int) {
			if strings.HasPrefix(r.URL.Path, "/ws") {
				conn, err := wsUpgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				for {
					mt, msg, err := conn.ReadMessage()
					if err != nil {
						return
					}
					if err := conn.WriteMessage(mt, msg); err != nil {
						return
					}
				}
			}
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

	// 1. M-2: Concurrent creation race against atomic DB quota (MaxActivePerThread=3, MaxWorkspaceHTMLBytes=220).
	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("set cloud thread: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	turnTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, th.ID, "turn-race", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	f.srv.previewLimits = newPreviewLimiter(PreviewQuotas{
		MaxActivePerThread:        3,
		MaxActivePerWorkspace:     10,
		MaxWorkspaceHTMLBytes:     190,
		CreateRateMax:             100,
		CreateRateWindow:          time.Minute,
		MaxConcurrentPerPreview:   1,
		MaxConcurrentPerWorkspace: 4,
		MaxWebSocketsPerPreview:   1,
		WSIdleTimeout:             180 * time.Millisecond,
		WSMaxLifetime:             5 * time.Second,
		WSPingPeriod:              40 * time.Millisecond,
		RevokedRowRetention:       time.Hour,
	})

	t.Run("M-2 atomic concurrent HTML creates cannot bypass byte or count quota", func(t *testing.T) {
		const workers = 8
		var created atomic.Int32
		var quotaErr atomic.Int32
		var wg sync.WaitGroup
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func(idx int) {
				defer wg.Done()
				// Each payload is 80 bytes -> max 2 fit in 190-byte workspace budget!
				html := fmt.Sprintf("<!doctype html><html><body>item-%02d-%s</body></html>", idx, strings.Repeat("x", 32))
				rec := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
					"kind": "html", "filePath": fmt.Sprintf("p%d.html", idx), "html": html, "title": "Race",
				})
				switch rec.Code {
				case http.StatusCreated:
					created.Add(1)
				case http.StatusRequestEntityTooLarge, http.StatusTooManyRequests:
					quotaErr.Add(1)
				default:
					t.Errorf("worker %d unexpected status %d: %s", idx, rec.Code, rec.Body)
				}
			}(i)
		}
		wg.Wait()
		if got := created.Load(); got != 2 {
			t.Fatalf("atomic concurrent creates succeeded = %d, want exactly 2 (190-byte cap)", got)
		}
		if got := quotaErr.Load(); got != workers-2 {
			t.Fatalf("atomic concurrent quota rejections = %d, want %d", got, workers-2)
		}
		cnt, totalBytes, err := f.store.GetWorkspaceSandboxPreviewUsage(ctx, f.teamWS.ID)
		if err != nil || cnt != 2 || totalBytes > 190 {
			t.Fatalf("workspace usage after race = (cnt=%d, bytes=%d, err=%v), want cnt=2 bytes<=190", cnt, totalBytes, err)
		}
	})

	// 2. M-1: Static HTML concurrent HTTP stream cap (hold 1st GET, 2nd gets 429 + PreviewSandboxCSP; OPTIONS passes).
	t.Run("M-1 static HTML enforces concurrent stream cap while OPTIONS stays outside", func(t *testing.T) {
		rows, err := f.store.ListSandboxPreviewsByThread(ctx, th.ID, false)
		if err != nil || len(rows) == 0 {
			t.Fatalf("list html previews: %v", err)
		}
		htmlID := rows[0].ID

		blocker := &blockingBlobStore{Store: innerBlobs, entered: make(chan struct{}), release: make(chan struct{})}
		f.srv.blobs = blocker
		defer func() { f.srv.blobs = innerBlobs }()

		firstDone := make(chan int, 1)
		go func() {
			rec := httptest.NewRecorder()
			f.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+htmlID, nil))
			firstDone <- rec.Code
		}()
		select {
		case <-blocker.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("first HTML GET did not enter blob read")
		}

		// Second concurrent GET hits 429 preview_concurrency_limit WITH PreviewSandboxCSP!
		secondRec := httptest.NewRecorder()
		f.router.ServeHTTP(secondRec, httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+htmlID, nil))
		if secondRec.Code != http.StatusTooManyRequests || !strings.Contains(secondRec.Body.String(), "preview_concurrency_limit") {
			close(blocker.release)
			t.Fatalf("second HTML GET = %d %s, want 429 preview_concurrency_limit", secondRec.Code, secondRec.Body)
		}
		assertMandatoryPreviewHeaders(t, "429 HTML concurrency cap", secondRec.Header())

		// OPTIONS preflight is outside the stream slot and succeeds 204!
		optRec := httptest.NewRecorder()
		f.router.ServeHTTP(optRec, httptest.NewRequest(http.MethodOptions, "/sandbox-preview/"+htmlID, nil))
		if optRec.Code != http.StatusNoContent {
			close(blocker.release)
			t.Fatalf("HTML OPTIONS during cap = %d, want 204", optRec.Code)
		}

		close(blocker.release)
		if code := <-firstDone; code != http.StatusOK {
			t.Fatalf("first held HTML GET = %d, want 200", code)
		}
	})

	// 3. M-4 (WS 101 headers) + M-5 (WS real app-data idle timeout despite keepalive Pongs).
	t.Run("M-4 WS 101 carries PreviewSandboxCSP and M-5 closes keepalive-only idle WS", func(t *testing.T) {
		pRec := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
			"kind": "port", "port": 8787, "title": "WS Idle Test",
		})
		if pRec.Code != http.StatusCreated {
			t.Fatalf("create port preview: %d %s", pRec.Code, pRec.Body)
		}
		var portPrev protocol.SandboxPreview
		_ = json.Unmarshal(pRec.Body.Bytes(), &portPrev)
		f.openToEverybody(portPrev.ID)

		httpSrv := httptest.NewServer(f.router)
		defer httpSrv.Close()
		wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/sandbox-preview/" + portPrev.ID + "/ws"

		// Dial and answer all server Pings automatically (gorilla default PingHandler sends Pong),
		// sending ZERO application data -> must still close within ~180ms idle timeout!
		conn, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": []string{"null"}})
		if err != nil {
			t.Fatalf("dial ws: %v", err)
		}
		defer conn.Close()
		if resp == nil || resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("expected 101 handshake, got %v", resp)
		}
		assertMandatoryPreviewHeaders(t, "WS 101 handshake", resp.Header)

		// Read loop processes Pings (sending Pongs) until the server closes for app-data idle timeout.
		start := time.Now()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, _, rerr := conn.ReadMessage()
		elapsed := time.Since(start)
		if rerr == nil {
			t.Fatal("expected WS connection to close on idle timeout")
		}
		if elapsed > 1500*time.Millisecond {
			t.Fatalf("WS stayed open %v despite 180ms idle timeout (keepalive Pongs kept it alive!)", elapsed)
		}
	})

	// 4. M-6: Captain turn token CANNOT revoke a controlled crew thread's preview!
	t.Run("M-6 captain turn token cannot revoke crew thread preview", func(t *testing.T) {
		captain := f.thread("workspace", true)
		crew, err := f.store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: f.teamWS.ID, TargetID: captain.TargetID, CaptainID: captain.ID,
			CreatedByUserID: f.creator.ID, Visibility: "workspace", Title: "Crew Thread", Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatalf("create crew: %v", err)
		}
		// Give workspace room for one small HTML preview on crew thread.
		f.srv.previewLimits.quotas.MaxWorkspaceHTMLBytes = 10 << 20
		crewTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, crew.ID, "crew-turn", "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		capTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, captain.ID, "cap-turn", "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		cRec := f.do(crewTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
			"kind": "html", "filePath": "crew.html", "html": "<h1>crew</h1>", "title": "Crew HTML",
		})
		if cRec.Code != http.StatusCreated {
			t.Fatalf("crew create preview: %d %s", cRec.Code, cRec.Body)
		}
		var crewPrev protocol.SandboxPreview
		_ = json.Unmarshal(cRec.Body.Bytes(), &crewPrev)

		// Captain turn token MUST get 403 when attempting to delete crew's preview!
		if del := f.do(capTok, f.teamWS.ID, http.MethodDelete, "/api/previews/"+crewPrev.ID, nil); del.Code != http.StatusForbidden {
			t.Fatalf("captain turn token DELETE crew preview = %d %s, want 403", del.Code, del.Body)
		}
		// Crew's own turn token succeeds!
		if del := f.do(crewTok, f.teamWS.ID, http.MethodDelete, "/api/previews/"+crewPrev.ID, nil); del.Code != http.StatusOK {
			t.Fatalf("crew own turn token DELETE = %d %s, want 200", del.Code, del.Body)
		}
	})

	// 5. M-3: Thread SQL ON DELETE CASCADE + SweepOrphanPreviewBlobs reclaims orphaned HTML blobs!
	t.Run("M-3 thread cascade delete orphans are reclaimed by SweepOrphanPreviewBlobs", func(t *testing.T) {
		ephemeral, err := f.store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: f.teamWS.ID, TargetID: th.TargetID,
			CreatedByUserID: f.creator.ID, Visibility: "workspace", Title: "Ephemeral", Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		ephTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, ephemeral.ID, "eph-turn", "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		eRec := f.do(ephTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
			"kind": "html", "filePath": "cascade.html", "html": "<h1>unique-cascade-blob-999</h1>", "title": "Cascade",
		})
		if eRec.Code != http.StatusCreated {
			t.Fatalf("create ephemeral preview: %d %s", eRec.Code, eRec.Body)
		}
		var ephPrev protocol.SandboxPreview
		_ = json.Unmarshal(eRec.Body.Bytes(), &ephPrev)
		row, err := f.store.GetSandboxPreview(ctx, ephPrev.ID)
		if err != nil || row.BlobKey == "" {
			t.Fatalf("GetSandboxPreview: %v", err)
		}
		// Keep an active HTML blob on th to verify sweeper does NOT delete referenced blobs!
		activeRows, _ := f.store.ListSandboxPreviewsByThread(ctx, th.ID, false)
		var keptBlobKey string
		for _, r := range activeRows {
			if r.BlobKey != "" {
				keptBlobKey = r.BlobKey
				break
			}
		}

		// Delete ephemeral thread directly in SQL (ON DELETE CASCADE drops sandbox_previews row).
		if _, err := f.store.Pool().Exec(ctx, `DELETE FROM threads WHERE id = $1`, ephemeral.ID); err != nil {
			t.Fatalf("cascade delete thread: %v", err)
		}
		if exists, _ := innerBlobs.Exists(ctx, row.BlobKey); !exists {
			t.Fatalf("expected blob %s on disk before sweep", row.BlobKey)
		}

		cleaned, err := f.srv.SweepOrphanPreviewBlobs(ctx, 0)
		if err != nil || cleaned < 1 {
			t.Fatalf("SweepOrphanPreviewBlobs = (%d, %v), want >=1 cleaned", cleaned, err)
		}
		if exists, _ := innerBlobs.Exists(ctx, row.BlobKey); exists {
			t.Fatalf("orphaned cascade blob %s still exists after sweep", row.BlobKey)
		}
		if keptBlobKey != "" {
			if exists, _ := innerBlobs.Exists(ctx, keptBlobKey); !exists {
				t.Fatalf("active referenced blob %s was wrongly deleted by sweep!", keptBlobKey)
			}
		}
	})
}
