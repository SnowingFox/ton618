/**
 * Strict SVG sanitizer for untrusted Markdown ```svg blocks.
 *
 * Uses `DOMParser` (`image/svg+xml`) in browser environments and a pure XML
 * fallback parser in non-DOM runtimes (SSR, Bun tests). Both parsers feed a
 * single AST sanitizer so the exact same allowlist, URI rules, CSS rules
 * (drawing-css.ts), and ID-prefix rewriting apply everywhere.
 */

import {
  DRAWING_MARK,
  cleanClasses,
  cleanStyleAttribute,
  cleanStyleSheet,
  cleanStyleValue,
  namesOfDrawing,
  sizeOfDrawing,
} from "./drawing-css"
import { isStyleAttribute, type DrawingNames } from "./drawing-css-values"

export type SanitizeSvgResult =
  | { svg: string; viewBox?: string }
  | { error: string }

type SvgAstNode =
  | { type: "text"; value: string }
  | { type: "element"; tag: string; attrs: Map<string, string>; children: SvgAstNode[] }

const SVG_NS = "http://www.w3.org/2000/svg"
const XLINK_NS = "http://www.w3.org/1999/xlink"

const ALLOWED_ELEMENTS = new Set([
  "svg",
  "g",
  "defs",
  "symbol",
  "use",
  "title",
  "desc",
  "path",
  "circle",
  "ellipse",
  "rect",
  "line",
  "polyline",
  "polygon",
  "text",
  "tspan",
  "textPath",
  "linearGradient",
  "radialGradient",
  "stop",
  "clipPath",
  "mask",
  "pattern",
  "marker",
  "filter",
  "feGaussianBlur",
  "feDropShadow",
  "feOffset",
  "feBlend",
  "feColorMatrix",
  "feMerge",
  "feMergeNode",
  "style",
])

const HREF_ALLOWED_ELEMENTS = new Set([
  "use",
  "textPath",
  "linearGradient",
  "radialGradient",
  "pattern",
])

const ALLOWED_ATTRS = new Set([
  // Structural & core
  "id",
  "class",
  "lang",
  "role",
  "style",
  "tabindex",
  "version",
  "xmlns",
  "xmlns:xlink",
  "xml:space",
  // Viewport & geometry
  "viewBox",
  "preserveAspectRatio",
  "width",
  "height",
  "x",
  "y",
  "x1",
  "y1",
  "x2",
  "y2",
  "cx",
  "cy",
  "r",
  "rx",
  "ry",
  "dx",
  "dy",
  "d",
  "points",
  "pathLength",
  "transform",
  "transform-origin",
  // References (strictly validated per-element below)
  "href",
  "xlink:href",
  // Paint & presentation
  "fill",
  "fill-opacity",
  "fill-rule",
  "stroke",
  "stroke-width",
  "stroke-opacity",
  "stroke-linecap",
  "stroke-linejoin",
  "stroke-miterlimit",
  "stroke-dasharray",
  "stroke-dashoffset",
  "opacity",
  "color",
  "display",
  "visibility",
  "overflow",
  "clip-path",
  "clip-rule",
  "mask",
  "filter",
  "vector-effect",
  "shape-rendering",
  "image-rendering",
  "text-rendering",
  "color-interpolation",
  "color-interpolation-filters",
  "paint-order",
  "mix-blend-mode",
  "isolation",
  // Typography
  "font-family",
  "font-size",
  "font-weight",
  "font-style",
  "font-variant",
  "letter-spacing",
  "word-spacing",
  "text-anchor",
  "dominant-baseline",
  "alignment-baseline",
  "baseline-shift",
  "text-decoration",
  "textLength",
  "lengthAdjust",
  "startOffset",
  "method",
  "spacing",
  "side",
  "writing-mode",
  "direction",
  "unicode-bidi",
  "rotate",
  // Gradients, patterns, clips, masks, markers, filters
  "gradientUnits",
  "gradientTransform",
  "spreadMethod",
  "fx",
  "fy",
  "fr",
  "offset",
  "stop-color",
  "stop-opacity",
  "clipPathUnits",
  "maskUnits",
  "maskContentUnits",
  "patternUnits",
  "patternContentUnits",
  "patternTransform",
  "markerWidth",
  "markerHeight",
  "markerUnits",
  "refX",
  "refY",
  "orient",
  "marker-start",
  "marker-mid",
  "marker-end",
  "filterUnits",
  "primitiveUnits",
  "stdDeviation",
  "in",
  "in2",
  "result",
  "mode",
  "type",
  "values",
  "flood-color",
  "flood-opacity",
  "edgeMode",
])

