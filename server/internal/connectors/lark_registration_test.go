package connectors

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// fakeAccounts stands in for accounts.feishu.cn or accounts.larksuite.com.
type fakeAccounts struct {
	t   *testing.T
	srv *httptest.Server

	mu     sync.Mutex
	begin  map[string]any
	polls  []fakeReply // consumed in order; the last one repeats
	calls  []fakeCall
	nPolls int
}

type fakeReply struct {
	status int
	body   map[string]any
}

type fakeCall struct {
	action string
	at     time.Time
}

func newFakeAccounts(t *testing.T) *fakeAccounts {
	t.Helper()
	f := &fakeAccounts{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAccounts) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != larkRegistrationPath || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	action := r.Form.Get("action")
	f.calls = append(f.calls, fakeCall{action: action, at: time.Now()})
	var reply fakeReply
	switch action {
	case "begin":
		for k, want := range map[string]string{"archetype": "PersonalAgent", "auth_method": "client_secret", "request_user_info": "open_id"} {
			if got := r.Form.Get(k); got != want {
				f.t.Errorf("begin %s=%q, want %q", k, got, want)
			}
		}
		reply = fakeReply{status: http.StatusOK, body: f.begin}
	case "poll":
		if got := r.Form.Get("device_code"); got != "dc_secret" {
			f.t.Errorf("poll device_code=%q", got)
		}
		if len(f.polls) == 0 {
			reply = fakeReply{status: http.StatusBadRequest, body: map[string]any{"error": "authorization_pending"}}
		} else {
			i := f.nPolls
			if i >= len(f.polls) {
				i = len(f.polls) - 1
			}
			reply = f.polls[i]
		}
		f.nPolls++
	default:
		f.t.Errorf("unexpected action %q", action)
		reply = fakeReply{status: http.StatusBadRequest, body: map[string]any{"error": "invalid_request"}}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(reply.status)
	_ = json.NewEncoder(w).Encode(reply.body)
}

func (f *fakeAccounts) script(begin map[string]any, polls ...fakeReply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.begin = begin
	f.polls = polls
}

func (f *fakeAccounts) pollTimes() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []time.Time
	for _, c := range f.calls {
		if c.action == "poll" {
			out = append(out, c.at)
		}
	}
	return out
}

func pending() fakeReply {
	return fakeReply{status: http.StatusBadRequest, body: map[string]any{"error": "authorization_pending"}}
}

func beginReply(interval, expires int) map[string]any {
	return map[string]any{
		"device_code":               "dc_secret",
		"verification_uri_complete": "https://open.feishu.cn/page/launcher?user_code=ABCD-EFGH",
		"user_code":                 "ABCD-EFGH",
		"interval":                  interval,
		"expires_in":                expires,
	}
}

// regLarkAPI is the BotInfo check made with the freshly minted credentials.
type regLarkAPI struct {
	NopLarkAPI
	mu    sync.Mutex
	cfgs  []protocol.LarkConnectorConfig
	fails int // first N BotInfo calls fail
	err   error
}

func (a *regLarkAPI) factory(cfg protocol.LarkConnectorConfig) LarkAPI {
	a.mu.Lock()
	a.cfgs = append(a.cfgs, cfg)
	a.mu.Unlock()
	return a
}

func (a *regLarkAPI) BotInfo(context.Context) (LarkBot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return LarkBot{}, a.err
	}
	if a.fails > 0 {
		a.fails--
		return LarkBot{}, errors.New("app not ready")
	}
	return LarkBot{OpenID: "ou_bot", Name: "Atlas · Galaxia"}, nil
}

const testUnit = 10 * time.Millisecond

func newTestRegistrar(feishu, lark *fakeAccounts, api *regLarkAPI) *LarkRegistrar {
	larkURL := ""
	if lark != nil {
		larkURL = lark.srv.URL
	}
	return NewLarkRegistrar(LarkRegistrarConfig{
		Client: NewLarkRegistrationClient(LarkRegistrationClientConfig{
			FeishuDomain: feishu.srv.URL,
			LarkDomain:   larkURL,
			TimeUnit:     testUnit,
		}),
		NewLarkAPI:        api.factory,
		Logger:            log.New(io.Discard, "", 0),
		BotInfoRetryDelay: time.Millisecond,
	})
}

