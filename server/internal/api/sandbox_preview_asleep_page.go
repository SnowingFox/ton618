package api

import (
	"html/template"
	"net/http"
	"strings"
)

// Static zero-script HTML notice template served on `/sandbox-preview/*` error states (401, 404,
// 429, 502, 503). Runs strictly under `PreviewSandboxCSP` (opaque `null` origin, no scripts, no
// localStorage, no same-origin fetches — M-1). Interactive owner Wake lives on the authenticated
// SPA route `/previews/:id`.
var previewNoticeTmpl = template.Must(template.New("preview_notice").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>{{.Heading}} · Ton618</title>
<style>
  :root {
    color-scheme: light dark;
    --bg: #f6f6f7; --card: #ffffff; --fg: #18181b; --muted: #52525b; --border: rgba(24, 24, 27, 0.10);
    --btn-bg: #18181b; --btn-fg: #fafafa;
  }
  @media (prefers-color-scheme: dark) {
    :root { --bg: #0f0f11; --card: #161619; --fg: #f4f4f5; --muted: #a1a1aa; --border: rgba(255, 255, 255, 0.10); --btn-bg: #f4f4f5; --btn-fg: #09090b; }
  }
  * { box-sizing: border-box; }
  html, body { margin: 0; min-height: 100%; background: var(--bg); color: var(--fg); font-family: -apple-system, BlinkMacSystemFont, "Inter", "Segoe UI", sans-serif; }
  body { display: flex; align-items: center; justify-content: center; min-height: 100vh; min-height: 100dvh; padding: 24px; }
  .card { width: 100%; max-width: 420px; background: var(--card); border: 0.5px solid var(--border); border-radius: 12px; padding: 24px; }
  h1 { margin: 0 0 8px; font-size: 15px; font-weight: 600; }
  p { margin: 0; font-size: 13px; line-height: 1.55; color: var(--muted); }
  a.btn { display: inline-flex; align-items: center; margin-top: 16px; height: 32px; padding: 0 14px; border-radius: 6px; background: var(--btn-bg); color: var(--btn-fg); text-decoration: none; font-size: 13px; font-weight: 500; }
</style>
</head>
<body>
  <main class="card">
    <h1>{{.Heading}}</h1>
    <p>{{.Body}}</p>
    {{if .ActionHref}}<a class="btn" href="{{.ActionHref}}">{{.ActionLabel}}</a>{{end}}
  </main>
</body>
</html>
`))

func writePreviewNoticePage(w http.ResponseWriter, status int, heading, body, actionHref, actionLabel string) {
	enforcePreviewSecurityHeaders(w.Header(), false)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = previewNoticeTmpl.Execute(w, map[string]string{
		"Heading":     heading,
		"Body":        body,
		"ActionHref":  actionHref,
		"ActionLabel": actionLabel,
	})
}

func requestAcceptsHTML(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	return accept == "" || strings.Contains(accept, "text/html") || strings.Contains(accept, "*/*")
}