const VALID_ID_RE = /^[A-Za-z_][\w.-]*$/
const FRAGMENT_HREF_RE = /^#([A-Za-z_][\w.-]*)$/
const ARIA_ATTR_RE = /^aria-[a-z-]+$/
const VIEWBOX_RE =
  /^\s*(-?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?)(?:[\s,]+(-?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?)){3}\s*$/i
const NUMERIC_DIM_RE = /^\s*(\d+(?:\.\d+)?)(?:px)?\s*$/i

let autoPrefixSeq = 0

function normalizePrefix(idPrefix?: string): string {
  const cleaned = (idPrefix ?? "").replace(/[^A-Za-z0-9_-]/g, "")
  if (!cleaned) {
    return `ton-svg-${++autoPrefixSeq}-`
  }
  return /[-_]$/.test(cleaned) ? cleaned : `${cleaned}-`
}

/* ── Entity decoding / encoding ─────────────────────────────────────────── */

const NAMED_ENTITIES: Record<string, string> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: " ",
}

function decodeXmlEntities(input: string): string {
  return input.replace(/&(?:#(\d+)|#x([0-9a-fA-F]+)|([A-Za-z]+));/g, (match, dec, hex, name) => {
    if (dec !== undefined) {
      const code = Number.parseInt(dec, 10)
      return Number.isFinite(code) && code > 0 && code <= 0x10ffff
        ? String.fromCodePoint(code)
        : ""
    }
    if (hex !== undefined) {
      const code = Number.parseInt(hex, 16)
      return Number.isFinite(code) && code > 0 && code <= 0x10ffff
        ? String.fromCodePoint(code)
        : ""
    }
    if (name !== undefined && name in NAMED_ENTITIES) {
      return NAMED_ENTITIES[name]!
    }
    return match
  })
}

function escapeXmlAttr(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/"/g, "&quot;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
}

function escapeXmlText(value: string): string {
  return value.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
}

/* ── Dangerous values ───────────────────────────────────────────────────── */

