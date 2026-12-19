import path from 'node:path'

const REGEX_PRECEDING_KEYWORDS = new Set([
  'as',
  'await',
  'case',
  'default',
  'delete',
  'do',
  'else',
  'export',
  'in',
  'instanceof',
  'new',
  'of',
  'return',
  'satisfies',
  'throw',
  'typeof',
  'void',
  'yield'
])

const LANGUAGE_PROFILES = {
  '.css': {
    lineComments: false,
    rawBacktick: false,
    templates: false,
    regex: false,
    jsxComments: false,
    hashbang: false,
    escapedNewlineInString: true
  },
  '.go': {
    lineComments: true,
    rawBacktick: true,
    templates: false,
    regex: false,
    jsxComments: false,
    hashbang: false,
    escapedNewlineInString: false
  },
  '.ts': {
    lineComments: true,
    rawBacktick: false,
    templates: true,
    regex: true,
    jsxComments: false,
    hashbang: true,
    escapedNewlineInString: true
  },
  '.tsx': {
    lineComments: true,
    rawBacktick: false,
    templates: true,
    regex: true,
    jsxComments: true,
    hashbang: true,
    escapedNewlineInString: true
  },
  '.mjs': {
    lineComments: true,
    rawBacktick: false,
    templates: true,
    regex: true,
    jsxComments: false,
    hashbang: true,
    escapedNewlineInString: true
  }
}

function isHorizontalWhitespace(ch) {
  return ch === ' ' || ch === '\t' || ch === '\f' || ch === '\v'
}

function isIdentStart(ch) {
  return (
    (ch >= 'a' && ch <= 'z') ||
    (ch >= 'A' && ch <= 'Z') ||
    ch === '_' ||
    ch === '$'
  )
}

function isIdentPart(ch) {
  return isIdentStart(ch) || (ch >= '0' && ch <= '9')
}

function isDigit(ch) {
  return ch >= '0' && ch <= '9'
}

// Match `{/* ... */}` JSX comment expressions so the surrounding braces do not
// turn a comment-only line into a counted code line.
function matchJsxBlockComment(text, start) {
  const n = text.length
  let j = start + 1
  while (j < n && isHorizontalWhitespace(text[j])) j++
  if (j + 1 >= n || text[j] !== '/' || text[j + 1] !== '*') return -1
  const close = text.indexOf('*/', j + 2)
  if (close === -1) return -1
  j = close + 2
  while (j < n && isHorizontalWhitespace(text[j])) j++
  return j < n && text[j] === '}' ? j + 1 : -1
}

// Scan a single-line JS/TS regex literal starting at `start` (`text[start] === '/'`).
// Returns the index after closing `/` and flags, or -1 if it does not close before `\n`.
function scanRegexLiteral(text, start) {
  const n = text.length
  let j = start + 1
  let inCharClass = false
  while (j < n) {
    const ch = text[j]
    if (ch === '\n') return -1
    if (ch === '\\') {
      if (j + 1 >= n || text[j + 1] === '\n') return -1
      j += 2
      continue
    }
    if (ch === '[') {
      inCharClass = true
    } else if (ch === ']' && inCharClass) {
      inCharClass = false
    } else if (ch === '/' && !inCharClass) {
      j++
      while (j < n && isIdentStart(text[j])) j++
      return j
    }
    j++
  }
  return -1
}

