import { describe, expect, test } from "bun:test"

import { sanitizeSvg } from "./svg-sanitizer"

const MARK = '[data-drawing="d-"]'

function clean(inner: string, attrs = ""): string {
  const res = sanitizeSvg(`<svg viewBox="0 0 10 10" ${attrs}>${inner}</svg>`, "d")
  if (!("svg" in res)) throw new Error(res.error)
  return res.svg
}
/** The style sheet that is left of `css`, "" for none. */
const sheet = (css: string) => /<style>([\s\S]*?)<\/style>/.exec(clean(`<style><![CDATA[${css}]]></style><rect/>`))?.[1] ?? ""
/** The style attribute that is left of `css` on a part of the drawing. */
const inline = (css: string) => /<rect style="([^"]*)"/.exec(clean(`<rect style="${css.replace(/&/g, "&amp;").replace(/"/g, "&quot;")}"/>`))?.[1]?.replace(/&quot;/g, '"') ?? ""

describe("a drawing's CSS: properties", () => {
  test("what places, sizes, stacks or shows things on the page is out", () => {
    for (const css of [
      "position: fixed", "position: absolute", "position: sticky", "inset: 0", "top: 0", "left: -9px", "right: 0", "bottom: 0", "inset-block-start: 0",
      "z-index: 2147483647", "width: 100vw", "height: 100vh", "min-width: 100vw", "max-width: none", "inline-size: 100vw", "margin: -999px", "margin-top: -50vh",
      "padding: 90px", "display: block", "display: flex", "visibility: visible", "overflow: scroll", "pointer-events: auto", "pointer-events: all", "float: left",
      "contain: none", "content: 'x'", "cursor: none", "zoom: 9", "all: unset", "box-shadow: 0 0 0 100vmax red", "outline: 9999px solid red", "border: 99px solid red",
      "backdrop-filter: blur(9px)", "will-change: transform", "position-anchor: --a", "anchor-name: --a", "view-transition-name: x", "container: x / size",
      "behavior: url(#x)", "-moz-binding: url(#x)", "clip: rect(0,0,0,0)", "user-select: none", "resize: both", "appearance: none", "columns: 2", "perspective: 1px",
    ]) {
      expect([css, inline(css)]).toEqual([css, ""])
      expect([css, sheet(`rect { ${css} }`)]).toEqual([css, ""])
    }
  })

  test("what a drawing needs stays", () => {
    for (const css of [
      "fill: #f60", "fill: url(#d-g)", "stroke: rgb(1 2 3 / 50%)", "stroke-dasharray: 4 2", "opacity: 0.5", "font: 600 12px Inter, sans-serif", 'font-family: "Segoe UI", sans-serif',
      "text-anchor: middle", "letter-spacing: -0.02em", "transform: translate(-50%, 10px) rotate(45deg)", "transform-origin: 50% 50%", "filter: drop-shadow(0 1px 2px rgba(0,0,0,.2))",
      "mix-blend-mode: multiply", "fill: var(--foreground, #111)", "stroke-width: calc(1px + 2px)", "transition: opacity .2s ease", "display: none", "visibility: hidden", "pointer-events: none", "cx: 5px",
    ]) expect([css, inline(css.replace("#d-g", "#g"))]).toEqual([css, css])
  })

  test("nothing moves the drawing as a whole", () => {
    expect(clean("<g/>", 'transform="scale(99)" filter="url(#f)" overflow="visible" style="transform: scale(99); translate: 9px; overflow: visible; opacity: .5"')).toBe(
      '<svg viewBox="0 0 10 10" style="opacity: .5" xmlns="http://www.w3.org/2000/svg" data-drawing="d-"><g/></svg>',
    )
    const css = sheet("svg, g { transform: scale(99); fill: red } @keyframes go { to { transform: scale(99) } } @keyframes glow { to { opacity: 0 } } svg { animation: go 1s } svg { animation: glow 1s }")
    expect(css).toContain(`svg:where(${MARK}, ${MARK} *), g:where(${MARK}, ${MARK} *) { fill: red }`)
    expect(css).toContain(`svg:where(${MARK} *), g:where(${MARK} *) { transform: scale(99) }`)
    expect(css).toContain(`svg:where(${MARK} *) { animation: d-go 1s }`)
    expect(css).toContain(`svg:where(${MARK}, ${MARK} *) { animation: d-glow 1s }`)
  })

  test("its own size becomes an attribute, which the frame limits", () => {
    expect(clean("", 'style="max-width: 320px; width: 100%; height: auto"')).toContain('width="320"')
    expect(clean("", 'width="200" style="max-width: 320px"')).toContain('width="200"')
    expect(clean("", 'style="width: calc(100vw)"')).not.toContain("width=")
  })
})

describe("a drawing's CSS: values and tricks", () => {
  test("letter case, comments and escapes don't get a property past the list", () => {
    for (const css of [
      "POSITION: FIXED", "PoSiTiOn:fixed", "pos/**/ition: fixed", "position/**/: fixed", "/*x*/position/*y*/:/*z*/fixed", "\\70osition: fixed", "p\\6fsition: fixed", "\\50 OSITION: fixed",
      "posi\\\ntion: fixed", "position\\3a fixed", "opacity: 1; position: fixed", "opacity: 1;;position: fixed", "opacity: '; position: fixed", "opacity: (;); position: fixed", "x{}position: fixed",
      "position\u00a0: fixed", "\u0000position: fixed", "-webkit-position: fixed", "constructor: 1", "__proto__: 1", "toString: 1",
    ]) {
      const left = inline(css)
      expect([css, /pos|fixed|constructor|proto|toString/i.test(left)]).toEqual([css, false])
    }
    expect(inline("\\66ill: r\\65 d")).toBe("fill: red") // written out as it was read
  })

  test("no !important, and nothing that loads something", () => {
    expect(inline("fill: red !important")).toBe("fill: red")
    expect(inline("fill: red !/**/IMPORTANT")).toBe("fill: red")
    expect(inline("fill: red ! important x")).toBe("")
    for (const value of [
      "url(https://x.test/a)", "url('//x.test/a')", "URL(https://x.test/a)", "\\75rl(https://x.test/a)", "url(data:image/svg+xml,x)", "url(a.svg#b)", 'image-set("a.png" 1x)', "-webkit-image-set(url(#a) 1x)",
      "image(red)", 'src("a")', "cross-fade(url(#a), red)", "element(#a)", "paint(x)", "attr(href)", "env(x)", "expression(alert(1))", "url( #a b)", "url(#a\"b)",
    ]) {
      expect([value, inline(`fill: ${value}`)]).toEqual([value, ""])
      expect([value, inline(`background: ${value}`)]).toEqual([value, ""])
      expect([value, inline(`--x: ${value}`)]).toEqual([value, ""])
    }
    expect(sheet("@import 'https://x.test/a.css'; @font-face { font-family: a; src: url(https://x.test/f) } @page { margin: 0 } @layer a { rect { fill: red } } @property --x { syntax: '*' } rect { fill: blue }")).toBe(
      `rect:where(${MARK}, ${MARK} *) { fill: blue }`,
    )
  })

  test("custom properties are the drawing's own, and don't bring a property back", () => {
    expect(inline("--a: red; fill: var(--a); stroke: var(--foreground)")).toBe("--d-a: red; fill: var(--d-a); stroke: var(--foreground)")
    expect(sheet(":root { --bg: #fff; --foreground: red } rect { fill: var(--bg) }")).toBe(
      `${MARK}:where(${MARK}, ${MARK} *) { --d-bg: #fff; --d-foreground: red }\nrect:where(${MARK}, ${MARK} *) { fill: var(--d-bg) }`,
    )
    for (const css of ["display: var(--a)", "position: var(--a)", "visibility: var(--a, visible)", "overflow: var(--a)", "var(--a): fixed", "--a: {position: fixed}", "--a: x; } button { display: none"]) {
      expect([css, inline(css).replace("--d-a: x", "")]).toEqual([css, ""])
    }
  })

  test("the attributes that do the same as CSS follow the same rules", () => {
    const attrs = 'display="block" visibility="visible" overflow="scroll" fill="url(https://x.test/a)" stroke="\\75rl(https://x.test/a)" mask="u/**/rl(https://x.test/a)" filter="image-set(&quot;a&quot; 1x)" color="red; position: fixed" pointer-events="all" position="fixed" z-index="9" data-drawing="d-" popover="auto"'
    expect(clean(`<rect ${attrs}/>`)).toContain("<rect/>")
    expect(clean('<g display="none"/><path fill="none" transform="translate(5-3) rotate(4)" overflow="hidden" marker-end="url(#a)"/>')).toContain(
      '<g display="none"/><path fill="none" transform="translate(5-3) rotate(4)" overflow="hidden" marker-end="url(#d-a)"/>',
    )
  })
})

