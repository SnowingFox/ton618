package subscriptions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gofrs/flock"
	"github.com/google/uuid"
)

// ChatGPT is only constructed for the embedded node of a locally hosted installation.
// This store is independent of the server's web sign-ins and of Codex's own login.
type ChatGPT struct {
	dir, issuer, resource string
	http                  *http.Client
}

func LocalChatGPT() (*ChatGPT, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil, errPlan
	}
	return &ChatGPT{filepath.Join(home, ".ton618", "chatgpt"), "https://auth.openai.com", "https://api.openai.com/v1", &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

var (
	errPlan                  = errors.New("Couldn’t verify your ChatGPT plan. Sign in again in Settings > Models.")
	ErrChatGPTSignInRequired = errors.New("ChatGPT access has ended. Sign in again in Settings > Models > ChatGPT.")
	errRefresh               = errors.New("Couldn’t refresh ChatGPT access. Try again later.")
	ErrBackground            = errors.New("ChatGPT background use is off. Turn on Allow background use in Settings > Models > ChatGPT for captains, crew and scheduled tasks.")
	ErrRevoke                = errors.New("Signed out locally. OpenAI revocation wasn’t confirmed. Disconnect TON 618 in ChatGPT Settings.")
)

type PlanModel struct {
	Slug       string `json:"slug"`
	Name       string `json:"display_name"`
	Visibility string `json:"visibility"`
}
type PlanStatus struct {
	Connected  bool
	Background bool
	Models     []PlanModel
}
type planFile struct {
	Host, Client, Subject string
	Access, Refresh       string
	Expires, Earliest     int64
	Background            bool
	Models                []PlanModel
}

func (f *planFile) clearSession() {
	*f = planFile{Host: f.Host, Client: f.Client, Subject: f.Subject}
}

// Lock the whole read/refresh/replace operation, including across overlapping
// server processes. Never hold this lock while the user is in the browser.
func (p *ChatGPT) locked(ctx context.Context, fn func(*planFile) (bool, error)) error {
	if os.MkdirAll(p.dir, 0700) != nil {
		return errPlan
	}
	if info, err := os.Lstat(p.dir); err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errPlan
	}
	lock := flock.New(filepath.Join(p.dir, "session.lock"))
	ok, err := lock.TryLockContext(ctx, 50*time.Millisecond)
	if !ok || err != nil {
		return errPlan
	}
	defer lock.Unlock()
	path := filepath.Join(p.dir, "session.json")
	var f planFile
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		f.Host = "urn:uuid:" + uuid.NewString()
	} else if err != nil || json.Unmarshal(data, &f) != nil || f.Host == "" {
		return errPlan
	}
	write, result := fn(&f)
	if !write {
		return result
	}
	tmp, err := os.CreateTemp(p.dir, ".session-*")
	if err != nil {
		return errPlan
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(f)
	if err == nil {
		err = tmp.Sync()
	}
	if tmp.Close() != nil || err != nil || os.Rename(tmp.Name(), path) != nil {
		return errPlan
	}
	return result
}

func (p *ChatGPT) Status(ctx context.Context) (s PlanStatus, err error) {
	if _, err := os.Stat(filepath.Join(p.dir, "session.json")); errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	err = p.locked(ctx, func(f *planFile) (bool, error) {
		s = PlanStatus{f.Refresh != "", f.Background, f.Models}
		return false, nil
	})
	return
}
func (p *ChatGPT) AllowBackground(ctx context.Context, allow bool) error {
	return p.locked(ctx, func(f *planFile) (bool, error) {
		if f.Refresh == "" {
			return false, errPlan
		}
		f.Background = allow
		return true, nil
	})
}

type planGrant struct {
	Access   string `json:"access_token"`
	Refresh  string `json:"refresh_token"`
	ID       string `json:"id_token"`
	Scope    string `json:"scope"`
	TTL      int64  `json:"expires_in"`
	Earliest int64  `json:"earliest_refresh_at"`
}

