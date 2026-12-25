package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A page behind a preview has no origin of its own (PreviewSandboxCSP), so the browser sends its scripts, fetches, forms
// and sockets without the person's sign-in. A port preview that is not open to everybody with the link therefore goes on at
//
//	/sandbox-preview/<id>/~pass.<pass>/
//
// and what the page loads by a relative address carries the pass (TON-511). The pass is for one preview and one person.
// Every request asks again whether that person is still signed in and may open the preview.
const (
	previewPassPrefix = "~pass."
	// previewPassFor is how long an open page can go on loading. A reload gives it a new pass.
	previewPassFor = 12 * time.Hour
)

type previewPassKey struct{}

// previewPassIn returns the pass in the path of a request to preview id, "" when it has none.
func previewPassIn(path, id string) string {
	rest, ok := strings.CutPrefix(path, "/sandbox-preview/"+id+"/"+previewPassPrefix)
	if !ok {
		return ""
	}
	pass, _, _ := strings.Cut(rest, "/")
	return pass
}

func withPreviewPass(r *http.Request, pass string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), previewPassKey{}, pass))
}

func previewPassOf(r *http.Request) string {
	pass, _ := r.Context().Value(previewPassKey{}).(string)
	return pass
}

// previewBase is what stands between /sandbox-preview/ and the path of the page behind it: the id, and the pass if the
// request has one.
func previewBase(r *http.Request, id string) string {
	if pass := previewPassOf(r); pass != "" {
		return id + "/" + previewPassPrefix + pass
	}
	return id
}

// previewAllowsCORS: the page has no origin, so it reads its own fetches and module scripts only with this. A request
// needs the link or the pass for it, never a cookie.
func previewAllowsCORS(r *http.Request, preview db.SandboxPreviewRow) bool {
	return preview.Visibility == protocol.SandboxPreviewVisibilityLink || previewPassOf(r) != ""
}

// previewPassHolder is the person a pass was given to, while they are still signed in.
func (s *Server) previewPassHolder(r *http.Request, preview db.SandboxPreviewRow, text string) (auth.Principal, bool) {
	if s.authSvc == nil || s.db == nil {
		return auth.Principal{}, false
	}
	pass, err := s.authSvc.OpenPreviewPass(preview.ID, text)
	if err != nil {
		return auth.Principal{}, false
	}
	if pass.Local {
		return s.authSvc.LocalOwner(), s.authSvc.LocalMode() && !auth.OnUntrustedListener(r)
	}
	live, err := s.db.UserSessionLive(r.Context(), pass.UserID, pass.SessionSID, time.Now())
	if err != nil || !live {
		return auth.Principal{}, false
	}
	return auth.Principal{Kind: auth.PrincipalUser, UserID: pass.UserID, SessionSID: pass.SessionSID, WorkspaceID: preview.WorkspaceID}, true
}

// openedWithPass returns r as the request of the pass in its path. A page that a person opens in a tab also needs their
// own sign-in: an address copied from the address bar opens nothing for somebody else. (Browsers say what they load only
// over HTTPS and on localhost; elsewhere the pass alone opens the page.) false: it has answered.
func (s *Server) openedWithPass(w http.ResponseWriter, r *http.Request, preview db.SandboxPreviewRow, visitor auth.Principal) (*http.Request, auth.Principal, bool) {
	holder, ok := s.previewPassHolder(r, preview, previewPassOf(r))
	ownTab := r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("Sec-Fetch-Dest"), "document")
	// The local owner's cookie is SameSite=Strict: a link inside the page doesn't send it, so there the pass is enough.
	if ok && ownTab && holder.Kind == auth.PrincipalUser {
		ok = visitor.Kind == auth.PrincipalUser && visitor.UserID == holder.UserID
	}
	if ok {
		return r.WithContext(auth.WithPrincipal(r.Context(), holder)), holder, true
	}
	if opensPage(r) {
		// Without the pass: a new one for who is signed in here, or the sign-in page.
		rest := strings.TrimPrefix(r.URL.Path, "/sandbox-preview/"+previewBase(r, preview.ID))
		redirectPreview(w, r, "/sandbox-preview/"+preview.ID+rest, false)
		return nil, auth.Principal{}, false
	}
	enforcePreviewSecurityHeaders(w.Header(), true)
	writeError(w, http.StatusUnauthorized, "preview_pass_ended", "reload the preview to go on")
	return nil, auth.Principal{}, false
}

// passedPreviewPath is where a page of a restricted preview goes on with a pass, "" when it needs none: it has one, it is
// open to everybody with the link, or the caller is no signed-in person (an API key sends its key with every request).
func (s *Server) passedPreviewPath(r *http.Request, preview db.SandboxPreviewRow, upstreamPath string) string {
	if preview.Visibility == protocol.SandboxPreviewVisibilityLink || previewPassOf(r) != "" || !opensPage(r) || s.authSvc == nil {
		return ""
	}
	p, err := s.resolveOptionalPrincipal(r)
	if err != nil {
		return ""
	}
	pass := auth.PreviewPass{Expires: time.Now().Add(previewPassFor)}
	switch {
	case p.Kind == auth.PrincipalLocalOwner:
		pass.Local = true
	case p.Kind == auth.PrincipalUser && p.APIKeyID == "" && p.SessionSID != "":
		pass.UserID, pass.SessionSID = p.UserID, p.SessionSID
	default:
		return ""
	}
	text, err := s.authSvc.SealPreviewPass(preview.ID, pass)
	if err != nil {
		return ""
	}
	return "/sandbox-preview/" + preview.ID + "/" + previewPassPrefix + text + upstreamPath
}

// previewStaysOpen asks again, for a socket that is already open, whether its person may still open the preview.
func (s *Server) previewStaysOpen(r *http.Request, id string) bool {
	preview, err := s.db.GetSandboxPreview(r.Context(), id)
	if err != nil {
		return !errors.Is(err, db.ErrNotFound)
	}
	if preview.RevokedAt != nil {
		return false
	}
	if preview.Visibility == protocol.SandboxPreviewVisibilityLink {
		return true
	}
	var p auth.Principal
	if pass := previewPassOf(r); pass != "" {
		var ok bool
		if p, ok = s.previewPassHolder(r, preview, pass); !ok {
			return false
		}
	} else if p, err = s.resolveOptionalPrincipal(r); err != nil {
		return false
	}
	return s.canViewRestrictedPreview(r.Context(), p, preview)
}

// opensPage reports whether the browser loads a page, in a tab or in a frame, and not something that a page asks for.
func opensPage(r *http.Request) bool {
	return r.Method == http.MethodGet && !isWebSocketUpgrade(r) && strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

func redirectPreview(w http.ResponseWriter, r *http.Request, path string, allowCORS bool) {
	enforcePreviewSecurityHeaders(w.Header(), allowCORS)
	w.Header().Set("Location", (&url.URL{Path: path, RawQuery: r.URL.RawQuery}).String())
	w.WriteHeader(http.StatusTemporaryRedirect)
}
