package api

import (
	"crypto/rand"
	"encoding/base64"
	"html/template"
	"net/http"
	"strings"
)

type previewAsleepPageData struct {
	Nonce     string
	Token     string
	Title     string
	Port      int
	PathLabel string
	IsOwner   bool
	SignedIn  bool
	Waking    bool
	CSRFToken string
	SignInURL string
}

var previewAsleepTmpl = template.Must(template.New("preview_asleep").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>{{if .Title}}{{.Title}} — {{end}}Preview is asleep · Ton618</title>
<style>
  :root {
    color-scheme: light dark;
    --bg: #f6f6f7;
    --card: #ffffff;
    --fg: #18181b;
    --muted: #52525b;
    --muted-2: #71717a;
    --border: rgba(24, 24, 27, 0.10);
    --pill-bg: rgba(24, 24, 27, 0.06);
    --pill-fg: #3f3f46;
    --btn-bg: #18181b;
    --btn-bg-hover: #27272a;
    --btn-fg: #fafafa;
    --shadow: 0 1px 2px rgba(0, 0, 0, 0.04), 0 8px 24px rgba(0, 0, 0, 0.04);
    --err: #b91c1c;
  }
  @media (prefers-color-scheme: dark) {
    :root:not([data-theme="light"]) {
      --bg: #0f0f11;
      --card: #161619;
      --fg: #f4f4f5;
      --muted: #a1a1aa;
      --muted-2: #71717a;
      --border: rgba(255, 255, 255, 0.10);
      --pill-bg: rgba(255, 255, 255, 0.07);
      --pill-fg: #d4d4d8;
      --btn-bg: #f4f4f5;
      --btn-bg-hover: #e4e4e7;
      --btn-fg: #09090b;
      --shadow: 0 1px 0 rgba(255, 255, 255, 0.04) inset, 0 12px 32px rgba(0, 0, 0, 0.45);
      --err: #f87171;
    }
  }
  :root[data-theme="dark"] {
    --bg: #0f0f11;
    --card: #161619;
    --fg: #f4f4f5;
    --muted: #a1a1aa;
    --muted-2: #71717a;
    --border: rgba(255, 255, 255, 0.10);
    --pill-bg: rgba(255, 255, 255, 0.07);
    --pill-fg: #d4d4d8;
    --btn-bg: #f4f4f5;
    --btn-bg-hover: #e4e4e7;
    --btn-fg: #09090b;
    --shadow: 0 1px 0 rgba(255, 255, 255, 0.04) inset, 0 12px 32px rgba(0, 0, 0, 0.45);
    --err: #f87171;
  }
  * { box-sizing: border-box; }
  html, body {
    margin: 0;
    padding: 0;
    min-height: 100%;
    background: var(--bg);
    color: var(--fg);
    font-family: -apple-system, BlinkMacSystemFont, "Inter", "Segoe UI", Roboto, sans-serif;
    -webkit-font-smoothing: antialiased;
  }
  body {
    display: flex;
    align-items: center;
    justify-content: center;
    min-height: 100vh;
    min-height: 100dvh;
    padding: 24px;
  }
  .card {
    width: 100%;
    max-width: 460px;
    background: var(--card);
    border: 0.5px solid var(--border);
    border-radius: 12px;
    padding: 24px;
    box-shadow: var(--shadow);
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 14px;
  }
  .pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 22px;
    padding: 0 8px;
    border-radius: 6px;
    background: var(--pill-bg);
    color: var(--pill-fg);
    font-size: 11px;
    font-weight: 500;
    letter-spacing: 0.01em;
  }
  .dot {
    width: 6px;
    height: 6px;
    border-radius: 999px;
    background: var(--muted-2);
  }
  .mark {
    width: 24px;
    height: 24px;
    color: var(--muted-2);
    flex-shrink: 0;
  }
  h1 {
    margin: 0 0 6px;
    font-size: 15px;
    font-weight: 600;
    line-height: 1.4;
    color: var(--fg);
  }
  .desc {
    margin: 0;
    font-size: 13px;
    line-height: 1.55;
    color: var(--muted);
  }
  .actions {
    margin-top: 18px;
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .btn {
    appearance: none;
    border: 0.5px solid var(--border);
    background: var(--btn-bg);
    color: var(--btn-fg);
    height: 32px;
    padding: 0 14px;
    border-radius: 6px;
    font-size: 13px;
    font-weight: 500;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    transition: background-color 150ms ease, opacity 150ms ease;
  }
  .btn:hover:not(:disabled) { background: var(--btn-bg-hover); }
  .btn:disabled { opacity: 0.65; cursor: default; }
  .btn:focus-visible { outline: 2px solid var(--fg); outline-offset: 2px; }
  .link {
    font-size: 12px;
    color: var(--muted);
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .link:hover { color: var(--fg); }
  .err {
    margin: 12px 0 0;
    font-size: 12px;
    color: var(--err);
    display: none;
  }
  .err.show { display: block; }
  .meta {
    margin-top: 18px;
    padding-top: 14px;
    border-top: 0.5px solid var(--border);
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 11px;
    color: var(--muted-2);
    font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  }
  .meta span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 100%;
  }
  .dots {
    display: inline-grid;
    grid-template-columns: repeat(2, 4px);
    gap: 2px;
  }
  .dots i {
    width: 4px;
    height: 4px;
    border-radius: 1px;
    background: currentColor;
    opacity: 0.25;
    animation: px 900ms steps(1) infinite;
  }
  .dots i:nth-child(2) { animation-delay: 225ms; }
  .dots i:nth-child(4) { animation-delay: 450ms; }
  .dots i:nth-child(3) { animation-delay: 675ms; }
  @keyframes px { 0%, 40% { opacity: 1; } 41%, 100% { opacity: 0.25; } }
  .hidden { display: none !important; }
</style>
</head>
<body>
  <main class="card" data-preview-asleep="{{.Token}}" data-is-owner="{{if .IsOwner}}true{{else}}false{{end}}">
    <div class="top">
      <span class="pill" id="status-pill"><span class="dot"></span><span id="status-text">{{if .Waking}}Waking machine{{else}}Preview is asleep{{end}}</span></span>
      <svg class="mark" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle cx="12" cy="12" r="8.5" stroke="currentColor" stroke-width="1.5"/>
        <circle cx="12" cy="12" r="3" fill="currentColor"/>
      </svg>
    </div>
    <h1>{{if .Title}}{{.Title}}{{else}}Preview is asleep{{end}}</h1>
    <p class="desc" id="desc-text">
      {{- if .IsOwner -}}
        The machine behind this preview is asleep. Starting this machine uses your workspace&#8217;s Machine minutes.
      {{- else -}}
        The machine behind this preview is asleep. Only the owner can wake this machine.
      {{- end -}}
    </p>
    <div class="actions{{if and (not .IsOwner) .SignedIn}} hidden{{end}}" id="actions">
      <button type="button" class="btn{{if not .IsOwner}} hidden{{end}}" id="wake-btn"{{if .Waking}} disabled{{end}}>
        <span class="dots{{if not .Waking}} hidden{{end}}" id="wake-loader" aria-hidden="true"><i></i><i></i><i></i><i></i></span>
        <span id="wake-label">{{if .Waking}}Waking machine&#8230;{{else}}Wake machine{{end}}</span>
      </button>
      <a class="link{{if or .IsOwner .SignedIn}} hidden{{end}}" id="signin-link" href="{{.SignInURL}}">Owner? Sign in</a>
    </div>
    <p class="err" id="err-text" role="alert"></p>
    <div class="meta">
      {{if .Port}}<span>Port {{.Port}}</span>{{end}}
      <span>{{.PathLabel}}</span>
    </div>
  </main>
<script nonce="{{.Nonce}}">
(function () {
  try {
    var saved = localStorage.getItem("ton618.theme") || localStorage.getItem("theme");
    if (saved === "dark" || saved === "light") document.documentElement.setAttribute("data-theme", saved);
  } catch (_) {}

  var token = {{.Token}};
  var csrf = {{.CSRFToken}};
  var btn = document.getElementById("wake-btn");
  var loader = document.getElementById("wake-loader");
  var label = document.getElementById("wake-label");
  var statusText = document.getElementById("status-text");
  var descText = document.getElementById("desc-text");
  var errText = document.getElementById("err-text");
  var actions = document.getElementById("actions");
  var signinLink = document.getElementById("signin-link");
  var waking = {{if .Waking}}true{{else}}false{{end}};

  function setError(msg) {
    if (!errText) return;
    errText.textContent = msg || "";
    errText.classList.toggle("show", !!msg);
  }

  function applyStatus(st) {
    if (!st) return;
    if (st.state === "awake") {
      window.location.replace("/sandbox-preview/" + encodeURIComponent(token) + "/");
      return;
    }
    var card = document.querySelector("[data-preview-asleep]");
    if (card) card.setAttribute("data-is-owner", st.isOwner ? "true" : "false");
    if (st.isOwner) {
      if (descText) descText.textContent = "The machine behind this preview is asleep. Starting this machine uses your workspace’s Machine minutes.";
      if (actions) actions.classList.remove("hidden");
      if (btn) btn.classList.remove("hidden");
      if (signinLink) signinLink.classList.add("hidden");
    } else if (st.signedIn) {
      if (descText) descText.textContent = "The machine behind this preview is asleep. Only the owner can wake this machine.";
      if (btn) btn.classList.add("hidden");
      if (signinLink) signinLink.classList.add("hidden");
      if (actions) actions.classList.add("hidden");
    }
    if (st.state === "waking") {
      waking = true;
      if (statusText) statusText.textContent = "Waking machine";
      if (btn) btn.disabled = true;
      if (loader) loader.classList.remove("hidden");
      if (label) label.textContent = "Waking machine…";
    }
  }

  function pollStatus() {
    fetch("/api/previews/" + encodeURIComponent(token) + "/status", {
      credentials: "same-origin",
      headers: { "Accept": "application/json" }
    })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(applyStatus)
      .catch(function () {});
  }

  async function resolveCsrf() {
    if (csrf) return csrf;
    try {
      var res = await fetch("/api/auth/me", { credentials: "same-origin", headers: { "Accept": "application/json" } });
      if (res.ok) {
        var data = await res.json();
        if (data && typeof data.csrfToken === "string") csrf = data.csrfToken;
      }
    } catch (_) {}
    return csrf;
  }

  if (btn) {
    btn.addEventListener("click", async function () {
      if (waking) return;
      waking = true;
      setError("");
      btn.disabled = true;
      if (loader) loader.classList.remove("hidden");
      if (label) label.textContent = "Waking machine…";
      if (statusText) statusText.textContent = "Waking machine";
      try {
        var tok = await resolveCsrf();
        var headers = { "Content-Type": "application/json", "Accept": "application/json" };
        if (tok) headers["X-Ton618-CSRF"] = tok;
        var res = await fetch("/api/previews/" + encodeURIComponent(token) + "/wake", {
          method: "POST",
          credentials: "same-origin",
          headers: headers,
          body: "{}"
        });
        var body = await res.json().catch(function () { return {}; });
        if (!res.ok) {
          throw new Error((body && body.message) || "Couldn’t wake this machine");
        }
        window.location.replace("/sandbox-preview/" + encodeURIComponent(token) + "/");
      } catch (e) {
        waking = false;
        btn.disabled = false;
        if (loader) loader.classList.add("hidden");
        if (label) label.textContent = "Wake machine";
        if (statusText) statusText.textContent = "Preview is asleep";
        setError((e && e.message) || "Couldn’t wake this machine");
      }
    });
  }

  pollStatus();
  window.setInterval(pollStatus, 5000);
})();
</script>
</body>
</html>
`))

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

func randomCSPNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawStdEncoding.EncodeToString(b)
}

func writePreviewAsleepPage(w http.ResponseWriter, data previewAsleepPageData) {
	data.Nonce = randomCSPNonce()
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+data.Nonce+"'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_ = previewAsleepTmpl.Execute(w, data)
}

func writePreviewNoticePage(w http.ResponseWriter, status int, heading, body, actionHref, actionLabel string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "private, no-store")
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
