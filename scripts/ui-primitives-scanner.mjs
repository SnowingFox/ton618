// Zero-dependency TSX/JSX scanner for raw HTML interactive controls (TON-252).
// Tracks JS/TS code vs JSX children vs template literals so comments, strings, regexes,
// template text, TypeScript generics, and JSX text containing `/*`, `//`, `'`, or `` ` ``
// (e.g. `<span>{prefix}/*</span>`, `<p>Don't click <button>here</button></p>`) are all
// handled accurately without external dependencies.

export const RAW_CONTROL_TAGS = new Set(['button', 'input', 'select', 'textarea'])

const REGEX_PRECEDING_KEYWORDS = new Set([
  'as', 'await', 'case', 'default', 'delete', 'do', 'else', 'export', 'in',
  'instanceof', 'new', 'of', 'return', 'satisfies', 'throw', 'typeof', 'void', 'yield'
])

const JSX_PRECEDING_KEYWORDS = new Set([
  'await', 'case', 'default', 'delete', 'do', 'else', 'export', 'in',
  'new', 'of', 'return', 'throw', 'typeof', 'void', 'yield'
])

// HTML void elements cannot have children; guarding keeps malformed JSX from unbalancing the stack.
const HTML_VOID_TAGS = new Set([
  'area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input',
  'link', 'meta', 'param', 'source', 'track', 'wbr'
])

function isWhitespace(ch) {
  return ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r' || ch === '\f' || ch === '\v'
}

function isIdentStart(ch) {
  return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch === '_' || ch === '$'
}

function isIdentPart(ch) {
  return isIdentStart(ch) || (ch >= '0' && ch <= '9')
}

function isDigit(ch) {
  return ch >= '0' && ch <= '9'
}

function isJsxTagNamePart(ch) {
  return isIdentPart(ch) || ch === '-' || ch === '.' || ch === ':'
}

function isJsxAttrNamePart(ch) {
  return isIdentPart(ch) || ch === '-' || ch === ':'
}

function scanCommentEnd(text, start, end) {
  if (text[start] !== '/' || start + 1 >= end) return -1
  if (text[start + 1] === '/') {
    let j = start + 2
    while (j < end && text[j] !== '\n') j++
    return j
  }
  if (text[start + 1] === '*') {
    const close = text.indexOf('*/', start + 2)
    return close === -1 || close + 2 > end ? end : close + 2
  }
  return -1
}

function scanQuotedStringEnd(text, start, end, allowNewline = false) {
  const quote = text[start]
  let j = start + 1
  while (j < end) {
    const ch = text[j]
    if (ch === '\\') {
      j += j + 1 < end ? 2 : 1
      continue
    }
    if (ch === quote) return j + 1
    if (!allowNewline && ch === '\n') return j
    j++
  }
  return -1
}

function scanRegexLiteral(text, start, end) {
  let j = start + 1
  let inCharClass = false
  while (j < end) {
    const ch = text[j]
    if (ch === '\n') return -1
    if (ch === '\\') {
      if (j + 1 >= end || text[j + 1] === '\n') return -1
      j += 2
      continue
    }
    if (ch === '[') inCharClass = true
    else if (ch === ']' && inCharClass) inCharClass = false
    else if (ch === '/' && !inCharClass) {
      j++
      while (j < end && isIdentStart(text[j])) j++
      return j
    }
    j++
  }
  return -1
}

function skipWsAndComments(text, start, end) {
  let j = start
  while (j < end) {
    if (isWhitespace(text[j])) {
      j++
      continue
    }
    const commentEnd = scanCommentEnd(text, j, end)
    if (commentEnd !== -1) {
      j = commentEnd
      continue
    }
    break
  }
  return j
}

// Skip optional TypeScript generic type arguments on a JSX component tag, e.g. `<List<Row> ...>`.
function skipJsxComponentTypeArgs(text, start, end) {
  if (start >= end || text[start] !== '<') return start
  let j = start + 1
  let depth = 1
  while (j < end) {
    const ch = text[j]
    const commentEnd = scanCommentEnd(text, j, end)
    if (commentEnd !== -1) {
      j = commentEnd
      continue
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      const strEnd = scanQuotedStringEnd(text, j, end, ch === '`')
      if (strEnd === -1) return -1
      j = strEnd
      continue
    }
    if (ch === '=' && j + 1 < end && text[j + 1] === '>') {
      j += 2
      continue
    }
    if (ch === '<') depth++
    else if (ch === '>') {
      depth--
      if (depth === 0) return j + 1
    }
    j++
  }
  return -1
}