function hasDangerousSchemeOrExpr(value: string): boolean {
  const compact = value.replace(/[\x00-\x20\x7f]+/g, "").toLowerCase()
  return /javascript:|vbscript:|data:text\/html|data:image\/svg|expression\(/.test(compact)
}

/* ── Prolog validation & cleaning ───────────────────────────────────────── */

function preprocessXml(raw: string): { xml: string } | { error: string } {
  const trimmed = raw.trim()
  if (!trimmed) return { error: "Empty SVG input" }

  if (/<!\s*entity\b/i.test(trimmed)) {
    return { error: "DTD entities are not allowed in SVG" }
  }
  // Reject DOCTYPE with internal subset (`<!DOCTYPE svg [ ... ]>`).
  if (/<!\s*doctype\b[^>]*\[/i.test(trimmed)) {
    return { error: "DTD internal subsets are not allowed in SVG" }
  }

  // Strip XML declarations, harmless external-free DOCTYPEs, and comments.
  const cleaned = trimmed
    .replace(/<\?xml\b[\s\S]*?\?>/gi, "")
    .replace(/<!\s*doctype\b[^>]*>/gi, "")
    .replace(/<!--[\s\S]*?-->/g, "")
    .trim()

  if (!cleaned) return { error: "Empty SVG input" }
  return { xml: cleaned }
}

/* ── Parser 1: Browser DOMParser ────────────────────────────────────────── */

function domElementToAst(el: Element): SvgAstNode {
  const rawTag = el.localName || el.tagName
  const attrs = new Map<string, string>()
  for (let i = 0; i < el.attributes.length; i++) {
    const attr = el.attributes[i]!
    attrs.set(attr.name, attr.value)
  }
  const children: SvgAstNode[] = []
  for (let i = 0; i < el.childNodes.length; i++) {
    const child = el.childNodes[i]!
    if (child.nodeType === 1) {
      const childEl = child as Element
      // Drop elements in foreign XML namespaces (e.g. XHTML `<html:script>`).
      if (childEl.namespaceURI && childEl.namespaceURI !== SVG_NS) continue
      children.push(domElementToAst(childEl))
    } else if (child.nodeType === 3 || child.nodeType === 4) {
      const val = child.nodeValue ?? ""
      if (val) children.push({ type: "text", value: val })
    }
  }
  return { type: "element", tag: rawTag, attrs, children }
}

function parseWithDomParser(xml: string): { root: SvgAstNode } | { error: string } {
  const parser = new DOMParser()
  const doc = parser.parseFromString(xml, "image/svg+xml")
  if (doc.getElementsByTagName("parsererror").length > 0) {
    return { error: "Malformed SVG XML" }
  }
  const rootEl = doc.documentElement
  if (!rootEl || (rootEl.localName || rootEl.tagName) !== "svg") {
    return { error: "Root element must be <svg>" }
  }
  if (rootEl.namespaceURI && rootEl.namespaceURI !== SVG_NS) {
    return { error: "Root element must be in the SVG namespace" }
  }
  return { root: domElementToAst(rootEl) }
}

/* ── Parser 2: Pure XML fallback parser (non-DOM environments) ──────────── */

function parseWithFallbackXmlParser(xml: string): { root: SvgAstNode } | { error: string } {
  const len = xml.length
  let pos = 0
  const stack: Array<Extract<SvgAstNode, { type: "element" }>> = []
  let root: Extract<SvgAstNode, { type: "element" }> | null = null

  const skipWs = () => {
    while (pos < len && /\s/.test(xml[pos]!)) pos++
  }

  while (pos < len) {
    const lt = xml.indexOf("<", pos)
    if (lt === -1) {
      const tail = xml.slice(pos)
      if (tail.trim()) {
        if (stack.length === 0) return { error: "Unexpected text outside root <svg>" }
        stack[stack.length - 1]!.children.push({ type: "text", value: decodeXmlEntities(tail) })
      }
      break
    }

    if (lt > pos) {
      const text = xml.slice(pos, lt)
      if (stack.length > 0) {
        stack[stack.length - 1]!.children.push({ type: "text", value: decodeXmlEntities(text) })
      } else if (text.trim()) {
        return { error: "Unexpected text before root <svg>" }
      }
    }

    pos = lt

    // CDATA section
    if (xml.startsWith("<![CDATA[", pos)) {
      const end = xml.indexOf("]]>", pos + 9)
      if (end === -1) return { error: "Unterminated CDATA section" }
      if (stack.length === 0) return { error: "CDATA outside root element" }
      const content = xml.slice(pos + 9, end)
      if (content) {
        stack[stack.length - 1]!.children.push({ type: "text", value: content })
      }
      pos = end + 3
      continue
    }

    // Comments or processing instructions
    if (xml.startsWith("<!--", pos)) {
      const end = xml.indexOf("-->", pos + 4)
      if (end === -1) return { error: "Unterminated XML comment" }
      pos = end + 3
      continue
    }
    if (xml.startsWith("<?", pos)) {
      const end = xml.indexOf("?>", pos + 2)
      if (end === -1) return { error: "Unterminated processing instruction" }
      pos = end + 2
      continue
    }
    if (xml.startsWith("<!", pos)) {
      return { error: "Unexpected XML declaration inside SVG" }
    }

    // Closing tag
    if (xml.startsWith("</", pos)) {
      pos += 2
      const nameStart = pos
      while (pos < len && /[A-Za-z0-9_.:-]/.test(xml[pos]!)) pos++
      const closeTag = xml.slice(nameStart, pos)
      skipWs()
      if (xml[pos] !== ">") return { error: `Malformed closing tag </${closeTag}>` }
      pos++
      const open = stack.pop()
      if (!open || open.tag !== closeTag) {
        return { error: `Mismatched closing tag </${closeTag}>` }
      }
      continue
    }

    // Opening tag
    pos += 1 // skip "<"
    const tagStart = pos
    while (pos < len && /[A-Za-z0-9_.:-]/.test(xml[pos]!)) pos++
    const rawTag = xml.slice(tagStart, pos)
    if (!rawTag || !/^[A-Za-z_][A-Za-z0-9_.:-]*$/.test(rawTag)) {
      return { error: "Invalid XML tag name" }
    }

    const attrs = new Map<string, string>()
    let selfClosing = false

    while (pos < len) {
      skipWs()
      if (xml.startsWith("/>", pos)) {
        selfClosing = true
        pos += 2
        break
      }
      if (xml[pos] === ">") {
        pos += 1
        break
      }

      const attrStart = pos
      while (pos < len && /[A-Za-z0-9_.:-]/.test(xml[pos]!)) pos++
      const attrName = xml.slice(attrStart, pos)
      if (!attrName) return { error: `Malformed attribute in <${rawTag}>` }

      skipWs()
      if (xml[pos] !== "=") return { error: `Expected '=' after attribute ${attrName}` }
      pos += 1
      skipWs()

      const quote = xml[pos]
      if (quote !== '"' && quote !== "'") {
        return { error: `Attribute ${attrName} must be quoted` }
      }
      pos += 1
      const valStart = pos
      const valEnd = xml.indexOf(quote, pos)
      if (valEnd === -1) return { error: `Unterminated attribute ${attrName}` }
      const rawVal = xml.slice(valStart, valEnd)
      if (rawVal.includes("<")) return { error: `Invalid '<' in attribute ${attrName}` }
      attrs.set(attrName, decodeXmlEntities(rawVal))
      pos = valEnd + 1
    }

    const node: Extract<SvgAstNode, { type: "element" }> = {
      type: "element",
      tag: rawTag,
      attrs,
      children: [],
    }

    if (stack.length === 0) {
      if (root !== null) return { error: "Multiple root elements in SVG" }
      root = node
    } else {
      stack[stack.length - 1]!.children.push(node)
    }

    if (!selfClosing) {
      stack.push(node)
    }
  }

  if (stack.length > 0) {
    return { error: `Unclosed tag <${stack[stack.length - 1]!.tag}>` }
  }
  if (!root || root.tag !== "svg") {
    return { error: "Root element must be <svg>" }
  }
  return { root }
}

/* ── Unified AST sanitizer & serializer ─────────────────────────────────── */

const textOf = (node: Extract<SvgAstNode, { type: "element" }>) => node.children.map((c) => (c.type === "text" ? c.value : "")).join("")

/** The CSS of a drawing: its style sheets, and what stands in `style` attributes. */
function collectCss(node: SvgAstNode, out: string[]): string[] {
  if (node.type !== "element" || !ALLOWED_ELEMENTS.has(node.tag)) return out
  const style = node.attrs.get("style")
  if (style) out.push(style)
  if (node.tag === "style") out.push(textOf(node))
  for (const child of node.children) collectCss(child, out)
  return out
}

function sanitizeElement(
  node: Extract<SvgAstNode, { type: "element" }>,
  names: DrawingNames,
  state: { usesXlink: boolean },
  whole: boolean
): Extract<SvgAstNode, { type: "element" }> | null {
  if (!ALLOWED_ELEMENTS.has(node.tag)) return null

  const { prefix } = names
  const cleanAttrs = new Map<string, string>()

  for (const [name, rawValue] of node.attrs.entries()) {
    // Reject all event handlers (`on*`) case-insensitively.
    if (/^on/i.test(name)) continue

    // Check attribute allowlist.
    const isAria = ARIA_ATTR_RE.test(name)
    if (!isAria && !ALLOWED_ATTRS.has(name)) continue

    // Namespace attributes
    if (name === "xmlns") {
      if (rawValue.trim() === SVG_NS) cleanAttrs.set("xmlns", SVG_NS)
      continue
    }
    if (name === "xmlns:xlink") {
      if (rawValue.trim() === XLINK_NS) cleanAttrs.set("xmlns:xlink", XLINK_NS)
      continue
    }

    if (name === "style") {
      const safeInline = cleanStyleAttribute(rawValue, names, whole)
      if (safeInline) cleanAttrs.set("style", safeInline)
      continue
    }

    if (name === "class") {
      const classes = cleanClasses(rawValue, names)
      if (classes) cleanAttrs.set("class", classes)
      continue
    }

    // `fill`, `transform` and the like are CSS as well, with its escapes and comments.
    if (isStyleAttribute(name)) {
      const value = cleanStyleValue(name, rawValue, names, whole)
      if (value !== null) cleanAttrs.set(name, value)
      continue
    }

    // Reject dangerous URI schemes & CSS expressions anywhere in remaining attribute values.
    if (hasDangerousSchemeOrExpr(rawValue)) continue

    // Handle `id`
    if (name === "id") {
      const trimmedId = rawValue.trim()
      if (VALID_ID_RE.test(trimmedId)) {
        cleanAttrs.set("id", `${prefix}${trimmedId}`)
      }
      continue
    }

    // Handle `href` / `xlink:href` — strictly internal `#fragment` on allowlisted elements only.
    if (name === "href" || name === "xlink:href") {
      if (!HREF_ALLOWED_ELEMENTS.has(node.tag)) continue
      const frag = FRAGMENT_HREF_RE.exec(rawValue.trim())
      if (!frag) continue
      cleanAttrs.set(name, `#${prefix}${frag[1]}`)
      if (name === "xlink:href") state.usesXlink = true
      continue
    }

    // What is left are numbers, paths and words. None of them needs an escape or a function that loads something.
    if (/\\|url\s*\(/i.test(rawValue)) continue
    cleanAttrs.set(name, rawValue)
  }

  // Handle `<style>` children via CSS sanitizer
  if (node.tag === "style") {
    const safeCss = cleanStyleSheet(textOf(node), names)
    if (!safeCss) return null
    return {
      type: "element",
      tag: "style",
      attrs: cleanAttrs,
      children: [{ type: "text", value: safeCss }],
    }
  }

  const cleanChildren: SvgAstNode[] = []
  for (const child of node.children) {
    if (child.type === "text") {
      cleanChildren.push(child)
    } else {
      const sanitizedChild = sanitizeElement(child, names, state, false)
      if (sanitizedChild) cleanChildren.push(sanitizedChild)
    }
  }

  return {
    type: "element",
    tag: node.tag,
    attrs: cleanAttrs,
    children: cleanChildren,
  }
}

function serializeAst(node: SvgAstNode): string {
  if (node.type === "text") {
    return escapeXmlText(node.value)
  }
  let attrsStr = ""
  for (const [k, v] of node.attrs.entries()) {
    attrsStr += ` ${k}="${escapeXmlAttr(v)}"`
  }
  if (node.children.length === 0) {
    return `<${node.tag}${attrsStr}/>`
  }
  const inner =
    node.tag === "style"
      ? node.children
          .map((c) => (c.type === "text" ? c.value.replace(/</g, "") : ""))
          .join("")
      : node.children.map(serializeAst).join("")
  return `<${node.tag}${attrsStr}>${inner}</${node.tag}>`
}

/**
 * Sanitize untrusted SVG markup into safe inline SVG with prefixed element IDs.
 * Rejects malformed XML, non-SVG roots, scripts, foreignObject, embedded objects,
 * event handlers, external references, and dangerous CSS rules.
 */
export function sanitizeSvg(raw: string, idPrefix?: string): SanitizeSvgResult {
  const prep = preprocessXml(raw)
  if ("error" in prep) return prep

  const parsed =
    typeof DOMParser !== "undefined"
      ? parseWithDomParser(prep.xml)
      : parseWithFallbackXmlParser(prep.xml)

  if ("error" in parsed) return parsed
  if (parsed.root.type !== "element" || parsed.root.tag !== "svg") {
    return { error: "Root element must be <svg>" }
  }

  const names = namesOfDrawing(normalizePrefix(idPrefix), collectCss(parsed.root, []))
  const state = { usesXlink: false }
  const cleanRoot = sanitizeElement(parsed.root, names, state, true)
  if (!cleanRoot) {
    return { error: "SVG root element could not be sanitized" }
  }

  cleanRoot.attrs.set("xmlns", SVG_NS)
  cleanRoot.attrs.set(DRAWING_MARK, names.prefix)
  const size = sizeOfDrawing(parsed.root.attrs.get("style") ?? "")
  const width = size.width ?? cleanRoot.attrs.get("width")
  const known = width && NUMERIC_DIM_RE.test(width) ? Number.parseFloat(width) : Infinity
  if (size.maxWidth !== undefined && size.maxWidth < known) cleanRoot.attrs.set("width", String(size.maxWidth))
  else if (size.width) cleanRoot.attrs.set("width", size.width)
  if (size.height && !cleanRoot.attrs.has("viewBox")) cleanRoot.attrs.set("height", size.height)
  if (state.usesXlink) {
    cleanRoot.attrs.set("xmlns:xlink", XLINK_NS)
  }

  let viewBox: string | undefined
  const rawViewBox = cleanRoot.attrs.get("viewBox")
  if (rawViewBox && VIEWBOX_RE.test(rawViewBox)) {
    viewBox = rawViewBox.trim()
    cleanRoot.attrs.set("viewBox", viewBox)
  } else {
    if (rawViewBox !== undefined) cleanRoot.attrs.delete("viewBox")
    const wMatch = NUMERIC_DIM_RE.exec(cleanRoot.attrs.get("width") ?? "")
    const hMatch = NUMERIC_DIM_RE.exec(cleanRoot.attrs.get("height") ?? "")
    if (wMatch && hMatch) {
      const w = Number(wMatch[1])
      const h = Number(hMatch[1])
      if (Number.isFinite(w) && Number.isFinite(h) && w > 0 && h > 0) {
        viewBox = `0 0 ${w} ${h}`
        cleanRoot.attrs.set("viewBox", viewBox)
      }
    }
  }

  const svg = serializeAst(cleanRoot)
  return viewBox ? { svg, viewBox } : { svg }
}

/** Extract the text of the first `<title>` element in an SVG string, if non-empty. */
export function getSvgTitle(svg: string): string | undefined {
  const match = /<title(?:\s[^>]*)?>([\s\S]*?)<\/title>/i.exec(svg)
  if (!match) return undefined
  const text = decodeXmlEntities(match[1] ?? "").replace(/\s+/g, " ").trim()
  return text || undefined
}
