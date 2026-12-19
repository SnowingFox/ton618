// Browser security headers for every galaxia web surface (review INF-5): the app and landing
// pages (apps/site), the docs (apps/docs) and galaxia-server's own responses (the Go copy is
// server/internal/api/security_headers.go; keep the two in step).
//
// Plain ESM (no TypeScript) because next.config.* imports it before any bundler runs.
//
// Enforced:
//   - Strict-Transport-Security: one year, subdomains included (not in `next dev`: an HSTS pin
//     on localhost outlives the dev server).
//   - X-Content-Type-Options: nosniff.
//   - Referrer-Policy: strict-origin-when-cross-origin (no paths or query strings to other sites).
//   - frame-ancestors 'none' + X-Frame-Options: DENY: nothing frames these pages (the desktop app
//     loads its own renderer from disk; the docs and site embed nothing and are embedded nowhere).
//
// Report-only (Content-Security-Policy-Report-Only, CSP_REPORT_ONLY below): the candidate policy
// to enforce later. Browsers only log what it would block to the console, so nothing changes yet.

/** HSTS: one year, subdomains included. */
export const HSTS = "max-age=31536000; includeSubDomains"

/** The enforced CSP: framing only, until the report-only policy below is enforced. */
export const CSP_ENFORCED = "frame-ancestors 'none'"

/**
 * The report-only CSP. What it allows and why:
 *   - script-src 'unsafe-inline': Next's inline bootstrap (self.__next_f) and the theme/appearance
 *     boot scripts; a nonce or hash policy would need dynamic rendering. No 'unsafe-eval'.
 *   - style-src 'unsafe-inline': React style attributes and injected styles (mermaid, shiki).
 *   - img-src: own origin (thread images, attachments), data:/blob: previews, and the GitHub and
 *     Google avatar hosts. Any other remote image (in agent Markdown, Lark avatars) is reported.
 *   - connect-src 'self': the API and WebSockets are same-origin.
 *
 * @param {{ dev?: boolean }} [opts] dev adds 'unsafe-eval' (React dev tooling uses eval).
 */
export function cspReportOnly(opts = {}) {
  return [
    "default-src 'self'",
    `script-src 'self' 'unsafe-inline'${opts.dev ? " 'unsafe-eval'" : ""}`,
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data: blob: https://avatars.githubusercontent.com https://*.googleusercontent.com",
    "font-src 'self' data:",
    "connect-src 'self'",
    "media-src 'self' blob: data:",
    "worker-src 'self' blob:",
    "frame-src 'self'",
    "object-src 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join("; ")
}

/**
 * The headers above as Next `headers()` entries.
 *
 * @param {{ dev?: boolean }} [opts] dev: no HSTS, and 'unsafe-eval' in the report-only CSP.
 * @returns {{ key: string, value: string }[]}
 */
export function securityHeaders(opts = {}) {
  return [
    ...(opts.dev ? [] : [{ key: "Strict-Transport-Security", value: HSTS }]),
    { key: "X-Content-Type-Options", value: "nosniff" },
    { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
    { key: "X-Frame-Options", value: "DENY" },
    { key: "Content-Security-Policy", value: CSP_ENFORCED },
    { key: "Content-Security-Policy-Report-Only", value: cspReportOnly(opts) },
  ]
}