function countWithProfile(text, profile) {
  const n = text.length
  let count = 0
  let lineHasCode = false
  let i = 0
  let mode = 'normal' // 'normal' | 'line_comment' | 'block_comment' | 'string' | 'raw_string' | 'template'
  let quote = ''
  let canStartRegex = true
  const templateBraceStack = []

  const flushLine = () => {
    if (lineHasCode) {
      count++
      lineHasCode = false
    }
  }

  if (profile.hashbang && text[0] === '#' && text[1] === '!') {
    mode = 'line_comment'
    i = 2
  }

  while (i < n) {
    const ch = text[i]

    if (mode === 'line_comment') {
      if (ch === '\n') {
        flushLine()
        mode = 'normal'
      }
      i++
      continue
    }

    if (mode === 'block_comment') {
      if (ch === '*' && text[i + 1] === '/') {
        mode = 'normal'
        i += 2
        continue
      }
      if (ch === '\n') flushLine()
      i++
      continue
    }

    if (mode === 'string') {
      if (ch === '\\') {
        lineHasCode = true
        if (profile.escapedNewlineInString && text[i + 1] === '\n') {
          flushLine()
          i += 2
          continue
        }
        i += i + 1 < n && text[i + 1] !== '\n' ? 2 : 1
        continue
      }
      if (ch === quote || ch === '\n') {
        if (ch === quote) lineHasCode = true
        if (ch === '\n') flushLine()
        mode = 'normal'
        quote = ''
        canStartRegex = false
        i++
        continue
      }
      if (!isHorizontalWhitespace(ch)) lineHasCode = true
      i++
      continue
    }

    if (mode === 'raw_string') {
      if (ch === '`') {
        lineHasCode = true
        mode = 'normal'
      } else if (ch === '\n') {
        flushLine()
      } else if (!isHorizontalWhitespace(ch)) {
        lineHasCode = true
      }
      i++
      continue
    }

    if (mode === 'template') {
      if (ch === '\\') {
        lineHasCode = true
        if (text[i + 1] === '\n') {
          flushLine()
          i += 2
          continue
        }
        i += i + 1 < n ? 2 : 1
        continue
      }
      if (ch === '`') {
        lineHasCode = true
        mode = 'normal'
        canStartRegex = false
        i++
        continue
      }
      if (ch === '$' && text[i + 1] === '{') {
        lineHasCode = true
        templateBraceStack.push(1)
        mode = 'normal'
        canStartRegex = true
        i += 2
        continue
      }
      if (ch === '\n') {
        flushLine()
      } else if (!isHorizontalWhitespace(ch)) {
        lineHasCode = true
      }
      i++
      continue
    }

    // Normal code mode.
    if (ch === '\n') {
      flushLine()
      i++
      continue
    }
    if (isHorizontalWhitespace(ch)) {
      i++
      continue
    }
    if (profile.lineComments && ch === '/' && text[i + 1] === '/') {
      mode = 'line_comment'
      i += 2
      continue
    }
    if (ch === '/' && text[i + 1] === '*') {
      mode = 'block_comment'
      i += 2
      continue
    }
    if (profile.jsxComments && ch === '{') {
      const jsxEnd = matchJsxBlockComment(text, i)
      if (jsxEnd !== -1) {
        for (let k = i; k < jsxEnd; k++) {
          if (text[k] === '\n') flushLine()
        }
        i = jsxEnd
        continue
      }
    }
    if (profile.regex && ch === '/' && canStartRegex) {
      const regexEnd = scanRegexLiteral(text, i)
      if (regexEnd !== -1) {
        lineHasCode = true
        canStartRegex = false
        i = regexEnd
        continue
      }
    }
    if (ch === '"' || ch === "'") {
      lineHasCode = true
      mode = 'string'
      quote = ch
      i++
      continue
    }
    if (ch === '`' && (profile.rawBacktick || profile.templates)) {
      lineHasCode = true
      mode = profile.templates ? 'template' : 'raw_string'
      i++
      continue
    }
    if (profile.templates && ch === '{') {
      lineHasCode = true
      if (templateBraceStack.length > 0) {
        templateBraceStack[templateBraceStack.length - 1]++
      }
      canStartRegex = true
      i++
      continue
    }
    if (profile.templates && ch === '}') {
      lineHasCode = true
      if (templateBraceStack.length > 0) {
        templateBraceStack[templateBraceStack.length - 1]--
        if (templateBraceStack[templateBraceStack.length - 1] === 0) {
          templateBraceStack.pop()
          mode = 'template'
          i++
          continue
        }
      }
      canStartRegex = true
      i++
      continue
    }
    if (profile.regex && isIdentStart(ch)) {
      lineHasCode = true
      let j = i + 1
      while (j < n && isIdentPart(text[j])) j++
      canStartRegex = REGEX_PRECEDING_KEYWORDS.has(text.slice(i, j))
      i = j
      continue
    }
    if (profile.regex && isDigit(ch)) {
      lineHasCode = true
      let j = i + 1
      while (j < n && (isIdentPart(text[j]) || text[j] === '.')) j++
      canStartRegex = false
      i = j
      continue
    }
    if (
      profile.regex &&
      ((ch === '+' && text[i + 1] === '+') || (ch === '-' && text[i + 1] === '-'))
    ) {
      lineHasCode = true
      canStartRegex = false
      i += 2
      continue
    }
    if (profile.regex && ch === '=' && text[i + 1] === '>') {
      lineHasCode = true
      canStartRegex = true
      i += 2
      continue
    }

    lineHasCode = true
    if (profile.regex) {
      canStartRegex = ch !== ')' && ch !== ']' && ch !== '<'
    }
    i++
  }

  flushLine()
  return count
}

// Count non-blank, non-comment lines for `.go`, `.ts`, `.tsx`, `.mjs`, `.css`.
export function countLogicalLines(sourceText, extOrPath) {
  const ext = (extOrPath.startsWith('.') ? extOrPath : path.extname(extOrPath)).toLowerCase()
  const profile = LANGUAGE_PROFILES[ext]
  if (!profile) {
    throw new Error(`Unsupported file extension for line counting: ${extOrPath}`)
  }
  const normalized = (sourceText.startsWith('﻿') ? sourceText.slice(1) : sourceText).replace(
    /\r\n?/g,
    '\n'
  )
  return countWithProfile(normalized, profile)
}
