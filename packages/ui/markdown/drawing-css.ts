/**
 * The CSS of a drawing holds only inside that drawing (TON-642). A style sheet in the page is one for the whole page, so every selector
 * gets the drawing's mark, and its classes, ids, animations and custom properties get the drawing's prefix.
 */
import { behindBracket, isSign, readCss, splitAt, trimSpace, type CssToken } from "./css-tokens"
import { cleanDeclaration, cleanString, isAnimationWord, type CleanDeclaration, type DrawingNames } from "./drawing-css-values"

/** The attribute on the `<svg>` of a drawing. No source can set it: it is not among the attributes that a drawing may have. */
export const DRAWING_MARK = "data-drawing"

const MAX_CSS = 200_000
const MAX_NESTING = 4
const MAX_SELECTOR_TOKENS = 2_000
/** Rules in rules repeat the selectors around them, so a short text can grow without end. This many tokens are written for one drawing. */
const MAX_WORK = 400_000

const words = (list: string) => new Set(list.trim().split(/\s+/))
const STATES = words(`hover active focus focus-visible focus-within first-child last-child only-child first-of-type last-of-type
  only-of-type empty link visited enabled disabled checked`)
const COUNTED = words("nth-child nth-last-child nth-of-type nth-last-of-type")
const TAKES_SELECTORS = words("is not where has")
const OWN_SIZE = /^(\d+(?:\.\d+)?)(px|%)?$/i

const mark = (names: DrawingNames) => `[${DRAWING_MARK}="${names.prefix}"]`

/* ── Selectors ──────────────────────────────────────────────────────────── */

function cleanAttributeSelector(tokens: readonly CssToken[]): string | null {
  let out = ""
  for (const token of trimSpace(tokens)) {
    if (token.type === "space") out += " "
    else if (token.type === "ident") out += token.value
    else if (token.type === "string") {
      const text = cleanString(token.value)
      if (text === null) return null
      out += text
    } else if (isSign(token, "=", "~", "|", "^", "$", "*")) out += (token as { value: string }).value
    else return null
  }
  return `[${out}]`
}

/** One selector without its commas. null: something in it isn't on the list, and then it holds nowhere. */
function cleanSelector(source: readonly CssToken[], names: DrawingNames, relative: boolean, depth = 0): string | null {
  const tokens = trimSpace(source)
  if (depth > 2 * MAX_NESTING || tokens.length === 0 || tokens.length > MAX_SELECTOR_TOKENS) return null
  let out = ""
  let started = false // something stands in the present compound
  let combined = relative // a combinator, or the start of a relative selector, stands right before
  for (let i = 0; i < tokens.length; ) {
    const token = tokens[i]!
    if (token.type === "space" || isSign(token, ">", "+", "~")) {
      let sign = ""
      for (; i < tokens.length && (tokens[i]!.type === "space" || isSign(tokens[i], ">", "+", "~")); i++) {
        if (tokens[i]!.type === "space") continue
        if (sign) return null
        sign = (tokens[i] as { value: string }).value
      }
      if (!started && !combined) return null
      out += sign ? ` ${sign} ` : " "
      started = false
      combined = true
      continue
    }
    if (token.type === "ident" || isSign(token, "*")) {
      if (started) return null
      const name = (token as { value: string }).value
      out += /^(?:html|body)$/i.test(name) ? mark(names) : name
      i++
    } else if (token.type === "hash") {
      out += `#${names.diagram ? "" : names.prefix}${token.value}`
      i++
    } else if (isSign(token, ".")) {
      const name = tokens[i + 1]
      if (name?.type !== "ident") return null
      out += `.${names.prefix}${name.value}`
      i += 2
    } else if (isSign(token, "[")) {
      const end = behindBracket(tokens, i)
      const attribute = isSign(tokens[end - 1], "]") ? cleanAttributeSelector(tokens.slice(i + 1, end - 1)) : null
      if (attribute === null) return null
      out += attribute
      i = end
    } else if (isSign(token, ":")) {
      const name = tokens[i + 1]
      if (name?.type === "ident") {
        const state = name.value.toLowerCase()
        if (state === "root") out += mark(names)
        else if (STATES.has(state)) out += `:${state}`
        else return null
        i += 2
      } else if (name?.type === "function") {
        const end = behindBracket(tokens, i + 1)
        const inner = tokens.slice(i + 2, isSign(tokens[end - 1], ")") ? end - 1 : end)
        const kind = name.value.toLowerCase()
        const argument = COUNTED.has(kind) ? cleanCount(inner) : TAKES_SELECTORS.has(kind) ? cleanSelectorArgument(inner, names, kind === "has", depth + 1) : null
        if (argument === null) return null
        out += `:${kind}(${argument})`
        i = end
      } else return null // `::before` and the like: a drawing has none of these boxes
    } else return null
    started = true
    combined = false
  }
  return started ? out : null
}

