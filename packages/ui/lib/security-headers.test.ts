import { describe, expect, test } from "bun:test"
import { badPathResponse, isDecodablePath } from "./bad-path.mjs"
import { cspReportOnly, securityHeaders } from "./security-headers.mjs"

const header = (list: { key: string; value: string }[], key: string) =>
  list.find((h) => h.key.toLowerCase() === key.toLowerCase())?.value

describe("securityHeaders (INF-5)", () => {
  test("production sends HSTS, nosniff, referrer policy and no framing", () => {
    const h = securityHeaders()
    expect(header(h, "Strict-Transport-Security")).toBe("max-age=31536000; includeSubDomains")
    expect(header(h, "X-Content-Type-Options")).toBe("nosniff")
    expect(header(h, "Referrer-Policy")).toBe("strict-origin-when-cross-origin")
    expect(header(h, "X-Frame-Options")).toBe("DENY")
    expect(header(h, "Content-Security-Policy")).toBe("frame-ancestors 'none'")
  })

  test("the full CSP is report-only and has no eval in production", () => {
    const ro = header(securityHeaders(), "Content-Security-Policy-Report-Only") ?? ""
    expect(ro).toContain("default-src 'self'")
    expect(ro).toContain("img-src 'self' data: blob: https:")
    expect(ro).toContain("object-src 'none'")
    expect(ro).toContain("frame-ancestors 'none'")
    expect(ro).not.toContain("unsafe-eval")
    // Only framing is enforced: the enforced header has nothing else.
    expect(header(securityHeaders(), "Content-Security-Policy")).not.toContain("script-src")
  })

  test("next dev skips HSTS (a localhost pin outlives the dev server) and allows eval", () => {
    const h = securityHeaders({ dev: true })
    expect(header(h, "Strict-Transport-Security")).toBeUndefined()
    expect(cspReportOnly({ dev: true })).toContain("'unsafe-eval'")
  })
})

describe("isDecodablePath (INF-7)", () => {
  test("malformed percent-escapes are refused, valid ones pass", () => {
    for (const bad of ["/features/%E0%A4%A", "/docs/foo%", "/%zz", "/a/%E0%A4"]) {
      expect(isDecodablePath(bad)).toBe(false)
    }
    for (const ok of ["/", "/features", "/docs/caf%C3%A9", "/a%20b", "/threads/abc-123", "/%25"]) {
      expect(isDecodablePath(ok)).toBe(true)
    }
  })

  test("the answer is a plain, uncached 400", async () => {
    const res = badPathResponse()
    expect(res.status).toBe(400)
    expect(res.headers.get("Cache-Control")).toBe("no-store")
    expect(await res.text()).toContain("Bad Request")
  })
})