function popJsxFrame(stack, closeTag) {
  for (let idx = stack.length - 1; idx >= 0; idx--) {
    if (stack[idx].kind !== 'jsx') return
    if (stack[idx].tag === closeTag) {
      stack.length = idx
      return
    }
  }
  if (stack.length > 1 && stack[stack.length - 1].kind === 'jsx') {
    stack.pop()
  }
}

function unquoteSimpleStringLiteral(expr) {
  if (expr.length < 2) return null
  const q = expr[0]
  if ((q !== '"' && q !== "'" && q !== '`') || expr[expr.length - 1] !== q) return null
  let out = ''
  for (let i = 1; i < expr.length - 1; i++) {
    const ch = expr[i]
    if (ch === '\\') {
      if (i + 1 >= expr.length - 1) return null
      out += expr[++i]
      continue
    }
    if (ch === q) return null
    if (q === '`' && ch === '$' && expr[i + 1] === '{') return null
    out += ch
  }
  return out
}

function lineColAt(text, offset, startOffset, startLine, startLineStart) {
  let line = startLine
  let lineStart = startLineStart
  for (let k = startOffset; k < offset; k++) {
    if (text[k] === '\n') {
      line++
      lineStart = k + 1
    }
  }
  return { line, lineStart }
}

// Parse a candidate JSX opening or self-closing tag starting at `tagStart` (`text[tagStart] === '<'`).
// Returns `{ tag, selfClosing, end, attrs, attrExprs, attrExprRanges }` or `null` if invalid JSX.
function tryParseJsxOpeningTag(text, tagStart, end, fromCodeMode) {
  let j = tagStart + 1
  if (j >= end || !isIdentStart(text[j])) return null
  while (j < end && isJsxTagNamePart(text[j])) j++
  const tag = text.slice(tagStart + 1, j)

  // Component tags (uppercase or member expression) may carry TS type arguments: `<List<Row> ...>`.
  const isComponentTag = (tag[0] >= 'A' && tag[0] <= 'Z') || tag.includes('.')
  if (isComponentTag && j < end && text[j] === '<') {
    const afterArgs = skipJsxComponentTypeArgs(text, j, end)
    if (afterArgs === -1) return null
    j = afterArgs
  }

  if (j < end && !isWhitespace(text[j]) && text[j] !== '>' && text[j] !== '/') return null

  const attrs = Object.create(null)
  const attrExprs = Object.create(null)
  const attrExprRanges = []

  while (j < end) {
    j = skipWsAndComments(text, j, end)
    if (j >= end) return null

    const ch = text[j]
    if (ch === '>') {
      // Reject TypeScript generic arrow functions like `<T extends Foo>(x: T) => ...`.
      if (fromCodeMode && attrs.extends === true && !RAW_CONTROL_TAGS.has(tag)) return null
      return { tag, selfClosing: false, end: j + 1, attrs, attrExprs, attrExprRanges }
    }
    if (ch === '/' && j + 1 < end && text[j + 1] === '>') {
      return { tag, selfClosing: true, end: j + 2, attrs, attrExprs, attrExprRanges }
    }
    if (ch === '{') {
      const close = walkTsx(text, j + 1, end, { stopAtMatchingBrace: true })
      if (close === -1) return null
      if (!text.slice(j + 1, close).trim().startsWith('...')) return null
      attrExprRanges.push([j + 1, close])
      j = close + 1
      continue
    }
    if (!isIdentStart(ch)) return null

    const nameStart = j
    j++
    while (j < end && isJsxAttrNamePart(text[j])) j++
    const attrName = text.slice(nameStart, j)

    j = skipWsAndComments(text, j, end)
    if (j < end && text[j] === '=') {
      j = skipWsAndComments(text, j + 1, end)
      if (j >= end) return null
      const valCh = text[j]
      if (valCh === '"' || valCh === "'") {
        const strEnd = scanQuotedStringEnd(text, j, end, true)
        if (strEnd === -1) return null
        attrs[attrName] = text.slice(j + 1, strEnd - 1).replace(/\\(.)/g, '$1')
        j = strEnd
      } else if (valCh === '{') {
        const close = walkTsx(text, j + 1, end, { stopAtMatchingBrace: true })
        if (close === -1) return null
        const expr = text.slice(j + 1, close).trim()
        attrExprs[attrName] = expr
        attrExprRanges.push([j + 1, close])
        const simple = unquoteSimpleStringLiteral(expr)
        if (simple !== null) attrs[attrName] = simple
        j = close + 1
      } else {
        return null
      }
    } else {
      attrs[attrName] = true
    }
  }

  return null
}

