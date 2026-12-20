import path from 'node:path'
import { RAW_CONTROL_TAGS } from './ui-primitives-scanner.mjs'

export const BASELINE_PATH = 'config/ui-primitives-baseline.txt'
export const CHECKED_EXTENSIONS = new Set(['.tsx', '.jsx'])

// Scoped UI application & view directories enforced by this ratchet.
// `packages/ui/` is intentionally excluded because it IS the `@ton618/ui` primitives library.
// `apps/site/` uses Next.js App Router (`app/` + `components/`), plus `src/` if added later.
export const CHECKED_ROOTS = [
  'packages/views/',
  'apps/web/src/',
  'apps/desktop/src/',
  'apps/site/src/',
  'apps/site/app/',
  'apps/site/components/'
]

// Explicit path-based exclusions. No inline comment or file header can bypass the check.
export const EXCLUDED_RULES = [
  {
    category: 'vendored-or-build',
    pattern:
      /(^|\/)(vendor|third_party|node_modules|dist|out|build|coverage|\.next|\.source|\.turbo|\.vite|\.wrangler|\.git)\//
  },
  {
    category: 'generated',
    pattern: /(^|\/)(generated|__generated__)\//
  },
  {
    category: 'generated',
    pattern: /\.(generated|gen)\.(tsx|jsx)$/i
  },
  {
    category: 'tests',
    pattern: /\.(test|spec)\.(tsx|jsx)$/i
  },
  {
    category: 'tests',
    pattern: /(^|\/)__tests__\//
  },
  {
    category: 'stories',
    pattern: /\.stories\.(tsx|jsx)$/i
  },
  {
    category: 'fixtures',
    pattern: /(^|\/)(fixtures|__fixtures__|testdata)\//
  },
  {
    category: 'fixtures',
    pattern: /[-.]fixtures?\.(tsx|jsx)$/i
  }
]

export const WALK_SKIP_DIRS = new Set([
  '.git',
  '.next',
  '.source',
  '.turbo',
  '.vite',
  '.wrangler',
  'build',
  'coverage',
  'dist',
  'node_modules',
  'out',
  'third_party',
  'vendor'
])

const VISIBILITY_OVERRIDE_CLASS =
  /(?:^|:)(?:block|inline|inline-block|flex|inline-flex|grid|inline-grid|table|not-sr-only)$/

// Returns true when a static `className` hides the element via `hidden` or `sr-only`
// without any responsive or state visibility override (e.g. `sm:block`, `focus:not-sr-only`).
export function hasHiddenUtilityClass(staticClassName) {
  if (typeof staticClassName !== 'string') return false
  const tokens = staticClassName.trim().split(/\s+/).filter(Boolean)
  const hasHideToken = tokens.includes('hidden') || tokens.includes('sr-only')
  if (!hasHideToken) return false
  return !tokens.some((token) => VISIBILITY_OVERRIDE_CLASS.test(token))
}

// Explicit tiny allowlist for genuinely native browser controls that `@ton618/ui` does not wrap.
// Every entry MUST specify a unique `id`, valid `tag`, `match` predicate, and non-empty `reason`.
// No inline disable comment can bypass this ratchet.
export const NATIVE_CONTROL_ALLOWLIST = [
  {
    id: 'hidden-file-input',
    tag: 'input',
    match: (control) =>
      control.attrs.type === 'file' && hasHiddenUtilityClass(control.attrs.className),
    reason:
      'Browser OS file-picker trigger (<input type="file" className="hidden|sr-only">); @ton618/ui does not wrap hidden file inputs and the visible trigger uses Button or Pressable.'
  }
]

export function validateAllowlist(allowlist = NATIVE_CONTROL_ALLOWLIST) {
  if (!Array.isArray(allowlist)) {
    throw new Error('NATIVE_CONTROL_ALLOWLIST must be an array')
  }
  const seenIds = new Set()
  for (let i = 0; i < allowlist.length; i++) {
    const entry = allowlist[i]
    if (!entry || typeof entry !== 'object') {
      throw new Error(`Allowlist entry #${i} must be an object`)
    }
    if (typeof entry.id !== 'string' || entry.id.trim().length === 0) {
      throw new Error(`Allowlist entry #${i} is missing a non-empty id`)
    }
    if (seenIds.has(entry.id)) {
      throw new Error(`Duplicate allowlist id: ${entry.id}`)
    }
    seenIds.add(entry.id)
    if (!RAW_CONTROL_TAGS.has(entry.tag)) {
      throw new Error(`Allowlist entry "${entry.id}" has invalid tag: ${entry.tag}`)
    }
    if (typeof entry.match !== 'function') {
      throw new Error(`Allowlist entry "${entry.id}" is missing a match(control) function`)
    }
    if (typeof entry.reason !== 'string' || entry.reason.trim().length === 0) {
      throw new Error(`Allowlist entry "${entry.id}" must declare a non-empty reason`)
    }
  }
  return allowlist
}

