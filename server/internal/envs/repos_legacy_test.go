package envs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TON-187: the setup file moved from .ton618/setup.json to .galaxia/setup.json. A repository
// that only has the pre-rename file is still read; the new path wins when both exist.
func TestFetchSetupFileFallsBackToLegacyPath(t *testing.T) {
	files := map[string]string{
		"/acme/app/main/.ton618/setup.json": `{"format_version":1,"repositories":[],"legacy":true}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	h := &HostRepos{RawBaseURL: srv.URL, HTTP: srv.Client()}

	data, found, err := h.FetchSetupFile(context.Background(), "https://github.com/acme/app", "main")
	if err != nil || !found {
		t.Fatalf("legacy setup file: found=%v err=%v", found, err)
	}
	if string(data) != files["/acme/app/main/.ton618/setup.json"] {
		t.Fatalf("legacy content = %q", data)
	}

	// Once the repository has the new file, it wins.
	files["/acme/app/main/.galaxia/setup.json"] = `{"format_version":1,"repositories":[],"legacy":false}`
	data, found, err = h.FetchSetupFile(context.Background(), "https://github.com/acme/app", "main")
	if err != nil || !found || string(data) != files["/acme/app/main/.galaxia/setup.json"] {
		t.Fatalf("new setup file: %q found=%v err=%v", data, found, err)
	}

	// Neither file: not found, no error.
	delete(files, "/acme/app/main/.galaxia/setup.json")
	delete(files, "/acme/app/main/.ton618/setup.json")
	if _, found, err := h.FetchSetupFile(context.Background(), "https://github.com/acme/app", "main"); err != nil || found {
		t.Fatalf("missing setup file: found=%v err=%v", found, err)
	}
}