// Only explicit terminal refresh errors invalidate a profile. Never interpret
// provider messages, network failures or a bare HTTP status as revocation.
// https://developers.openai.com/siwc/token-sharing-open-source/errors-and-recovery
func unusableRefresh(status int, body io.Reader) bool {
	if status != http.StatusBadRequest && status != http.StatusUnauthorized {
		return false
	}
	var reply struct {
		Error any `json:"error"`
	}
	const limit = 16 << 10
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &reply) != nil {
		return false
	}
	code, _ := reply.Error.(string)
	if detail, ok := reply.Error.(map[string]any); ok {
		code, _ = detail["code"].(string)
	}
	switch code {
	case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused":
		return true
	}
	return false
}

func (p *ChatGPT) request(ctx context.Context, endpoint string, form url.Values, access string, out any) (int, error) {
	var req *http.Request
	var err error
	if form != nil {
		req, err = http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	} else {
		req, err = http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	}
	if err != nil {
		return 0, errPlan
	}
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return 0, errPlan
	}
	defer resp.Body.Close()
	if form.Get("grant_type") == "refresh_token" && resp.StatusCode != http.StatusOK && unusableRefresh(resp.StatusCode, resp.Body) {
		return resp.StatusCode, ErrChatGPTSignInRequired
	}
	if resp.StatusCode != 200 || (out != nil && json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out) != nil) {
		return resp.StatusCode, errPlan
	}
	return resp.StatusCode, nil
}
func (p *ChatGPT) metadata(ctx context.Context) (keys, revoke string, err error) {
	var m struct {
		Issuer string
		Keys   string `json:"jwks_uri"`
		Revoke string `json:"revocation_endpoint"`
	}
	_, err = p.request(ctx, p.issuer+"/.well-known/openid-configuration", nil, "", &m)
	if err != nil || m.Issuer != p.issuer || !strings.HasPrefix(m.Keys, p.issuer+"/") || !strings.HasPrefix(m.Revoke, p.issuer+"/") {
		return "", "", errPlan
	}
	return m.Keys, m.Revoke, nil
}
func (p *ChatGPT) exchange(ctx context.Context, f *planFile, form url.Values) (planGrant, error) {
	form.Set("resource", p.resource)
	form.Set("client_id", f.Client)
	var g planGrant
	_, err := p.request(ctx, p.issuer+"/api/accounts/oauth/token", form, "", &g)
	if err != nil {
		return g, err
	}
	if g.Access == "" || g.Refresh == "" || g.TTL <= 0 {
		return g, errPlan
	}
	if (form.Get("grant_type") == "authorization_code" || g.Scope != "") && !slices.Contains(strings.Fields(g.Scope), "chatgpt.tokens.use.direct") {
		return g, errPlan
	}
	f.Access, f.Refresh, f.Expires, f.Earliest = g.Access, g.Refresh, time.Now().Unix()+g.TTL, g.Earliest
	return g, nil
}