describe("a drawing's CSS: selectors", () => {
  const only = (selector: string) => sheet(`${selector} { fill: red }`).replace(" { fill: red }", "")
  const inside = `:where(${MARK}, ${MARK} *)`

  test("every selector holds only inside the drawing", () => {
    expect(only("button")).toBe(`button${inside}`)
    expect(only("*")).toBe(`*${inside}`)
    expect(only(":root")).toBe(`${MARK}${inside}`)
    expect(only("html, body > button")).toBe(`${MARK}${inside}, ${MARK} > button${inside}`)
    expect(only("HTML body button")).toBe(`${MARK} ${MARK} button${inside}`)
    expect(only(".node.hot > #a")).toBe(`.d-node.d-hot > #d-a${inside}`)
    expect(only("g:not(.a, #b):nth-child(2n + 1):hover")).toBe(`g:not(.d-a, #d-b):nth-child(2n + 1):hover${inside}`)
    expect(only(":is(html, button)")).toBe(`:is(${MARK}, button)${inside}`)
    expect(only("a, button::before, rect")).toBe(`a${inside}, rect${inside}`) // only the one that isn't on the list goes
    expect(only('[data-kind="x"]')).toBe(`[data-kind="x"]${inside}`)
    expect(only("b\\75tton")).toBe(`button${inside}`)
  })

  test("what can't be scoped for sure holds nowhere", () => {
    for (const selector of [":host", "::slotted(button)", ":host-context(body)", "button:is(", "|button", "*|button", "& button", ">", "a >", "a > > b", ":is()", ":nth-child(1 of button)", "button)", "]", "@x", "%", ".1a", "a:foo", "a:foo(b)", "x\\{y", '[a="</style>"]', "[a='x\\22 ]{}button']"]) {
      expect([selector, only(selector)]).toEqual([selector, ""])
    }
  })

  test("rules in rules, @media and @supports", () => {
    expect(sheet("@media (min-width: 1px) { button { fill: red } @supports (fill: red) { :root { stroke: red } } }")).toBe(
      `@media (min-width: 1px) { button${inside} { fill: red }\n@supports (fill: red) { ${MARK}${inside} { stroke: red } } }`,
    )
    expect(sheet("g { fill: red; button { stroke: red } &.a { opacity: 1 } html & { opacity: 0 } @media print { color: red } }")).toBe(
      [
        `g${inside} { fill: red }`,
        `:is(g) button${inside} { stroke: red }`,
        `:is(g).d-a${inside} { opacity: 1 }`,
        `${MARK} :is(g)${inside} { opacity: 0 }`,
        `@media print { g${inside} { color: red } }`,
      ].join("\n"),
    )
    expect(sheet("g { position: fixed; & { inset: 0 } }")).toBe("")
    expect(sheet("rect { fill: red } } button { display: none }")).toBe(`rect${inside} { fill: red }`)
    expect(sheet("rect { fill: red")).toBe(`rect${inside} { fill: red }`)
    expect(sheet("/* } */ button { fill: red } /* { ")).toBe(`button${inside} { fill: red }`)
  })

  test("animations have the drawing's name, and only its own ones run", () => {
    expect(sheet("@keyframes spin { from, 50% { opacity: 0; position: fixed } to { fill: red !important; animation: x } } rect { animation: spin 2s infinite }")).toBe(
      `@keyframes d-spin { from, 50% { opacity: 0 } to { fill: red } }\nrect${inside} { animation: d-spin 2s infinite }`,
    )
    expect(inline("animation: pulse 2s")).toBe("") // that is one of the page's
    expect(sheet("@keyframes infinite { to { opacity: 0 } } @keyframes 'x' { to { opacity: 0 } }")).toBe("")
  })

  test("a short source doesn't grow without end", () => {
    const nested = `${"a, b, c, d, e, f, g, h { ".repeat(40)}fill: red${" }".repeat(40)}`
    const amps = `a { ${"& & & & & & & & { ".repeat(6)}fill: red${" }".repeat(6)} }`
    const deep = `${":is(".repeat(20_000)}a${")".repeat(20_000)} { fill: red }`
    const at = performance.now()
    for (const css of [nested, amps, deep, "(".repeat(100_000), "{".repeat(100_000), "'".repeat(100_000), "\\".repeat(100_000), "/*".repeat(100_000)]) expect(sheet(css).length).toBeLessThan(300_000)
    expect(performance.now() - at).toBeLessThan(4_000)
  })
})
