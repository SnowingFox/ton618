/**
 * The tokens of a piece of CSS, as a browser reads them: comments are gone and escapes are decoded. The filter of a drawing's CSS
 * (drawing-css.ts) checks tokens and writes its output from them, so nothing gets through that it did not read itself.
 */

export type CssToken =
  | { type: "space" }
  /** ident, function name (without its bracket), at-keyword and hash (without their sign), number with its unit */
  | { type: "ident" | "function" | "at" | "hash" | "number"; value: string }
  | { type: "string" | "url"; value: string }
  /** one of `{}()[];:,` or another single character */
  | { type: "sign"; value: string }
  /** something that a browser would drop, or that can't be written out again */
  | { type: "bad" }

const NAME_CHAR = /[A-Za-z0-9_\u0080-\uffff-]/
const NAME = /^-?-?[A-Za-z_\u0080-\uffff][A-Za-z0-9_\u0080-\uffff-]*$/
const NUMBER = /[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?/y
const SPACE = /[ \t\n]/

function readEscape(css: string, at: number): { char: string; end: number } | null {
  const hex = /[0-9a-fA-F]{1,6}/y
  hex.lastIndex = at + 1
  const found = hex.exec(css)
  if (found) {
    let end = hex.lastIndex
    if (SPACE.test(css[end] ?? "")) end++
    const code = Number.parseInt(found[0], 16)
    return { char: code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : "\ufffd", end }
  }
  const char = css[at + 1]
  return char === undefined || char === "\n" ? null : { char, end: at + 2 }
}

function readName(css: string, at: number): { name: string; end: number } {
  let name = ""
  let end = at
  while (end < css.length) {
    if (css[end] === "\\") {
      const escape = readEscape(css, end)
      if (!escape) break
      name += escape.char
      end = escape.end
    } else if (NAME_CHAR.test(css[end]!)) {
      name += css[end++]
    } else break
  }
  return { name, end }
}

function readString(css: string, at: number): { value: string | null; end: number } {
  const quote = css[at]
  let value = ""
  let end = at + 1
  while (end < css.length && css[end] !== quote) {
    if (css[end] === "\n") return { value: null, end }
    if (css[end] === "\\") {
      if (css[end + 1] === "\n") {
        end += 2
        continue
      }
      const escape = readEscape(css, end)
      if (!escape) return { value: null, end: css.length }
      value += escape.char
      end = escape.end
    } else value += css[end++]
  }
  return { value, end: end + 1 }
}

/** What stands in `url(…)`, with or without quotes. `at` is behind the bracket. */
function readUrl(css: string, at: number): { token: CssToken; end: number } {
  const close = css.indexOf(")", at)
  const end = close === -1 ? css.length : close + 1
  let from = at
  while (SPACE.test(css[from] ?? "")) from++
  if (css[from] === '"' || css[from] === "'") {
    const text = readString(css, from)
    let after = text.end
    while (SPACE.test(css[after] ?? "")) after++
    if (text.value !== null && (css[after] === ")" || after >= css.length)) return { token: { type: "url", value: text.value }, end: after + 1 }
    return { token: { type: "bad" }, end: Math.max(end, after) }
  }
  const raw = css.slice(from, close === -1 ? css.length : close).trim()
  return { token: /[\s"'(\\]/.test(raw) ? { type: "bad" } : { type: "url", value: raw }, end }
}

export function readCss(source: string): CssToken[] {
  const css = source.replace(/\r\n?|\f/g, "\n").replace(/\0/g, "\ufffd")
  const out: CssToken[] = []
  let at = 0
  while (at < css.length) {
    const char = css[at]!
    if (css.startsWith("/*", at)) {
      const end = css.indexOf("*/", at + 2)
      at = end === -1 ? css.length : end + 2
      continue
    }
    if (SPACE.test(char)) {
      while (SPACE.test(css[at] ?? "")) at++
      out.push({ type: "space" })
      continue
    }
    if (char === '"' || char === "'") {
      const text = readString(css, at)
      out.push(text.value === null ? { type: "bad" } : { type: "string", value: text.value })
      at = Math.max(text.end, at + 1)
      continue
    }
    NUMBER.lastIndex = at
    const number = NUMBER.exec(css)
    if (number) {
      const unit = css[NUMBER.lastIndex] === "%" ? { name: "%", end: NUMBER.lastIndex + 1 } : readName(css, NUMBER.lastIndex)
      out.push(/^(?:%|[A-Za-z]*|n-?|n-\d+)$/.test(unit.name) ? { type: "number", value: number[0] + unit.name } : { type: "bad" })
      at = unit.end
      continue
    }
    if (char === "#" || char === "@") {
      const { name, end } = readName(css, at + 1)
      if (end > at + 1) {
        const safe = char === "#" ? /^[A-Za-z0-9_\u0080-\uffff-]+$/.test(name) : NAME.test(name)
        out.push(safe ? { type: char === "#" ? "hash" : "at", value: name } : { type: "bad" })
        at = end
        continue
      }
    }
    if (NAME_CHAR.test(char) || char === "\\") {
      const { name, end } = readName(css, at)
      if (end === at || !NAME.test(name)) {
        // A single "-", a broken escape, or a name with a character that only an escape can bring in.
        out.push(end === at || name !== "-" ? { type: "bad" } : { type: "sign", value: "-" })
        at = Math.max(end, at + 1)
      } else if (css[end] !== "(") {
        out.push({ type: "ident", value: name })
        at = end
      } else if (name.toLowerCase() === "url") {
        const url = readUrl(css, end + 1)
        out.push(url.token)
        at = url.end
      } else {
        out.push({ type: "function", value: name })
        at = end + 1
      }
      continue
    }
    out.push({ type: "sign", value: char })
    at++
  }
  return out
}

export function isSign(token: CssToken | undefined, ...signs: string[]): boolean {
  return token?.type === "sign" && signs.includes(token.value)
}

/** The index behind the bracket that closes the one at `at`. What is still open at the end counts as closed there, as in a browser. */
export function behindBracket(tokens: readonly CssToken[], at: number): number {
  const closing: string[] = []
  for (let i = at; i < tokens.length; i++) {
    const token = tokens[i]!
    if (token.type === "function" || isSign(token, "(")) closing.push(")")
    else if (isSign(token, "[")) closing.push("]")
    else if (isSign(token, "{")) closing.push("}")
    else if (token.type === "sign" && token.value === closing.at(-1)) {
      closing.pop()
      if (closing.length === 0) return i + 1
    }
  }
  return tokens.length
}

/** The parts between the signs `at` that stand in no bracket. */
export function splitAt(tokens: readonly CssToken[], sign: string): CssToken[][] {
  const parts: CssToken[][] = [[]]
  for (let i = 0; i < tokens.length; ) {
    const token = tokens[i]!
    if (isSign(token, sign)) {
      parts.push([])
      i++
      continue
    }
    const end = token.type === "function" || isSign(token, "(", "[", "{") ? behindBracket(tokens, i) : i + 1
    parts.at(-1)!.push(...tokens.slice(i, end))
    i = end
  }
  return parts
}

export function trimSpace(tokens: readonly CssToken[]): CssToken[] {
  let from = 0
  let to = tokens.length
  while (from < to && tokens[from]!.type === "space") from++
  while (to > from && tokens[to - 1]!.type === "space") to--
  return tokens.slice(from, to)
}
