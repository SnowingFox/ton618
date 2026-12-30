// Package githubapp is the ton618 platform GitHub App: its registration through the manifest
// flow, app JWTs, installation access tokens (cached, scoped per repository), GitHub sign-in
// (OAuth web flow with PKCE) and the signed-in users' expiring user-to-server tokens, which are
// refreshed on demand. Secrets are sealed at rest with a Sealer (grants.SecretBox) and never
// leave the control plane except as short-lived tokens minted for one use.
package githubapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githttp"
)

const (
	// DefaultAPIBaseURL is the GitHub REST API.
	DefaultAPIBaseURL = "https://api.github.com"
	// DefaultWebBaseURL hosts the manifest flow and OAuth endpoints.
	DefaultWebBaseURL = "https://github.com"
	apiVersion        = "2022-11-28"
	userAgent         = "ton618"
	// maxAnswerBytes is how much of one answer is read.
	maxAnswerBytes = 8 << 20
)

var (
	// ErrNotConfigured means no platform app is registered yet.
	ErrNotConfigured = errors.New("the ton618 GitHub App is not set up yet (run `ton github-app create`)")
	// ErrNoUserToken means the user hasn't signed in with GitHub (or signed out).
	ErrNoUserToken = errors.New("no GitHub sign-in for this user")
	// ErrAnswerTooLarge: GitHub sent more than maxAnswerBytes. Asking for less at a time can help.
	ErrAnswerTooLarge = errors.New("the answer is too large")
	// ErrReauthorize means the user's refresh token is gone or rejected; they must sign in again.
	ErrReauthorize = errors.New("the GitHub sign-in expired; sign in with GitHub again")
)

// APIError is a non-2xx answer from GitHub. Message is GitHub's own message, which never
// contains the credential that was sent.
type APIError struct {
	Status  int
	Message string
	Path    string
	// Limited: GitHub refused because of how often it was asked. That says nothing about access.
	Limited bool
	// Until is when such a limit ends, zero when GitHub doesn't say. Nobody: it was asked without an account, because the person
	// has connected none that works.
	Until  time.Time
	Nobody bool
}

// IsLimited reports whether err is GitHub limiting requests.
func IsLimited(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Limited
}

// IsGitHubError reports whether err comes from GitHub or from a person's connection to it.
func IsGitHubError(err error) bool {
	var answered *APIError
	return errors.As(err, &answered) || errors.Is(err, ErrNoUserToken) || errors.Is(err, ErrReauthorize) || errors.Is(err, ErrRepoUnreachable) ||
		errors.Is(err, ErrAccountChanged) || errors.Is(err, ErrOutcomeUnknown)
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	return fmt.Sprintf("github %s: %d %s", e.Path, e.Status, msg)
}

// IsStatus reports whether err is an APIError with one of the statuses. A request limit is none of
// them, whatever its status (IsLimited).
func IsStatus(err error, statuses ...int) bool {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Limited {
		return false
	}
	for _, s := range statuses {
		if ae.Status == s {
			return true
		}
	}
	return false
}

// call sends one request. auth is the full Authorization value ("Bearer …") or "". body is
// JSON-encoded unless it is url form values (then form-encoded). out may be nil.
func (p *Platform) call(ctx context.Context, method, url, auth string, body any, out any) error {
	var rd io.Reader
	contentType := ""
	if body != nil {
		if f, ok := body.(formBody); ok {
			rd = strings.NewReader(f.Encode())
			contentType = "application/x-www-form-urlencoded"
		} else {
			raw, err := json.Marshal(body)
			if err != nil {
				return err
			}
			rd = bytes.NewReader(raw)
			contentType = "application/json"
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return fmt.Errorf("github %s: %w", pathOf(url), err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	if err != nil {
		return fmt.Errorf("github %s: read: %w", pathOf(url), err)
	}
	if len(raw) > maxAnswerBytes {
		return fmt.Errorf("github %s: %w", pathOf(url), ErrAnswerTooLarge)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		refused := &APIError{Status: resp.StatusCode, Message: e.Message, Path: pathOf(url), Limited: githttp.Limited(resp.StatusCode, resp.Header, e.Message)}
		if refused.Limited {
			refused.Until = githttp.LimitedUntil(resp.Header, time.Now())
		}
		return refused
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("github %s: decode: %w", pathOf(url), err)
	}
	return nil
}

// pathOf strips scheme, host and query from url for error messages (queries can carry codes).
func pathOf(url string) string {
	if i := strings.Index(url, "://"); i >= 0 {
		url = url[i+3:]
		if j := strings.Index(url, "/"); j >= 0 {
			url = url[j:]
		}
	}
	if i := strings.IndexAny(url, "?#"); i >= 0 {
		url = url[:i]
	}
	return url
}

// appBearer is the Authorization value for the App itself: its JWT, or a token of one of its
// installations. Never a person's token (Person.send).
func appBearer(token string) string { return "Bearer " + token }

func timePtr(t time.Time) *time.Time { return &t }
