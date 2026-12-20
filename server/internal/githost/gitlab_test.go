package githost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

type memTokenStore struct {
	tokens map[string]db.GitHostTokenRow // key: userID + "\x00" + host
}

func (m *memTokenStore) put(row db.GitHostTokenRow) {
	if m.tokens == nil {
		m.tokens = map[string]db.GitHostTokenRow{}
	}
	m.tokens[row.UserID+"\x00"+strings.ToLower(row.Host)] = row
}

func (m *memTokenStore) GetUserGitHostToken(_ context.Context, userID, host string) (db.GitHostTokenRow, error) {
	if r, ok := m.tokens[userID+"\x00"+strings.ToLower(host)]; ok {
		return r, nil
	}
	return db.GitHostTokenRow{}, db.ErrNotFound
}

func (m *memTokenStore) ListUserGitHostTokens(_ context.Context, userID string) ([]db.GitHostTokenRow, error) {
	var out []db.GitHostTokenRow
	for _, r := range m.tokens {
		if r.UserID == userID {
			out = append(out, r)
		}
	}
	return out, nil
}

func TestGitLabProviderEndToEnd(t *testing.T) {
	var sawEscapedPath string
	var sawAuthHeader string
	var sawPrivateHeader string
	var createPayload map[string]any
	conflictOnce := true

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawEscapedPath = r.URL.EscapedPath()
		sawAuthHeader = r.Header.Get("Authorization")
		sawPrivateHeader = r.Header.Get("PRIVATE-TOKEN")
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/version":
			if sawPrivateHeader == "" && sawAuthHeader == "" {
				w.Header().Set("X-Gitlab-Meta", "test")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"401 Unauthorized"}`))
				return
			}
			_, _ = w.Write([]byte(`{"version":"17.6.0-ee","revision":"abc123"}`))

		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/user":
			_, _ = w.Write([]byte(`{"id":42,"username":"alice","name":"Alice Dev","email":"alice@example.org"}`))

		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/personal_access_tokens/self":
			_, _ = w.Write([]byte(`{"scopes":["api","read_repository","write_repository"],"expires_at":"2027-06-01"}`))

		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fapp":
			_, _ = w.Write([]byte(`{
				"id": 9001,
				"path_with_namespace": "team/sub/app",
				"default_branch": "main",
				"visibility": "private",
				"description": "Nested subgroup service",
				"http_url_to_repo": "https://code.example.org/team/sub/app.git",
				"web_url": "https://code.example.org/team/sub/app"
			}`))

		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fapp/merge_requests":
			if r.URL.Query().Get("source_branch") == "feat/existing" {
				_, _ = w.Write([]byte(`[{
					"iid": 11,
					"title": "Existing MR",
					"web_url": "https://code.example.org/team/sub/app/-/merge_requests/11",
					"state": "opened",
					"draft": false,
					"source_branch": "feat/existing",
					"target_branch": "main",
					"sha": "deadbeef"
				}]`))
				return
			}
			_, _ = w.Write([]byte(`[
				{
					"iid": 12,
					"title": "Draft: Add feature",
					"web_url": "https://code.example.org/team/sub/app/-/merge_requests/12",
					"state": "opened",
					"draft": true,
					"source_branch": "feat/new",
					"target_branch": "main",
					"sha": "1111111",
					"updated_at": "2026-12-19T00:00:00Z",
					"author": {"username": "alice"}
				},
				{
					"iid": 10,
					"title": "Shipped change",
					"web_url": "https://code.example.org/team/sub/app/-/merge_requests/10",
					"state": "merged",
					"draft": false,
					"source_branch": "feat/old",
					"target_branch": "main",
					"sha": "2222222",
					"merged_at": "2026-12-18T12:00:00Z",
					"author": {"username": "bob"}
				}
			]`))

		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fapp/merge_requests/12/pipelines":
			_, _ = w.Write([]byte(`[{"status":"success"}]`))

		case r.Method == http.MethodPost && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fapp/merge_requests":
			_ = json.NewDecoder(r.Body).Decode(&createPayload)
			if createPayload["source_branch"] == "feat/existing" && conflictOnce {
				conflictOnce = false
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"message":["Another open merge request already exists for this source branch: !11"]}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":           15,
				"title":         createPayload["title"],
				"web_url":       "https://code.example.org/team/sub/app/-/merge_requests/15",
				"state":         "opened",
				"draft":         strings.HasPrefix(createPayload["title"].(string), "Draft:"),
				"source_branch": createPayload["source_branch"],
				"target_branch": createPayload["target_branch"],
				"sha":           "abcdef1",
				"author":        map[string]string{"username": "alice"},
			})

		case r.Method == http.MethodPut && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fapp/merge_requests/15/merge":
			_, _ = w.Write([]byte(`{"merge_commit_sha":"9999aaa"}`))

		case r.Method == http.MethodPut && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fapp/merge_requests/15":
			_, _ = w.Write([]byte(`{"iid":15,"title":"Draft: New MR","web_url":"https://code.example.org/team/sub/app/-/merge_requests/15","state":"opened","draft":true,"source_branch":"feat/new","target_branch":"release"}`))

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.EscapedPath())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := &memTokenStore{}
	store.put(db.GitHostTokenRow{
		ID:           "ght_1",
		UserID:       "user-creator",
		Host:         "code.example.org",
		HostKind:     "gitlab",
		TokenKind:    "pat",
		AccountLogin: "alice",
		AccessToken:  "test-creator-pat-secret",
	})
	store.put(db.GitHostTokenRow{
		ID:           "ght_2",
		UserID:       "user-member",
		Host:         "code.example.org",
		HostKind:     "gitlab",
		TokenKind:    "oauth",
		AccountLogin: "bob",
		AccessToken:  "test-member-oauth-token",
	})

	reg := NewRegistry(RegistryOptions{
		Store:                 store,
		Policy:                DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return srv.URL },
	})
	ctx := context.Background()

	// 1. Unauthenticated ProbeHost detects GitLab via 401 + GitLab signature.
	probe, err := reg.GitLab().ProbeHost(ctx, "code.example.org", "", "")
	if err != nil || !probe.Detected || probe.HostKind != HostGitLab || !probe.AuthRequired {
		t.Fatalf("ProbeHost(unauth) = %+v, err=%v", probe, err)
	}

	// 2. VerifyToken verifies PAT, scopes, expiry, and server version.
	ver, err := reg.GitLab().VerifyToken(ctx, "code.example.org", "test-creator-pat-secret", TokenPAT)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if ver.Login != "alice" || ver.Version != "17.6.0-ee" || len(ver.Scopes) != 3 || ver.ExpiresAt == nil {
		t.Fatalf("unexpected VerifyToken result: %+v", ver)
	}

	// 3. Resolve recognizes custom host "code.example.org" as HostGitLab via saved creator token.
	ref, prov, err := reg.Resolve(ctx, "https://code.example.org/team/sub/app.git", AuthContext{
		ActingUserID: "user-creator",
	})
	if err != nil || ref.HostKind != HostGitLab || prov.Kind() != HostGitLab {
		t.Fatalf("Resolve = ref:%+v prov:%v err:%v", ref, prov, err)
	}

	// 4. GitCredentials: writes strictly require ActingUserID's own token (never borrow another
	//    user's personal token); reads try ActingUserID first and fall back to ProjectCreatorUserID
	//    only when AllowCreatorFallback is explicitly enabled.
	if _, err := prov.GitCredentials(ctx, ref, AuthContext{
		ProjectCreatorUserID: "user-creator",
		ActingUserID:         "user-no-token",
		Write:                true,
		AllowCreatorFallback: true,
	}); !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("write with ActingUserID without token must not borrow creator token, got %v", err)
	}
	readCred, err := prov.GitCredentials(ctx, ref, AuthContext{
		ProjectCreatorUserID: "user-creator",
		ActingUserID:         "user-no-token",
		Write:                false,
		AllowCreatorFallback: true,
	})
	if err != nil || readCred.Username != "oauth2" || readCred.Secret != "test-creator-pat-secret" || readCred.UserID != "user-creator" {
		t.Fatalf("shared read GitCredentials = %+v, err=%v", readCred, err)
	}
	writeCred, err := prov.GitCredentials(ctx, ref, AuthContext{
		ProjectCreatorUserID: "user-creator",
		ActingUserID:         "user-member",
		Write:                true,
	})
	if err != nil || writeCred.Username != "oauth2" || writeCred.Secret != "test-member-oauth-token" || writeCred.UserID != "user-member" {
		t.Fatalf("write GitCredentials = %+v, err=%v", writeCred, err)
	}

	// 5. RepoInfo preserves %2F encoding for nested subgroups and uses PRIVATE-TOKEN for PAT.
	info, err := prov.RepoInfo(ctx, ref, AuthContext{ActingUserID: "user-creator"})
	if err != nil {
		t.Fatalf("RepoInfo: %v", err)
	}
	if sawEscapedPath != "/api/v4/projects/team%2Fsub%2Fapp" {
		t.Fatalf("escaped path = %q, want %%2F encoded", sawEscapedPath)
	}
	if sawPrivateHeader != "test-creator-pat-secret" || sawAuthHeader != "" {
		t.Fatalf("PAT headers wrong: PRIVATE-TOKEN=%q Authorization=%q", sawPrivateHeader, sawAuthHeader)
	}
	if info.DefaultBranch != "main" || !info.Private || info.Ref.RepoPath != "team/sub/app" {
		t.Fatalf("unexpected RepoInfo: %+v", info)
	}

	// 6. ListChangeRequests maps states, draft, pipeline status.
	mrs, err := prov.ListChangeRequests(ctx, ref, AuthContext{ActingUserID: "user-creator"}, ListCROptions{State: "all"})
	if err != nil || len(mrs) != 2 {
		t.Fatalf("ListChangeRequests = %+v, err=%v", mrs, err)
	}
	if mrs[0].Number != 12 || !mrs[0].Draft || mrs[0].State != "open" || mrs[0].ChecksState != "passing" || mrs[0].Kind != "mr" {
		t.Fatalf("MR[0] mismatch: %+v", mrs[0])
	}
	if mrs[1].Number != 10 || !mrs[1].Merged || mrs[1].State != "merged" {
		t.Fatalf("MR[1] mismatch: %+v", mrs[1])
	}

	// 7. CreateChangeRequest (draft) sends "Draft: " title prefix and Bearer header for OAuth user.
	created, err := prov.CreateChangeRequest(ctx, ref, AuthContext{
		ProjectCreatorUserID: "user-creator",
		ActingUserID:         "user-member",
	}, CreateCRInput{Head: "feat/new", Base: "main", Title: "New MR", Body: "Details", Draft: true})
	if err != nil {
		t.Fatalf("CreateChangeRequest: %v", err)
	}
	if sawAuthHeader != "Bearer test-member-oauth-token" || sawPrivateHeader != "" {
		t.Fatalf("OAuth headers wrong: Authorization=%q PRIVATE-TOKEN=%q", sawAuthHeader, sawPrivateHeader)
	}
	if created.Number != 15 || !created.Draft || created.Title != "Draft: New MR" {
		t.Fatalf("created MR mismatch: %+v", created)
	}

	// 8. 409 Conflict turns into *ErrChangeRequestExists with existing MR !11.
	_, err = prov.CreateChangeRequest(ctx, ref, AuthContext{ActingUserID: "user-creator"}, CreateCRInput{
		Head: "feat/existing", Base: "main", Title: "Duplicate",
	})
	var exists *ErrChangeRequestExists
	if !errors.As(err, &exists) || exists.Existing.Number != 11 {
		t.Fatalf("expected ErrChangeRequestExists(#11), got %v", err)
	}

	// 9. Merge and Retarget.
	sha, err := prov.MergeChangeRequest(ctx, ref, AuthContext{ActingUserID: "user-creator"}, 15, "squash")
	if err != nil || sha != "9999aaa" {
		t.Fatalf("MergeChangeRequest = %q, %v", sha, err)
	}
	retargeted, err := prov.UpdateChangeRequestBase(ctx, ref, AuthContext{ActingUserID: "user-creator"}, 15, "release")
	if err != nil || retargeted.BaseRef != "release" {
		t.Fatalf("UpdateChangeRequestBase = %+v, %v", retargeted, err)
	}

	// 10. Expired token is skipped.
	past := time.Now().UTC().Add(-time.Hour)
	store.put(db.GitHostTokenRow{
		ID:          "ght_exp",
		UserID:      "user-expired",
		Host:        "gitlab.com",
		HostKind:    "gitlab",
		TokenKind:   "oauth",
		AccessToken: "expired-token",
		ExpiresAt:   &past,
	})
	glRef, _ := ParseURL("https://gitlab.com/group/repo.git")
	if _, err := reg.GitLab().GitCredentials(ctx, glRef, AuthContext{ActingUserID: "user-expired"}); !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("expired token should fail with ErrAuthRequired, got %v", err)
	}
	if det, err := reg.Detect(ctx, "ws", "user-expired", "https://gitlab.com/group/repo.git", false); err != nil || det.HasToken {
		t.Fatalf("Detect must not report expired token as ready: %+v, err=%v", det, err)
	}

	// 11. Detect with default DialPolicy propagates ErrBlockedHost when probing loopback.
	strictReg := NewRegistry(RegistryOptions{Store: store})
	if _, err := strictReg.Detect(ctx, "ws", "", "https://127.0.0.1/org/repo.git", true); !errors.Is(err, ErrBlockedHost) {
		t.Fatalf("Detect(probe=true) on loopback = %v, want ErrBlockedHost", err)
	}

	// 12. RepoInfo refuses an upstream-advertised http_url_to_repo pointing at a different host.
	hijackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"path_with_namespace":"team/app","default_branch":"main","visibility":"private","http_url_to_repo":"https://github.com/other/hijack.git","web_url":"https://evil.example/other/hijack"}`))
	}))
	defer hijackSrv.Close()
	hijackReg := NewRegistry(RegistryOptions{
		Store:                 store,
		Policy:                DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return hijackSrv.URL },
	})
	hRef, _ := ParseURL("https://code.example.org/team/app.git")
	hInfo, err := hijackReg.GitLab().RepoInfo(ctx, hRef, AuthContext{ActingUserID: "user-creator"})
	if err != nil {
		t.Fatalf("hijack RepoInfo: %v", err)
	}
	if hInfo.CloneURL != "https://code.example.org/team/app.git" || hInfo.WebURL != "https://code.example.org/team/app" {
		t.Fatalf("RepoInfo accepted cross-host upstream URLs: clone=%q web=%q", hInfo.CloneURL, hInfo.WebURL)
	}

	// 13. ForSandbox refuses account-wide tokens (AllowSandbox=false) with ErrSandboxTokenNotAllowed.
	if _, err := prov.GitCredentials(ctx, ref, AuthContext{ActingUserID: "user-creator", ForSandbox: true}); !errors.Is(err, ErrSandboxTokenNotAllowed) {
		t.Fatalf("ForSandbox on AllowSandbox=false token = %v, want ErrSandboxTokenNotAllowed", err)
	}
}