// Unified TSX/JSX walker.
// - When `stopAtMatchingBrace` is true: starts inside `{` (braceDepth=1) and returns the index of
//   the matching `}` (or -1 if unclosed).
// - Otherwise: walks `[start, end)` recording raw HTML controls into `controls` (including those
//   nested inside JSX attribute expressions).
function walkTsx(text, start, end, opts) {
  const stopAtMatchingBrace = Boolean(opts.stopAtMatchingBrace)
  const controls = opts.controls ?? null

  let i = start
  let line = opts.initialLine ?? 1
  let lineStart = opts.initialLineStart ?? 0
  const stack = [{ kind: 'code', braceDepth: stopAtMatchingBrace ? 1 : 0 }]
  let canStartRegex = true
  let canStartJsx = true

  const advanceTo = (nextIdx) => {
    if (!controls) {
      i = nextIdx
      return
    }
    while (i < nextIdx) {
      if (text[i] === '\n') {
        line++
        lineStart = i + 1
      }
      i++
    }
  }

  const recordJsxTag = (parsed, tagOffset, tagLine, tagLineStart) => {
    if (!controls) return
    if (RAW_CONTROL_TAGS.has(parsed.tag)) {
      controls.push({
        tag: parsed.tag,
        line: tagLine,
        column: tagOffset - tagLineStart + 1,
        selfClosing: parsed.selfClosing,
        attrs: parsed.attrs,
        attrExprs: parsed.attrExprs
      })
    }
    for (const [exprStart, exprEnd] of parsed.attrExprRanges) {
      const pos = lineColAt(text, exprStart, tagOffset, tagLine, tagLineStart)
      walkTsx(text, exprStart, exprEnd, {
        stopAtMatchingBrace: false,
        initialLine: pos.line,
        initialLineStart: pos.lineStart,
        controls
      })
    }
  }

  if (!stopAtMatchingBrace && start === 0 && text[0] === '#' && text[1] === '!') {
    const nl = text.indexOf('\n', 2)
    advanceTo(nl === -1 ? end : nl + 1)
  }

  while (i < end) {
    const ch = text[i]
    const top = stack[stack.length - 1]

    if (top.kind === 'template') {
      if (ch === '\\') {
        advanceTo(Math.min(end, i + 2))
        continue
      }
      if (ch === '`') {
        stack.pop()
        canStartRegex = false
        canStartJsx = false
        i++
        continue
      }
      if (ch === '$' && i + 1 < end && text[i + 1] === '{') {
        stack.push({ kind: 'code', braceDepth: 0 })
        canStartRegex = true
        canStartJsx = true
        i += 2
        continue
      }
      advanceTo(i + 1)
      continue
    }

    if (top.kind === 'jsx') {
      if (ch === '{') {
        stack.push({ kind: 'code', braceDepth: 0 })
        canStartRegex = true
        canStartJsx = true
        i++
        continue
      }
      if (ch === '<') {
        if (i + 1 < end && text[i + 1] === '/') {
          let j = i + 2
          while (j < end && isJsxTagNamePart(text[j])) j++
          const closeTag = text.slice(i + 2, j)
          j = skipWsAndComments(text, j, end)
          if (j < end && text[j] === '>') j++
          popJsxFrame(stack, closeTag)
          if (stack[stack.length - 1].kind === 'code') {
            canStartRegex = false
            canStartJsx = false
          }
          advanceTo(j)
          continue
        }
        if (i + 1 < end && text[i + 1] === '>') {
          stack.push({ kind: 'jsx', tag: '' })
          i += 2
          continue
        }
        if (i + 1 < end && isIdentStart(text[i + 1])) {
          const parsed = tryParseJsxOpeningTag(text, i, end, false)
          if (parsed !== null) {
            recordJsxTag(parsed, i, line, lineStart)
            if (!parsed.selfClosing && !HTML_VOID_TAGS.has(parsed.tag)) {
              stack.push({ kind: 'jsx', tag: parsed.tag })
            }
            advanceTo(parsed.end)
            continue
          }
        }
      }
      advanceTo(i + 1)
      continue
    }

    // Code mode.
    if (isWhitespace(ch)) {
      advanceTo(i + 1)
      continue
    }
    const commentEnd = scanCommentEnd(text, i, end)
    if (commentEnd !== -1) {
      advanceTo(commentEnd)
      continue
    }
    if (ch === '<' && canStartJsx) {
      if (i + 1 < end && text[i + 1] === '>') {
        stack.push({ kind: 'jsx', tag: '' })
        i += 2
        continue
      }
      if (i + 1 < end && isIdentStart(text[i + 1])) {
        const parsed = tryParseJsxOpeningTag(text, i, end, true)
        if (parsed !== null) {
          recordJsxTag(parsed, i, line, lineStart)
          if (!parsed.selfClosing && !HTML_VOID_TAGS.has(parsed.tag)) {
            stack.push({ kind: 'jsx', tag: parsed.tag })
          } else {
            canStartRegex = false
            canStartJsx = false
          }
          advanceTo(parsed.end)
          continue
        }
      }
    }
    if (ch === '/' && canStartRegex) {
      const regexEnd = scanRegexLiteral(text, i, end)
      if (regexEnd !== -1) {
        canStartRegex = false
        canStartJsx = false
        advanceTo(regexEnd)
        continue
      }
    }
    if (ch === '"' || ch === "'") {
      const strEnd = scanQuotedStringEnd(text, i, end, false)
      canStartRegex = false
      canStartJsx = false
      advanceTo(strEnd === -1 ? end : strEnd)
      continue
    }
    if (ch === '`') {
      stack.push({ kind: 'template' })
      i++
      continue
    }
    if (ch === '{') {
      top.braceDepth++
      canStartRegex = true
      canStartJsx = true
      i++
      continue
    }
    if (ch === '}') {
      if (top.braceDepth > 0) {
        top.braceDepth--
        if (stopAtMatchingBrace && top.braceDepth === 0 && stack.length === 1) return i
        canStartRegex = true
        canStartJsx = true
        i++
        continue
      }
      if (stack.length > 1) {
        stack.pop()
        canStartRegex = true
        canStartJsx = true
        i++
        continue
      }
      if (stopAtMatchingBrace) return i
      canStartRegex = true
      canStartJsx = true
      i++
      continue
    }
    if (isIdentStart(ch)) {
      let j = i + 1
      while (j < end && isIdentPart(text[j])) j++
      const word = text.slice(i, j)
      canStartRegex = REGEX_PRECEDING_KEYWORDS.has(word)
      canStartJsx = JSX_PRECEDING_KEYWORDS.has(word)
      advanceTo(j)
      continue
    }
    if (isDigit(ch)) {
      let j = i + 1
      while (j < end && (isIdentPart(text[j]) || text[j] === '.')) j++
      canStartRegex = false
      canStartJsx = false
      advanceTo(j)
      continue
    }
    if ((ch === '+' && text[i + 1] === '+') || (ch === '-' && text[i + 1] === '-')) {
      canStartRegex = false
      canStartJsx = false
      i += 2
      continue
    }
    if (ch === '=' && text[i + 1] === '>') {
      canStartRegex = true
      canStartJsx = true
      i += 2
      continue
    }

    const afterClosedExpr = ch === ')' || ch === ']'
    canStartRegex = !afterClosedExpr && ch !== '<'
    canStartJsx = !afterClosedExpr && ch !== '.'
    i++
  }

  return stopAtMatchingBrace ? -1 : stack
}

// Scan a TSX/JSX source string and return every raw HTML control opening/self-closing tag.
export function scanRawControls(sourceText) {
  const text = (sourceText.startsWith('﻿') ? sourceText.slice(1) : sourceText).replace(
    /\r\n?/g,
    '\n'
  )
  const controls = []
  walkTsx(text, 0, text.length, {
    stopAtMatchingBrace: false,
    initialLine: 1,
    initialLineStart: 0,
    controls
  })
  return controls
}