function cleanCount(tokens: readonly CssToken[]): string | null {
  let out = ""
  for (const token of trimSpace(tokens)) {
    if (token.type === "space") out += " "
    else if (token.type === "number" || (token.type === "ident" && /^(?:even|odd|-?n(?:-\d*)?)$/i.test(token.value))) out += token.value
    else if (isSign(token, "+", "-")) out += (token as { value: string }).value
    else return null
  }
  return out || null
}

function cleanSelectorArgument(tokens: readonly CssToken[], names: DrawingNames, relative: boolean, depth: number): string | null {
  const parts = splitAt(tokens, ",").map((part) => cleanSelector(part, names, relative, depth))
  return parts.includes(null) ? null : parts.join(", ")
}

/** The selectors of a rule in another one, with the outer ones in the place of `&`. */
function insideOf(parents: readonly CssToken[][], selector: readonly CssToken[], work: { left: number }): CssToken[] {
  const outer: CssToken[] = [{ type: "sign", value: ":" }, { type: "function", value: "is" }]
  parents.forEach((parent, i) => outer.push(...(i > 0 ? [{ type: "sign", value: "," } as const] : []), ...parent))
  outer.push({ type: "sign", value: ")" })
  const size = selector.length + outer.length * Math.max(1, selector.filter((token) => isSign(token, "&")).length)
  if ((work.left -= size) < 0 || size > MAX_SELECTOR_TOKENS) return [] // and then it holds nowhere
  if (!selector.some((token) => isSign(token, "&"))) return [...outer, { type: "space" }, ...trimSpace(selector)]
  return selector.flatMap((token) => (isSign(token, "&") ? outer : [token]))
}

/* ── Rules ──────────────────────────────────────────────────────────────── */

/** `name: value` */
function readDeclaration(tokens: readonly CssToken[], names: DrawingNames): CleanDeclaration | null {
  const part = trimSpace(tokens)
  const name = part[0]
  if (name?.type !== "ident") return null
  const rest = trimSpace(part.slice(1))
  return isSign(rest[0], ":") ? cleanDeclaration(name.value, rest.slice(1), names) : null
}

/** What stands in front of a block or a semicolon, and the block. */
function* statements(tokens: readonly CssToken[]): Generator<{ head: CssToken[]; block?: CssToken[] }> {
  let head: CssToken[] = []
  for (let i = 0; i < tokens.length; ) {
    const token = tokens[i]!
    if (isSign(token, "{")) {
      const end = behindBracket(tokens, i)
      yield { head: trimSpace(head), block: tokens.slice(i + 1, isSign(tokens[end - 1], "}") ? end - 1 : end) }
      head = []
      i = end
    } else if (isSign(token, ";")) {
      yield { head: trimSpace(head) }
      head = []
      i++
    } else {
      const end = token.type === "function" || isSign(token, "(", "[") ? behindBracket(tokens, i) : i + 1
      head.push(...tokens.slice(i, end))
      i = end
    }
  }
  yield { head: trimSpace(head) }
}

/** The condition of `@media` and `@supports`: words, numbers and brackets. */
function cleanCondition(tokens: readonly CssToken[]): string | null {
  let out = ""
  for (const token of trimSpace(tokens)) {
    if (token.type === "space") out += " "
    else if (token.type === "ident" || token.type === "number") out += /[\w%)]$/.test(out) ? ` ${token.value}` : token.value
    else if (isSign(token, "(", ")", ":", ",", ">", "=", "/")) out += (token as { value: string }).value
    else return null
  }
  return out || null
}

function cleanKeyframes(block: readonly CssToken[], names: DrawingNames): { css: string; moves: boolean } {
  let moves = false
  const steps: string[] = []
  for (const { head, block: body } of statements(block)) {
    if (!body) continue
    const at = splitAt(head, ",").map((part) => trimSpace(part))
    const step = at.map(([token, more]) => (more ? "" : token?.type === "number" && token.value.endsWith("%") ? token.value : token?.type === "ident" && /^(?:from|to)$/i.test(token.value) ? token.value : ""))
    if (step.includes("")) continue
    const declarations = [...statements(body)].filter((s) => !s.block).map((s) => readDeclaration(s.head, names))
    const kept = declarations.filter((d): d is CleanDeclaration => d !== null && !d.css.startsWith("animation"))
    if (kept.length === 0) continue
    moves ||= kept.some((d) => d.inside)
    steps.push(`${step.join(", ")} { ${kept.map((d) => d.css.replace(/ !important$/, "")).join("; ")} }`)
  }
  return { css: steps.join(" "), moves }
}

const isKeyframes = (head: readonly CssToken[]) => head[0]?.type === "at" && /^(?:-webkit-)?keyframes$/i.test(head[0].value)

function keyframesName(head: readonly CssToken[]): string | null {
  const name = trimSpace(head.slice(1))
  return name.length === 1 && name[0]!.type === "ident" && !isAnimationWord(name[0]!.value) ? name[0]!.value : null
}

