import { describe, expect, test } from "bun:test"

import { getSvgTitle, sanitizeSvg } from "./svg-sanitizer"

describe("sanitizeSvg", () => {
  test("preserves valid SVG shapes, gradients, filters, markers, and viewBox", () => {
    const raw = `
      <svg viewBox="0 0 200 100" xmlns="http://www.w3.org/2000/svg">
        <title>Architecture Flow</title>
        <defs>
          <linearGradient id="bg" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0%" stop-color="#111" />
            <stop offset="100%" stop-color="#555" />
          </linearGradient>
          <filter id="glow">
            <feGaussianBlur stdDeviation="2" />
          </filter>
        </defs>
        <rect x="10" y="10" width="180" height="80" rx="8" fill="url(#bg)" filter="url(#glow)" />
        <text x="100" y="55" text-anchor="middle">Hello</text>
      </svg>
    `
    const res = sanitizeSvg(raw, "s1")
    expect("svg" in res).toBe(true)
    if (!("svg" in res)) return
    expect(res.viewBox).toBe("0 0 200 100")
    expect(res.svg).toContain('id="s1-bg"')
    expect(res.svg).toContain('id="s1-glow"')
    expect(res.svg).toContain('fill="url(#s1-bg)"')
    expect(res.svg).toContain('filter="url(#s1-glow)"')
    expect(res.svg).toContain("<text")
    expect(getSvgTitle(res.svg)).toBe("Architecture Flow")
  })

  test("rewrites id, url(#...), href='#...', and xlink:href='#...' with idPrefix", () => {
    const raw = `
      <svg viewBox="0 0 100 100">
        <defs>
          <symbol id="dot"><circle cx="5" cy="5" r="5" /></symbol>
          <path id="curve" d="M0,50 Q50,0 100,50" />
          <linearGradient id="g1"><stop offset="0%" stop-color="#000" /></linearGradient>
          <linearGradient id="g2" xlink:href="#g1" />
        </defs>
        <use href="#dot" x="10" y="10" fill="url(#g2)" />
        <text><textPath href="#curve">Path label</textPath></text>
      </svg>
    `
    const a = sanitizeSvg(raw, "a")
    const b = sanitizeSvg(raw, "b")
    expect("svg" in a && "svg" in b).toBe(true)
    if (!("svg" in a) || !("svg" in b)) return
    expect(a.svg).toContain('id="a-dot"')
    expect(a.svg).toContain('href="#a-dot"')
    expect(a.svg).toContain('xlink:href="#a-g1"')
    expect(a.svg).toContain('fill="url(#a-g2)"')
    expect(a.svg).toContain('href="#a-curve"')
    expect(b.svg).toContain('id="b-dot"')
    expect(b.svg).not.toContain("a-dot")
  })

  test("strips script, foreignObject, iframe, object, embed and their subtrees", () => {
    const raw = `
      <svg viewBox="0 0 100 100">
        <script>alert("xss")</script>
        <SCRIPT type="text/javascript">fetch("https://evil.test")</SCRIPT>
        <foreignObject width="100" height="100">
          <body xmlns="http://www.w3.org/1999/xhtml"><img src="x" onerror="alert(1)" /></body>
        </foreignObject>
        <iframe src="https://evil.test"></iframe>
        <object data="https://evil.test/x.swf"></object>
        <embed src="https://evil.test/x.svg" />
        <circle cx="50" cy="50" r="20" />
      </svg>
    `
    const res = sanitizeSvg(raw, "xss1")
    expect("svg" in res).toBe(true)
    if (!("svg" in res)) return
    expect(res.svg).not.toContain("script")
    expect(res.svg).not.toContain("SCRIPT")
    expect(res.svg).not.toContain("alert")
    expect(res.svg).not.toContain("foreignObject")
    expect(res.svg).not.toContain("iframe")
    expect(res.svg).not.toContain("object")
    expect(res.svg).not.toContain("embed")
    expect(res.svg).toContain("<circle")
  })

  test("strips all on* event attributes regardless of case", () => {
    const raw = `
      <svg viewBox="0 0 10 10" onload="alert(1)" ONCLICK="alert(2)">
        <rect width="10" height="10" onmouseover="alert(3)" onFocus="alert(4)" fill="#222" />
      </svg>
    `
    const res = sanitizeSvg(raw, "ev")
    expect("svg" in res).toBe(true)
    if (!("svg" in res)) return
    expect(res.svg).not.toMatch(/\bon[a-z]+\s*=/i)
    expect(res.svg).not.toContain("alert")
    expect(res.svg).toContain('fill="#222"')
  })

  test("blocks javascript:, vbscript:, data:text/html, and entity-encoded XSS URIs", () => {
    const raw = `
      <svg viewBox="0 0 10 10">
        <use href="javascript:alert(1)" />
        <use xlink:href="&#106;avascript:alert(2)" />
        <use href="&#x6a;avascript:alert(3)" />
        <use href="vbscript:msgbox(1)" />
        <use href="data:text/html,&lt;script&gt;alert(4)&lt;/script&gt;" />
        <use href="https://evil.test/sprite.svg#icon" />
        <use xlink:href="//evil.test/sprite.svg#icon" />
        <rect width="10" height="10" fill="url(https://evil.test/a.svg#p)" />
      </svg>
    `
    const res = sanitizeSvg(raw, "uri")
    expect("svg" in res).toBe(true)
    if (!("svg" in res)) return
    expect(res.svg).not.toContain("javascript")
    expect(res.svg).not.toContain("vbscript")
    expect(res.svg).not.toContain("data:text/html")
    expect(res.svg).not.toContain("evil.test")
    expect(res.svg).not.toContain("href=")
  })

  test("sanitizes style elements and inline style attributes against CSS injection", () => {
    const raw = `
      <svg viewBox="0 0 100 100">
        <defs><linearGradient id="g"><stop offset="0%" stop-color="#000" /></linearGradient></defs>
        <style>
          @import url("https://evil.test/leak.css");
          #box { fill: url(#g); background: url(https://evil.test/track.png); width: expression(alert(1)); }
          .ok { stroke: #333; stroke-width: 2; }
        </style>
        <style><![CDATA[ .breakout { fill: red; } </style><script>alert(9)</script> .after { fill: blue; } ]]></style>
        <rect id="box" class="ok" width="50" height="50" style="fill: url(#g); background: url(http://evil.test/x); opacity: 0.8; width: expression(alert(1))" />
      </svg>
    `
    const res = sanitizeSvg(raw, "css")
    expect("svg" in res).toBe(true)
    if (!("svg" in res)) return
    expect(res.svg).not.toContain("@import")
    expect(res.svg).not.toContain("evil.test")
    expect(res.svg).not.toContain("expression")
    expect(res.svg).not.toContain("<script")
    expect(res.svg).not.toContain("alert(9)")
    expect(res.svg).toContain("#css-box")
    expect(res.svg).toContain("url(#css-g)")
    expect(res.svg).toContain("stroke: #333")
    expect(res.svg).toContain("opacity: 0.8")
  })

  test("blocks CSS backslash escape obfuscation inside style", () => {
    const raw = `
      <svg viewBox="0 0 10 10">
        <style>
          @\\69mport "https://evil.test/x.css";
          rect { fill: \\75rl(https://evil.test/y.png); color: expr\\65ssion(alert(1)); }
        </style>
        <rect width="10" height="10" />
      </svg>
    `
    const res = sanitizeSvg(raw, "esc")
    expect("svg" in res).toBe(true)
    if (!("svg" in res)) return
    expect(res.svg).not.toContain("evil.test")
    expect(res.svg).not.toContain("alert")
    expect(res.svg).not.toContain("@import")
  })

  test("rejects DTD entities, non-svg roots, empty input, and malformed XML", () => {
    expect("error" in sanitizeSvg("")).toBe(true)
    expect("error" in sanitizeSvg("<div><script>alert(1)</script></div>")).toBe(true)
    expect("error" in sanitizeSvg("<svg><rect></svg>")).toBe(true)
    expect(
      "error" in
        sanitizeSvg(`<!DOCTYPE svg [<!ENTITY xxe "boom">]><svg><text>&xxe;</text></svg>`)
    ).toBe(true)
  })

  test("synthesizes viewBox from numeric width and height when omitted", () => {
    const res = sanitizeSvg(`<svg width="320" height="180"><rect width="320" height="180" /></svg>`, "vb")
    expect("svg" in res).toBe(true)
    if (!("svg" in res)) return
    expect(res.viewBox).toBe("0 0 320 180")
    expect(res.svg).toContain('viewBox="0 0 320 180"')
  })
})