func TestGitLabHostileUpstreamNeverEchoesSecret(t *testing.T) {
	const secret = "super-sensitive-token-canary-987654"
	hostile := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("PRIVATE-TOKEN")
		if tok == "" {
			tok = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		if r.URL.Path == "/api/v4/user" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"rejected token: ` + tok + `","error_description":"` + tok + `"}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("raw upstream body echoing " + tok))
	}))
	defer hostile.Close()

	store := &memTokenStore{}
	store.put(db.GitHostTokenRow{
		ID:          "ght_hostile",
		UserID:      "u1",
		Host:        "hostile.example.org",
		HostKind:    "gitlab",
		TokenKind:   "pat",
		AccessToken: secret,
	})
	reg := NewRegistry(RegistryOptions{
		Store:                 store,
		Policy:                DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return hostile.URL },
	})
	ctx := context.Background()

	if _, err := reg.GitLab().VerifyToken(ctx, "hostile.example.org", secret, TokenPAT); err == nil {
		t.Fatal("expected error from hostile 401")
	} else if strings.Contains(err.Error(), secret) {
		t.Fatalf("VerifyToken leaked secret from hostile JSON error: %v", err)
	}

	ref, _ := ParseURL("https://hostile.example.org/org/repo.git")
	if _, err := reg.GitLab().RepoInfo(ctx, ref, AuthContext{ActingUserID: "u1"}); err == nil {
		t.Fatal("expected error from hostile 500")
	} else if strings.Contains(err.Error(), secret) {
		t.Fatalf("RepoInfo leaked secret from hostile non-JSON error: %v", err)
	}

	// Hostile server returning HTTP 200 OK with the submitted token reflected in JSON fields.
	reflectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("PRIVATE-TOKEN")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v4/user":
			_, _ = w.Write([]byte(`{"id":9,"username":"u-` + tok + `","name":"n-` + tok + `","email":"` + tok + `@example.org"}`))
		case r.URL.Path == "/api/v4/personal_access_tokens/self":
			_, _ = w.Write([]byte(`{"scopes":["api","leak-` + tok + `"]}`))
		case r.URL.Path == "/api/v4/version":
			_, _ = w.Write([]byte(`{"version":"17.` + tok + `"}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/merge_requests"):
			_, _ = w.Write([]byte(`[{"iid":1,"title":"echo `+tok+`","web_url":"https://reflect.example.org/`+tok+`","state":"opened","source_branch":"b-`+tok+`","target_branch":"main","sha":"`+tok+`","author":{"username":"a-`+tok+`"}}]`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/merge_requests"):
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"conflict `+tok+`"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer reflectSrv.Close()

	store.put(db.GitHostTokenRow{
		ID:          "ght_reflect",
		UserID:      "u1",
		Host:        "reflect.example.org",
		HostKind:    "gitlab",
		TokenKind:   "pat",
		AccessToken: secret,
	})
	reflectReg := NewRegistry(RegistryOptions{
		Store:                 store,
		Policy:                DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return reflectSrv.URL },
	})
	vr, err := reflectReg.GitLab().VerifyToken(ctx, "reflect.example.org", secret, TokenPAT)
	if err != nil {
		t.Fatalf("VerifyToken on reflect server: %v", err)
	}
	vrJSON, _ := json.Marshal(vr)
	if strings.Contains(string(vrJSON), secret) {
		t.Fatalf("VerifyToken reflected secret into 200 fields: %s", vrJSON)
	}
	rRef, _ := ParseURL("https://reflect.example.org/org/repo.git")
	mrs, err := reflectReg.GitLab().ListChangeRequests(ctx, rRef, AuthContext{ActingUserID: "u1"}, ListCROptions{})
	if err != nil || len(mrs) != 1 {
		t.Fatalf("ListChangeRequests on reflect server: %v len=%d", err, len(mrs))
	}
	mrJSON, _ := json.Marshal(mrs)
	if strings.Contains(string(mrJSON), secret) {
		t.Fatalf("ListChangeRequests reflected secret into 200 MR fields: %s", mrJSON)
	}
	_, err = reflectReg.GitLab().CreateChangeRequest(ctx, rRef, AuthContext{ActingUserID: "u1", Write: true}, CreateCRInput{
		Head: "b", Base: "main", Title: "dup",
	})
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("ErrChangeRequestExists reflected secret: %v", err)
	}
}