function cleanRules(tokens: readonly CssToken[], names: DrawingNames, parents: readonly CssToken[][] | null, depth: number, work: { left: number }): string[] {
  if (depth > MAX_NESTING || work.left < 0) return []
  const out: string[] = []
  const own: CleanDeclaration[] = []
  const nested: string[] = []
  for (const { head, block } of statements(tokens)) {
    if (!block) {
      const declaration = parents ? readDeclaration(head, names) : null // a semicolon outside a rule ends @import and the like
      if (declaration) own.push(declaration)
      continue
    }
    const first = head[0]
    if (first?.type === "at") {
      const kind = first.value.toLowerCase()
      if (kind === "media" || kind === "supports") {
        const condition = cleanCondition(head.slice(1))
        const inner = condition ? cleanRules(block, names, parents, depth + 1, work) : []
        if (inner.length > 0) nested.push(`@${kind} ${condition} { ${inner.join("\n")} }`)
      } else if (isKeyframes(head)) {
        const name = keyframesName(head)
        const { css } = cleanKeyframes(block, names)
        if (name && css) nested.push(`@keyframes ${names.prefix}${name} { ${css} }`)
      }
      continue
    }
    const selectors = splitAt(head, ",").map((part) => (parents && work.left > 0 ? insideOf(parents, part, work) : parents ? [] : trimSpace(part)))
    nested.push(...cleanRules(block, names, selectors, depth + 1, work))
  }
  if (parents && own.length > 0) {
    const selectors = parents.map((parent) => cleanSelector(parent, names, false)).filter((s): s is string => s !== null)
    const write = (which: CleanDeclaration[], where: string) => {
      if (which.length > 0 && selectors.length > 0) out.push(`${selectors.map((s) => s + where).join(", ")} { ${which.map((d) => d.css).join("; ")} }`)
    }
    write(own.filter((d) => !d.inside), `:where(${mark(names)}, ${mark(names)} *)`)
    write(own.filter((d) => d.inside), `:where(${mark(names)} *)`)
  }
  return [...out, ...nested]
}

/* ── What the sanitizers use ────────────────────────────────────────────── */

/** The names that the style sheets and style attributes of one drawing set themselves. */
export function namesOfDrawing(prefix: string, css: readonly string[], diagram = false): DrawingNames {
  const variables = new Set<string>()
  const animations = new Map<string, boolean>()
  const names: DrawingNames = { prefix, variables, animations, diagram }
  const look = (tokens: readonly CssToken[], depth: number) => {
    for (const { head, block } of statements(tokens)) {
      const first = head[0]
      if (!block && first?.type === "ident" && first.value.startsWith("--")) variables.add(first.value)
      if (!block || depth > MAX_NESTING) continue
      const name = isKeyframes(head) ? keyframesName(head) : null
      if (name) animations.set(name, cleanKeyframes(block, names).moves || animations.get(name) === true)
      else look(block, depth + 1)
    }
  }
  for (const source of css) if (source.length <= MAX_CSS) look(readCss(source), 0)
  return names
}

export function cleanStyleSheet(css: string, names: DrawingNames): string {
  return css.length > MAX_CSS ? "" : cleanRules(readCss(css), names, null, 0, { left: MAX_WORK }).join("\n")
}

/** A `style` attribute. `whole`: it is on the drawing itself, which nothing may move. */
export function cleanStyleAttribute(css: string, names: DrawingNames, whole: boolean): string {
  const out: string[] = []
  for (const { head, block } of statements(readCss(css))) {
    const declaration = block ? null : readDeclaration(head, names)
    if (declaration && !(whole && declaration.inside)) out.push(declaration.css)
  }
  return out.join("; ")
}

export function cleanStyleValue(attribute: string, value: string, names: DrawingNames, whole: boolean): string | null {
  // As an attribute it has a grammar of its own (`translate(5-3)`), and numbers in brackets are all there is to it.
  if (attribute === "transform") return !whole && /^[\w\s.,()+-]*$/.test(value) ? value : null
  const declaration = cleanDeclaration(attribute, readCss(value), names)
  return declaration && !(whole && declaration.inside) ? declaration.css.slice(attribute.length + 2) : null
}

/** Classes with the drawing's prefix: the page's own classes, which can place things, don't fit them. */
export function cleanClasses(value: string, names: DrawingNames): string {
  return value.split(/\s+/).filter(Boolean).map((name) => names.prefix + name).join(" ")
}

/**
 * The size that a drawing gives itself in the `style` of its `<svg>`. Sizes in CSS are left out, so it goes into the attributes, and the
 * frame still limits it.
 */
export function sizeOfDrawing(css: string): { width?: string; maxWidth?: number; height?: string } {
  const sizes = new Map<string, string>()
  for (const { head } of statements(readCss(css))) {
    const [name, colon, size, ...more] = head.filter((token) => token.type !== "space")
    if (name?.type === "ident" && isSign(colon, ":") && size?.type === "number" && more.length === 0 && OWN_SIZE.test(size.value)) {
      sizes.set(name.value.toLowerCase(), size.value.replace(/px$/i, ""))
    }
  }
  const most = sizes.get("max-width")
  return { width: sizes.get("width"), height: sizes.get("height"), maxWidth: most && !most.endsWith("%") ? Number(most) : undefined }
}