// SignIn publishes only the authorization URL. The callback and PKCE verifier
// never pass through the application API or through the hosted server.
func (p *ChatGPT) SignIn(ctx context.Context, background bool, show func(string)) error {
	var f planFile
	if err := p.locked(ctx, func(saved *planFile) (bool, error) {
		if saved.Refresh != "" {
			return false, errors.New("Disconnect ChatGPT before signing in again.")
		}
		f = *saved
		return true, nil
	}); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errPlan
	}
	redirect := "http://" + listener.Addr().String() + "/auth/callback"
	state, nonce, verifier := rand.Text(), rand.Text(), rand.Text()+rand.Text()
	digest := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {f.Client}, "ext_agent_host_id": {f.Host}, "response_type": {"code"}, "redirect_uri": {redirect},
		"scope": {"openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"}, "resource": {p.resource},
		"state": {state}, "nonce": {nonce}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "code_challenge_method": {"S256"}}
	if f.Client == "" {
		q.Set("client_id", "dynamic_agent_client")
		q.Set("agent_name_hint", "ton618")
	}
	callbacks := make(chan url.Values, 1)
	var once sync.Once
	srv := http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		params := r.URL.Query()
		if r.Method != "GET" || r.Host != listener.Addr().String() || r.URL.Path != "/auth/callback" || subtle.ConstantTimeCompare([]byte(state), []byte(params.Get("state"))) != 1 {
			http.NotFound(w, r)
			return
		}
		once.Do(func() { callbacks <- params })
		fmt.Fprintln(w, "Return to TON 618 to check your sign-in. You can close this tab.")
	})}
	go srv.Serve(listener)
	defer srv.Close()
	show(p.issuer + "/api/accounts/authorize?" + q.Encode())
	select {
	case <-ctx.Done():
		return errPlan
	case params := <-callbacks:
		id := params.Get("client_id")
		if params.Get("error") != "" || params.Get("code") == "" || (f.Client != "" && id != "" && id != f.Client) {
			return errPlan
		}
		if f.Client == "" {
			f.Client = id
		}
		if f.Client == "" || f.Client == "dynamic_agent_client" {
			return errPlan
		}
		keys, _, err := p.metadata(ctx)
		if err != nil {
			return err
		}
		g, err := p.exchange(ctx, &f, url.Values{"grant_type": {"authorization_code"}, "code": {params.Get("code")}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
		if err != nil {
			if g.Refresh != "" {
				f.Refresh = g.Refresh
				_ = p.revoke(context.WithoutCancel(ctx), f)
			}
			return err
		}
		verified := false
		defer func() {
			if !verified {
				p.revoke(context.WithoutCancel(ctx), f)
			}
		}()
		keyset := oidc.NewRemoteKeySet(oidc.ClientContext(ctx, p.http), keys)
		token, err := oidc.NewVerifier(p.issuer, keyset, &oidc.Config{ClientID: f.Client}).Verify(ctx, g.ID)
		if err != nil || token.Nonce != nonce || token.Subject == "" || (f.Subject != "" && f.Subject != token.Subject) {
			return errPlan
		}
		f.Subject, f.Background = token.Subject, background
		var catalog struct {
			Models []PlanModel `json:"models"`
		}
		if _, err := p.request(ctx, p.resource+"/models", nil, f.Access, &catalog); err != nil {
			return err
		}
		for _, m := range catalog.Models {
			if m.Visibility == "list" && m.Slug != "" && m.Name != "" {
				f.Models = append(f.Models, m)
			}
		}
		if len(f.Models) == 0 {
			return errors.New("No models are available on this ChatGPT plan.")
		}
		err = p.locked(ctx, func(saved *planFile) (bool, error) {
			if ctx.Err() != nil || saved.Refresh != "" || saved.Host != f.Host || (saved.Client != "" && saved.Client != f.Client) {
				return false, errPlan
			}
			*saved = f
			return true, nil
		})
		verified = err == nil
		return err
	}
}

func (p *ChatGPT) Access(ctx context.Context, background bool, model string) (access string, err error) {
	err = p.locked(ctx, func(f *planFile) (bool, error) {
		if f.Refresh == "" || !slices.ContainsFunc(f.Models, func(m PlanModel) bool { return m.Slug == model }) {
			return false, errPlan
		}
		if background && !f.Background {
			return false, ErrBackground
		}
		now := time.Now().Unix()
		refresh := now >= f.Expires-120 && now >= f.Earliest
		if refresh {
			if _, err := p.exchange(ctx, f, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {f.Refresh}}); err != nil {
				if errors.Is(err, ErrChatGPTSignInRequired) {
					f.clearSession()
					return true, err
				}
				return false, errRefresh
			}
		}
		if f.Expires <= now {
			return false, errPlan
		}
		access = f.Access
		return refresh, nil
	})
	if err != nil {
		access = ""
	}
	return
}

func (p *ChatGPT) revoke(ctx context.Context, f planFile) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for i := 0; i < 3; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ErrRevoke
			case <-time.After(time.Duration(i) * 300 * time.Millisecond):
			}
		}
		_, endpoint, err := p.metadata(ctx)
		if err != nil {
			continue
		}
		status, err := p.request(ctx, endpoint, url.Values{"token": {f.Refresh}, "token_type_hint": {"refresh_token"}, "client_id": {f.Client}}, "", nil)
		if err == nil {
			return nil
		}
		if status > 0 && status < 500 {
			break
		}
	}
	return ErrRevoke
}
func (p *ChatGPT) Disconnect(ctx context.Context) error {
	return p.locked(ctx, func(f *planFile) (bool, error) {
		if f.Refresh == "" {
			return false, nil
		}
		err := p.revoke(ctx, *f)
		f.clearSession()
		return true, err
	})
}
