package auth

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Local owner secret. In local auth mode the person at this computer is the owner; a loopback
// peer is not proof of that (Docker Desktop and Colima deliver container traffic from
// 127.0.0.1, and containers can send any Host header). The secret lives in a host file
// (~/.galaxia/local-secret, 0600) that containers cannot read:
//   - the galaxia CLI, the desktop app (renderer requests and its daemon) send it as
//     `Authorization: Bearer galaxia_ls_…`;
//   - browsers hold it in the HttpOnly, SameSite=Strict cookie galaxia_ls, set by the login URL
//     `<server>/?ls=<secret>` (built from the file; the startup log shows how but never prints
//     the secret; cookies are per host, not per port, so the Vite dev server on 127.0.0.1:5178
//     sends the same cookie through its proxy).
const (
	LocalSecretPrefix = "galaxia_ls_"
	LocalSecretCookie = "galaxia_ls"
	// LegacyLocalSecretPrefix / LegacyLocalSecretCookie are the pre-rename (TON-187) names:
	// a secret file written then still reads, and browsers holding the old cookie stay signed in.
	LegacyLocalSecretPrefix = "ton_ls_"
	LegacyLocalSecretCookie = "ton618_ls"
	// LocalLoginParam is the query parameter of the login URL.
	LocalLoginParam = "ls"
	// localCookieMaxAge: the secret survives restarts, so the cookie can too (browsers cap at
	// 400 days).
	localCookieMaxAge = 400 * 24 * time.Hour
)

// LoadOrCreateLocalSecret reads the local owner secret from path, creating it (0600, parent
// 0700) with a fresh galaxia_ls_ secret when missing. created reports a new file.
func LoadOrCreateLocalSecret(path string) (secret string, created bool, err error) {
	if strings.TrimSpace(path) == "" {
		return "", false, errors.New("local secret: no file configured")
	}
	if s, err := ReadLocalSecret(path); err == nil {
		return s, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	secret, err = NewSecret(LocalSecretPrefix)
	if err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", false, fmt.Errorf("local secret: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		// Another server created it first: use theirs.
		s, rerr := ReadLocalSecret(path)
		return s, false, rerr
	}
	if err != nil {
		return "", false, fmt.Errorf("local secret: %w", err)
	}
	if _, err := f.WriteString(secret + "\n"); err != nil {
		_ = f.Close()
		return "", false, fmt.Errorf("local secret: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", false, fmt.Errorf("local secret: %w", err)
	}
	return secret, true, nil
}

// ReadLocalSecret reads an existing local secret file (fs.ErrNotExist when missing).
func ReadLocalSecret(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(raw))
	prefix := ""
	for _, p := range []string{LocalSecretPrefix, LegacyLocalSecretPrefix} {
		if strings.HasPrefix(s, p) {
			prefix = p
			break
		}
	}
	if prefix == "" || len(s) < len(prefix)+32 {
		return "", fmt.Errorf("local secret %s: malformed (delete it to regenerate)", path)
	}
	return s, nil
}

// LocalLoginURL is the browser login link for base (the server or Vite origin).
func LocalLoginURL(base, secret string) string {
	return strings.TrimRight(base, "/") + "/?" + LocalLoginParam + "=" + url.QueryEscape(secret)
}

// LocalLoginHint is the startup log line that tells a person how to sign a browser in. It
// names the secret file and builds the link with a shell substitution, but never contains the
// secret itself: logs end up in scrollback, log files and `docker compose logs`, and the
// secret is a long-lived owner credential (TON-22).
func LocalLoginHint(base, secretFile string) string {
	link := strings.TrimRight(base, "/") + "/?" + LocalLoginParam + "="
	return fmt.Sprintf("sign a browser in as the local owner (keep the link private): open \"%s$(cat %s)\"", link, secretFile)
}

// validLocalSecret compares candidate with the configured secret in constant time.
func (s *Service) validLocalSecret(candidate string) bool {
	if s.localSecret == "" || candidate == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(s.localSecret)) == 1
}

// localSecretCookie reports whether r presents the local secret through the galaxia_ls cookie
// (browsers). Bearer secrets are resolved by Resolve.
func (s *Service) localSecretCookie(r *http.Request) bool {
	for _, name := range []string{LocalSecretCookie, LegacyLocalSecretCookie} {
		if c, err := r.Cookie(name); err == nil && s.validLocalSecret(c.Value) {
			return true
		}
	}
	return false
}

// LocalLoginHandler serves the login URL on the main listener: GET <any path>?ls=<secret>
// sets the galaxia_ls cookie and redirects to the same path without the parameter. A wrong
// secret is 401. Requests without the parameter pass through. Never mount it on the machine
// listener (it refuses there anyway).
func (s *Service) LocalLoginHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet || !q.Has(LocalLoginParam) {
			next.ServeHTTP(w, r)
			return
		}
		if OnUntrustedListener(r) || !s.LocalMode() || !s.validLocalSecret(strings.TrimSpace(q.Get(LocalLoginParam))) {
			http.Error(w, "invalid galaxia login link: build it from the local secret file, as the galaxia-server startup log shows", http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: LocalSecretCookie, Value: s.localSecret, Path: "/", HttpOnly: true,
			SameSite: http.SameSiteStrictMode, MaxAge: int(localCookieMaxAge / time.Second),
			Secure: r.TLS != nil,
		})
		q.Del(LocalLoginParam)
		u := *r.URL
		u.RawQuery = q.Encode()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
	})
}