type finishRecorder struct {
	mu  sync.Mutex
	got []LarkRegistrationResult
	err error
}

func (f *finishRecorder) finish(_ context.Context, res LarkRegistrationResult) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, res)
	if f.err != nil {
		return "", f.err
	}
	return "conn_1", nil
}

func waitTerminal(t *testing.T, r *LarkRegistrar, id string) LarkRegistrationView {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v, ok := r.Get(id, "ws1", "u1")
		if !ok {
			t.Fatalf("session %s vanished", id)
		}
		if v.Status != LarkRegStatusPending {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("session %s never finished", id)
	return LarkRegistrationView{}
}

func TestLarkRegistrationBeginDecoratesQRURL(t *testing.T) {
	feishu := newFakeAccounts(t)
	feishu.script(map[string]any{
		"device_code":               "dc_secret",
		"verification_uri_complete": "https://open.feishu.cn/page/launcher?user_code=ABCD-EFGH",
		"interval":                  0,
		"expire_in":                 120, // SDK spelling, no expires_in
	})
	c := NewLarkRegistrationClient(LarkRegistrationClientConfig{FeishuDomain: feishu.srv.URL + "/"})
	b, err := c.Begin(context.Background(), "", LarkBotNamePreset("Atlas"))
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if b.Region != LarkRegionFeishu || b.Domain != feishu.srv.URL || b.DeviceCode != "dc_secret" {
		t.Fatalf("begin result %+v", b)
	}
	if b.Interval != larkRegDefaultIntervalSec*time.Second || b.ExpiresIn != 120*time.Second {
		t.Fatalf("interval %v expires %v", b.Interval, b.ExpiresIn)
	}
	u, err := url.Parse(b.QRURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "open.feishu.cn" || q.Get("user_code") != "ABCD-EFGH" || q.Get("from") != "sdk" || q.Get("tp") != "sdk" ||
		q.Get("source") != "go-sdk/galaxia" || q.Get("name") != "Atlas · Galaxia" {
		t.Fatalf("qr url %s", b.QRURL)
	}
	raw, err := base64.RawURLEncoding.DecodeString(q.Get("addons"))
	if err != nil {
		t.Fatalf("addons not base64url: %v", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("addons not gzip: %v", err)
	}
	body, _ := io.ReadAll(zr)
	var addons struct {
		Scopes struct{ Tenant []string } `json:"scopes"`
		Events struct {
			Items struct{ Tenant []string } `json:"items"`
		} `json:"events"`
	}
	if err := json.Unmarshal(body, &addons); err != nil {
		t.Fatalf("addons json %s: %v", body, err)
	}
	if !strings.Contains(strings.Join(addons.Scopes.Tenant, ","), "im:message:send_as_bot") ||
		len(addons.Events.Items.Tenant) != 1 || addons.Events.Items.Tenant[0] != "im.message.receive_v1" {
		t.Fatalf("addons %s", body)
	}

	// A begin error carries Feishu's error code.
	feishu.script(map[string]any{"error": "invalid_client", "error_description": "nope"})
	if _, err := c.Begin(context.Background(), LarkRegionFeishu, ""); err == nil || !strings.Contains(err.Error(), "invalid_client") {
		t.Fatalf("begin error = %v", err)
	}
}

func TestLarkRegistrationPendingSlowDownBrandSwitchSuccess(t *testing.T) {
	feishu, lark := newFakeAccounts(t), newFakeAccounts(t)
	feishu.script(beginReply(2, 3600),
		pending(),
		fakeReply{status: http.StatusBadRequest, body: map[string]any{"error": "slow_down"}},
		pending(),
		// The scanning user's tenant is on Lark: switch hosts and poll there at once.
		fakeReply{status: http.StatusOK, body: map[string]any{"user_info": map[string]any{"tenant_brand": "lark"}}},
	)
	lark.script(nil,
		fakeReply{status: http.StatusOK, body: map[string]any{
			"client_id": "cli_new", "client_secret": "sec_new", "user_info": map[string]any{"open_id": "ou_installer", "tenant_brand": "lark"},
		}},
	)
	api := &regLarkAPI{fails: 1} // the new app answers on the second try
	r := newTestRegistrar(feishu, lark, api)
	rec := &finishRecorder{}
	v, err := r.Begin(context.Background(), LarkRegistrationRequest{
		WorkspaceID: "ws1", UserID: "u1", BotID: "bot1", Region: LarkRegionFeishu, NamePreset: "Atlas · Galaxia", Finish: rec.finish,
	})
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if v.Status != LarkRegStatusPending || v.QRURL == "" || v.Interval != 2*testUnit || v.Region != LarkRegionFeishu {
		t.Fatalf("begin view %+v", v)
	}

	done := waitTerminal(t, r, v.ID)
	if done.Status != LarkRegStatusSuccess || done.ConnectorID != "conn_1" || done.AppID != "cli_new" ||
		done.Region != LarkRegionLark || done.InstallerOpenID != "ou_installer" || done.BotName != "Atlas · Galaxia" {
		t.Fatalf("final view %+v", done)
	}
	if done.Interval != 2*testUnit+larkRegSlowDownSec*testUnit {
		t.Fatalf("slow_down should add 5 units: interval %v", done.Interval)
	}
	if len(rec.got) != 1 {
		t.Fatalf("finish called %d times", len(rec.got))
	}
	got := rec.got[0]
	if got.AppID != "cli_new" || got.AppSecret != "sec_new" || got.Region != LarkRegionLark || got.InstallerOpenID != "ou_installer" || got.BotOpenID != "ou_bot" {
		t.Fatalf("finish result %+v", got)
	}
	// BotInfo ran against the Lark cloud with the new credentials (retried once).
	if len(api.cfgs) != 1 || api.cfgs[0].Domain != LarkRegionLark || api.cfgs[0].AppID != "cli_new" || api.cfgs[0].AppSecret != "sec_new" {
		t.Fatalf("bot info cfgs %+v", api.cfgs)
	}

	fp, lp := feishu.pollTimes(), lark.pollTimes()
	if len(fp) != 4 || len(lp) != 1 {
		t.Fatalf("polls feishu=%d lark=%d", len(fp), len(lp))
	}
	// After the brand switch the Lark host is polled without waiting a full interval (7 units).
	if gap := lp[0].Sub(fp[3]); gap > 5*testUnit {
		t.Fatalf("lark poll waited %v after the brand switch", gap)
	}
	// After slow_down the wait grows to 7 units.
	if gap := fp[2].Sub(fp[1]); gap < 6*testUnit {
		t.Fatalf("poll after slow_down came after %v", gap)
	}

	// Only the creator (same workspace and user) can read it.
	if _, ok := r.Get(v.ID, "ws1", "someone-else"); ok {
		t.Fatal("another user read the session")
	}
	if _, ok := r.Get(v.ID, "ws2", "u1"); ok {
		t.Fatal("another workspace read the session")
	}
}

func TestLarkRegistrationAccessDenied(t *testing.T) {
	feishu := newFakeAccounts(t)
	feishu.script(beginReply(1, 3600), pending(),
		fakeReply{status: http.StatusBadRequest, body: map[string]any{"error": "access_denied", "error_description": "user denied"}})
	api := &regLarkAPI{}
	r := newTestRegistrar(feishu, nil, api)
	rec := &finishRecorder{}
	v, err := r.Begin(context.Background(), LarkRegistrationRequest{WorkspaceID: "ws1", UserID: "u1", BotID: "b", Finish: rec.finish})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTerminal(t, r, v.ID)
	if done.Status != LarkRegStatusError || done.Reason != LarkRegReasonAccessDenied || len(rec.got) != 0 || len(api.cfgs) != 0 {
		t.Fatalf("denied view %+v, finish calls %d", done, len(rec.got))
	}
}

func TestLarkRegistrationExpired(t *testing.T) {
	t.Run("expired_token", func(t *testing.T) {
		feishu := newFakeAccounts(t)
		feishu.script(beginReply(1, 3600), fakeReply{status: http.StatusBadRequest, body: map[string]any{"error": "expired_token"}})
		r := newTestRegistrar(feishu, nil, &regLarkAPI{})
		v, err := r.Begin(context.Background(), LarkRegistrationRequest{WorkspaceID: "ws1", UserID: "u1", BotID: "b", Finish: (&finishRecorder{}).finish})
		if err != nil {
			t.Fatal(err)
		}
		if done := waitTerminal(t, r, v.ID); done.Status != LarkRegStatusError || done.Reason != LarkRegReasonExpired {
			t.Fatalf("view %+v", done)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		feishu := newFakeAccounts(t)
		feishu.script(beginReply(1, 5)) // always pending; the session runs out after 5 units
		r := newTestRegistrar(feishu, nil, &regLarkAPI{})
		v, err := r.Begin(context.Background(), LarkRegistrationRequest{WorkspaceID: "ws1", UserID: "u1", BotID: "b", Finish: (&finishRecorder{}).finish})
		if err != nil {
			t.Fatal(err)
		}
		if done := waitTerminal(t, r, v.ID); done.Status != LarkRegStatusError || done.Reason != LarkRegReasonExpired {
			t.Fatalf("view %+v", done)
		}
		if n := len(feishu.pollTimes()); n == 0 || n > 6 {
			t.Fatalf("polled %d times in 5 units", n)
		}
	})
}

func TestLarkRegistrationBotInfoFailureAndCancel(t *testing.T) {
	feishu := newFakeAccounts(t)
	feishu.script(beginReply(1, 3600), fakeReply{status: http.StatusOK, body: map[string]any{
		"client_id": "cli_new", "client_secret": "sec_new", "user_info": map[string]any{"open_id": "ou_installer"},
	}})
	api := &regLarkAPI{err: errors.New("app ID or App Secret rejected")}
	r := newTestRegistrar(feishu, nil, api)
	rec := &finishRecorder{}
	v, err := r.Begin(context.Background(), LarkRegistrationRequest{WorkspaceID: "ws1", UserID: "u1", BotID: "b", Finish: rec.finish})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTerminal(t, r, v.ID)
	if done.Status != LarkRegStatusError || done.Reason != LarkRegReasonBotInfoFailed || len(rec.got) != 0 || done.AppID != "cli_new" {
		t.Fatalf("view %+v", done)
	}
	if strings.Contains(done.Message, "sec_new") {
		t.Fatal("message leaked the app secret")
	}

	// Cancel: only the owner may, and the session is gone afterwards.
	feishu.script(beginReply(1, 3600))
	v2, err := r.Begin(context.Background(), LarkRegistrationRequest{WorkspaceID: "ws1", UserID: "u1", BotID: "b", Finish: rec.finish})
	if err != nil {
		t.Fatal(err)
	}
	if r.Cancel(v2.ID, "ws1", "intruder") {
		t.Fatal("another user cancelled the session")
	}
	if !r.Cancel(v2.ID, "ws1", "u1") {
		t.Fatal("owner could not cancel")
	}
	if _, ok := r.Get(v2.ID, "ws1", "u1"); ok {
		t.Fatal("cancelled session still readable")
	}
}

func TestLarkRegistrationNon2xxWithoutJSONIsProtocolError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("action") == "begin" {
			_ = json.NewEncoder(w).Encode(beginReply(1, 3600))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html>blocked by proxy</html>"))
	}))
	t.Cleanup(srv.Close)
	r := NewLarkRegistrar(LarkRegistrarConfig{
		Client:     NewLarkRegistrationClient(LarkRegistrationClientConfig{FeishuDomain: srv.URL, TimeUnit: testUnit}),
		NewLarkAPI: (&regLarkAPI{}).factory,
		Logger:     log.New(io.Discard, "", 0),
	})
	v, err := r.Begin(context.Background(), LarkRegistrationRequest{WorkspaceID: "ws1", UserID: "u1", BotID: "b", Finish: (&finishRecorder{}).finish})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTerminal(t, r, v.ID)
	if done.Status != LarkRegStatusError || done.Reason != LarkRegReasonProtocol || !strings.Contains(done.Message, "http_403") {
		t.Fatalf("view %+v", done)
	}
}

func TestLarkConsoleURLAndNamePreset(t *testing.T) {
	if got := LarkConsoleURL("feishu", "cli_a"); got != "https://open.feishu.cn/app/cli_a" {
		t.Fatal(got)
	}
	if got := LarkConsoleURL("lark", "cli_a"); got != "https://open.larksuite.com/app/cli_a" {
		t.Fatal(got)
	}
	if LarkBotNamePreset("  ") != "Galaxia" || LarkBotNamePreset("Atlas") != "Atlas · Galaxia" {
		t.Fatal("name preset")
	}
}

// OnDone fires exactly once per finished session, after the final status is readable, so the
// API can push connectors.updated and the QR dialog flips without waiting for a poll (TON-72).
func TestLarkRegistrationOnDoneFiresOnceWithFinalStatus(t *testing.T) {
	success := fakeReply{status: http.StatusOK, body: map[string]any{
		"client_id": "cli_new", "client_secret": "sec_new", "user_info": map[string]any{"open_id": "ou_installer"},
	}}
	denied := fakeReply{status: http.StatusBadRequest, body: map[string]any{"error": "access_denied"}}
	expired := fakeReply{status: http.StatusBadRequest, body: map[string]any{"error": "expired_token"}}
	cases := []struct {
		name       string
		reply      fakeReply
		status     string
		reason     string
		wantConnID string
		apiErr     error
	}{
		{"success", success, LarkRegStatusSuccess, "", "conn_1", nil},
		{"denied", denied, LarkRegStatusError, LarkRegReasonAccessDenied, "", nil},
		{"expired", expired, LarkRegStatusError, LarkRegReasonExpired, "", nil},
		{"bot info failed", success, LarkRegStatusError, LarkRegReasonBotInfoFailed, "", errors.New("rejected")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			feishu := newFakeAccounts(t)
			feishu.script(beginReply(1, 3600), pending(), tc.reply)
			r := newTestRegistrar(feishu, nil, &regLarkAPI{err: tc.apiErr})
			var mu sync.Mutex
			var got []LarkRegistrationView
			var readable []LarkRegistrationView
			var id string
			req := LarkRegistrationRequest{WorkspaceID: "ws1", UserID: "u1", BotID: "b", Finish: (&finishRecorder{}).finish}
			req.OnDone = func(v LarkRegistrationView) {
				mu.Lock()
				defer mu.Unlock()
				got = append(got, v)
				if cur, ok := r.Get(id, "ws1", "u1"); ok {
					readable = append(readable, cur)
				}
			}
			v, err := r.Begin(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			id = v.ID
			mu.Unlock()
			waitTerminal(t, r, v.ID)
			deadline := time.Now().Add(2 * time.Second)
			for {
				mu.Lock()
				n := len(got)
				mu.Unlock()
				if n > 0 || time.Now().After(deadline) {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			time.Sleep(20 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if len(got) != 1 {
				t.Fatalf("OnDone fired %d times", len(got))
			}
			if got[0].Status != tc.status || got[0].Reason != tc.reason || got[0].ConnectorID != tc.wantConnID {
				t.Fatalf("OnDone view %+v", got[0])
			}
			if len(readable) != 1 || readable[0].Status != tc.status {
				t.Fatalf("the final status must be readable when OnDone runs: %+v", readable)
			}
		})
	}

	t.Run("cancel does not fire", func(t *testing.T) {
		feishu := newFakeAccounts(t)
		feishu.script(beginReply(1, 3600))
		r := newTestRegistrar(feishu, nil, &regLarkAPI{})
		fired := make(chan struct{}, 1)
		v, err := r.Begin(context.Background(), LarkRegistrationRequest{
			WorkspaceID: "ws1", UserID: "u1", BotID: "b", Finish: (&finishRecorder{}).finish,
			OnDone: func(LarkRegistrationView) { fired <- struct{}{} },
		})
		if err != nil {
			t.Fatal(err)
		}
		r.Cancel(v.ID, "ws1", "u1")
		select {
		case <-fired:
			t.Fatal("OnDone fired for a cancelled session")
		case <-time.After(50 * time.Millisecond):
		}
	})
}