export function matchAllowlist(control, allowlist = NATIVE_CONTROL_ALLOWLIST) {
  for (const entry of allowlist) {
    if (entry.tag === control.tag && entry.match(control)) {
      return entry
    }
  }
  return null
}

export function partitionControls(controls, allowlist = NATIVE_CONTROL_ALLOWLIST) {
  const violations = []
  const allowlisted = []
  for (const control of controls) {
    const rule = matchAllowlist(control, allowlist)
    if (rule) {
      allowlisted.push({ control, rule })
    } else {
      violations.push(control)
    }
  }
  return { violations, allowlisted }
}

export function normalizeRelPath(relPath) {
  return relPath.replace(/\\/g, '/').replace(/^\.\//, '')
}

export function compareAscii(a, b) {
  return a < b ? -1 : a > b ? 1 : 0
}

export function isInCheckedRoot(relPath) {
  const normalized = normalizeRelPath(relPath)
  return CHECKED_ROOTS.some((root) => normalized.startsWith(root))
}

export function isCheckedExtension(relPath) {
  return CHECKED_EXTENSIONS.has(path.extname(relPath).toLowerCase())
}

export function isExcludedPath(relPath) {
  const normalized = normalizeRelPath(relPath)
  return EXCLUDED_RULES.some((rule) => rule.pattern.test(normalized))
}

export function isCheckedPath(relPath) {
  const normalized = normalizeRelPath(relPath)
  return isInCheckedRoot(normalized) && isCheckedExtension(normalized) && !isExcludedPath(normalized)
}

export function parseBaseline(text) {
  const entries = new Map()
  const errors = []
  const lines = text.replace(/\r\n?/g, '\n').split('\n')

  for (let idx = 0; idx < lines.length; idx++) {
    const raw = lines[idx].trim()
    if (!raw || raw.startsWith('#')) {
      continue
    }
    const match = /^(.+?)\s+(\d+)$/.exec(raw)
    if (!match) {
      errors.push(`Line ${idx + 1}: invalid baseline entry (expected "<path> <count>"): ${raw}`)
      continue
    }
    const rel = normalizeRelPath(match[1])
    const count = Number.parseInt(match[2], 10)
    if (!Number.isFinite(count) || count <= 0) {
      errors.push(
        `Line ${idx + 1}: invalid raw-control count for ${rel} (must be >= 1): ${match[2]}`
      )
      continue
    }
    if (entries.has(rel)) {
      errors.push(`Line ${idx + 1}: duplicate baseline entry for ${rel}`)
      continue
    }
    if (!isCheckedPath(rel)) {
      errors.push(`Line ${idx + 1}: excluded or out-of-scope path in baseline: ${rel}`)
      continue
    }
    entries.set(rel, count)
  }

  return { entries, errors }
}

export function formatBaseline(entriesMap) {
  const header = [
    '# UI-primitives baseline for scripts/check-ui-primitives.mjs (shrink-only ratchet, TON-252).',
    '# Scope: packages/views/ and apps/{web,desktop,site} (.tsx/.jsx), excluding tests/stories/fixtures.',
    '# Counted raw HTML controls: <button>, <input>, <select>, <textarea>.',
    '# Exempt native controls: NATIVE_CONTROL_ALLOWLIST in scripts/ui-primitives-baseline.mjs',
    '#   (e.g. hidden <input type="file" className="hidden|sr-only">).',
    '# Format: <repo-relative-path> <max-raw-controls>',
    '#',
    '# Legacy stays untouched; new components and any UI file you modify must use @ton618/ui.',
    '# This list may ONLY SHRINK: files may not exceed their baseline, new files must have 0 raw',
    '# controls, stale entries (dropped count or deleted file) must be tightened, and entries may',
    '# never be added or raised.',
    '# Inspect shrinkable entries: bun run check:ui-primitives -- --update',
    '# Apply shrinks to baseline:  bun run check:ui-primitives -- --update --write',
    ''
  ].join('\n')

  const sortedPaths = [...entriesMap.keys()].sort(compareAscii)
  if (sortedPaths.length === 0) {
    return header
  }
  const body = sortedPaths.map((p) => `${p} ${entriesMap.get(p)}`).join('\n')
  return `${header}${body}\n`
}

// `findingsByPath` maps repo-relative path -> `{ count, violations, allowlisted }` (or numeric count).
function countFromFinding(finding) {
  if (typeof finding === 'number') return finding
  return finding ? finding.count : 0
}

function violationsFromFinding(finding) {
  if (finding && Array.isArray(finding.violations)) return finding.violations
  return []
}

export function evaluateUiPrimitives(findingsByPath, baselineMap) {
  const newViolations = []
  const grew = []
  const stale = []
  let unchanged = 0

  for (const rel of [...findingsByPath.keys()].sort(compareAscii)) {
    const finding = findingsByPath.get(rel)
    const count = countFromFinding(finding)
    const violations = violationsFromFinding(finding)

    if (baselineMap.has(rel)) {
      const base = baselineMap.get(rel)
      if (count > base) {
        grew.push({ path: rel, count, baseline: base, violations })
      } else if (count === 0) {
        stale.push({ path: rel, baseline: base, count: 0, reason: 'clean' })
      } else if (count < base) {
        stale.push({ path: rel, baseline: base, count, reason: 'shrunk' })
      } else {
        unchanged++
      }
    } else if (count > 0) {
      newViolations.push({ path: rel, count, violations })
    }
  }

  for (const rel of [...baselineMap.keys()].sort(compareAscii)) {
    if (!findingsByPath.has(rel)) {
      stale.push({
        path: rel,
        baseline: baselineMap.get(rel),
        count: null,
        reason: 'missing-or-excluded'
      })
    }
  }

  stale.sort((a, b) => compareAscii(a.path, b.path))
  return { newViolations, grew, stale, unchanged }
}

// Verify `headBaseline` only shrank relative to `baseBaseline`: no added paths, no raised counts.
export function compareBaselines(headBaseline, baseBaseline) {
  const addedEntries = []
  const raisedEntries = []

  for (const rel of [...headBaseline.keys()].sort(compareAscii)) {
    const headCount = headBaseline.get(rel)
    if (!baseBaseline.has(rel)) {
      addedEntries.push({ path: rel, count: headCount })
    } else {
      const baseCount = baseBaseline.get(rel)
      if (headCount > baseCount) {
        raisedEntries.push({ path: rel, baseCount, headCount })
      }
    }
  }

  return { addedEntries, raisedEntries }
}

// Compute a shrink-only update to `baselineMap`: removes deleted/clean entries and lowers
// entries whose raw-control count dropped, while NEVER adding entries or raising counts.
export function computeShrunkBaseline(findingsByPath, baselineMap) {
  const nextBaseline = new Map()
  const removed = []
  const lowered = []
  const diffLines = []

  for (const rel of [...baselineMap.keys()].sort(compareAscii)) {
    const base = baselineMap.get(rel)
    if (!findingsByPath.has(rel)) {
      removed.push({ path: rel, baseline: base, count: null })
      diffLines.push(`-${rel} ${base}`)
      continue
    }
    const cur = countFromFinding(findingsByPath.get(rel))
    if (cur <= 0) {
      removed.push({ path: rel, baseline: base, count: 0 })
      diffLines.push(`-${rel} ${base}`)
      continue
    }
    if (cur < base) {
      lowered.push({ path: rel, baseline: base, count: cur })
      nextBaseline.set(rel, cur)
      diffLines.push(`-${rel} ${base}`)
      diffLines.push(`+${rel} ${cur}`)
      continue
    }
    nextBaseline.set(rel, base)
  }

  const diffText =
    diffLines.length === 0
      ? ''
      : [`--- ${BASELINE_PATH}`, `+++ ${BASELINE_PATH}`, ...diffLines].join('\n')

  return { nextBaseline, removed, lowered, diffText }
}
