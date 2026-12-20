package e2b_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
)

// TON-273: e2b.Driver.List must fail closed when an E2B-compatible server ignores the metadata
// query parameter. Sandboxes without metadata, without ton618.scope, with an empty scope, or with
// another server's scope must NEVER pass through to callers like reconcile.killOrphans.
func TestE2BListFailsClosedOnMissingOrMismatchedScope(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v2/sandboxes" {
			// Deliberately ignore ?metadata=... (mimics an E2B-compatible endpoint that ignores it).
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"sandboxID": "sbx_no_meta_field", "state": "running", "startedAt": now},
				{"sandboxID": "sbx_null_meta", "state": "running", "startedAt": now, "metadata": nil},
				{"sandboxID": "sbx_empty_meta", "state": "running", "startedAt": now, "metadata": map[string]string{}},
				{"sandboxID": "sbx_empty_scope", "state": "running", "startedAt": now, "metadata": map[string]string{"ton618.scope": ""}},
				{"sandboxID": "sbx_other_app", "state": "running", "startedAt": now, "metadata": map[string]string{"app": "unrelated"}},
				{"sandboxID": "sbx_other_scope", "state": "running", "startedAt": now, "metadata": map[string]string{"ton618.scope": "other-scope"}},
				{"sandboxID": "sbx_ours", "state": "running", "startedAt": now, "metadata": map[string]string{"ton618.scope": "my-scope", "ton618.sandbox": "sbx_1"}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	d, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL})
	if err != nil {
		t.Fatalf("e2b.New: %v", err)
	}

	got, err := d.List(context.Background(), sandbox.CallMeta{RequestID: "req_list"}, "my-scope")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].Ref != "sbx_ours" {
		t.Fatalf("List(my-scope) = %+v, want only [sbx_ours]", got)
	}

	// Empty scope must fail closed too (never match metadata-less sandboxes).
	emptyGot, err := d.List(context.Background(), sandbox.CallMeta{RequestID: "req_empty"}, "")
	if err != nil {
		t.Fatalf("List empty scope: %v", err)
	}
	if len(emptyGot) != 0 {
		t.Fatalf("List(\"\") = %+v, want empty", emptyGot)
	}
}
