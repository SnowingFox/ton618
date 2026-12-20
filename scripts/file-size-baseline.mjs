import path from 'node:path'

export const SOURCE_BUDGET = 600
export const TEST_BUDGET = 1000
export const BASELINE_PATH = 'config/file-size-baseline.txt'
export const CHECKED_EXTENSIONS = new Set(['.go', '.ts', '.tsx', '.mjs', '.css'])

// Explicit path-based exclusions. No inline comment or file header can bypass the budget.
export const EXCLUDED_RULES = [
  {
    category: 'vendored-or-build',
    pattern:
      /(^|\/)(vendor|third_party|node_modules|dist|out|build|coverage|\.next|\.source|\.turbo|\.vite|\.wrangler|\.git)\//
  },
  {
    // Vendored upstream e2b-dev/runtime (Apache-2.0, TON-251); custom code in
    // sandbox/e2bd/, sandbox/bare-metal/, and sandbox/templates/ stays enforced.
    category: 'vendored-or-build',
    pattern: /^sandbox\/e2b-runtime\//
  },
  {
    category: 'generated',
    pattern: /(^|\/)(generated|__generated__)\//
  },
  {
    category: 'generated',
    pattern: /\.(generated|gen)\.(go|ts|tsx|mjs|css)$/
  },
  {
    category: 'generated',
    pattern: /(\.pb\.go|_(gen|string)\.go)$/
  },
  {
    category: 'generated',
    pattern: /(^|\/)next-env\.d\.ts$/
  },
  {
    category: 'migrations',
    pattern: /(^|\/)migrations\//
  },
  {
    category: 'fixtures',
    pattern: /(^|\/)(fixtures|__fixtures__|testdata)\//
  },
  {
    category: 'fixtures',
    pattern: /[-.]fixtures?\.(go|ts|tsx|mjs|css)$/
  },
  {
    category: 'lockfiles',
    pattern: /(^|\/)(bun\.lock|bun\.lockb|package-lock\.json|pnpm-lock\.yaml|yarn\.lock|go\.sum)$/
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

export function normalizeRelPath(relPath) {
  return relPath.replace(/\\/g, '/').replace(/^\.\//, '')
}

export function compareAscii(a, b) {
  return a < b ? -1 : a > b ? 1 : 0
}

export function isExcludedPath(relPath) {
  const normalized = normalizeRelPath(relPath)
  return EXCLUDED_RULES.some((rule) => rule.pattern.test(normalized))
}

export function isTestFile(relPath) {
  const normalized = normalizeRelPath(relPath)
  return /_test\.go$/i.test(normalized) || /\.(test|spec)\.(ts|tsx|mjs)$/i.test(normalized)
}

export function budgetForPath(relPath) {
  return isTestFile(relPath) ? TEST_BUDGET : SOURCE_BUDGET
}

export function isCheckedExtension(relPath) {
  return CHECKED_EXTENSIONS.has(path.extname(relPath).toLowerCase())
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
      errors.push(`Line ${idx + 1}: invalid line count for ${rel}: ${match[2]}`)
      continue
    }
    if (entries.has(rel)) {
      errors.push(`Line ${idx + 1}: duplicate baseline entry for ${rel}`)
      continue
    }
    if (isExcludedPath(rel) || !isCheckedExtension(rel)) {
      errors.push(`Line ${idx + 1}: excluded or unchecked path in baseline: ${rel}`)
      continue
    }
    const budget = budgetForPath(rel)
    if (count <= budget) {
      errors.push(
        `Line ${idx + 1}: ${rel} (${count}) is already within budget (${budget}); remove it from the baseline`
      )
      continue
    }
    entries.set(rel, count)
  }

  return { entries, errors }
}

export function formatBaseline(entriesMap) {
  const header = [
    '# File-size baseline for scripts/check-file-size.mjs (shrink-only ratchet).',
    `# Budget: ${SOURCE_BUDGET} non-blank, non-comment lines for source (.go/.ts/.tsx/.mjs/.css), ${TEST_BUDGET} for tests.`,
    '# Format: <repo-relative-path> <max-logical-lines>',
    '#',
    '# This list may ONLY SHRINK: grandfathered files may not grow past their baseline count,',
    '# new files may not exceed the budget, and entries may never be added or raised.',
    '# Inspect shrinkable entries: bun run check:file-size -- --update',
    '# Apply shrinks to baseline:  bun run check:file-size -- --update --write',
    ''
  ].join('\n')

  const sortedPaths = [...entriesMap.keys()].sort(compareAscii)
  if (sortedPaths.length === 0) {
    return header
  }
  const body = sortedPaths.map((p) => `${p} ${entriesMap.get(p)}`).join('\n')
  return `${header}${body}\n`
}

export function evaluateFileSizes(countsByPath, baselineMap) {
  const newViolations = []
  const grew = []
  const stale = []
  const shrinkable = []
  let unchanged = 0

  for (const rel of [...countsByPath.keys()].sort(compareAscii)) {
    const count = countsByPath.get(rel)
    const budget = budgetForPath(rel)
    if (baselineMap.has(rel)) {
      const base = baselineMap.get(rel)
      if (count > base) {
        grew.push({ path: rel, count, baseline: base, budget })
      } else if (count <= budget) {
        stale.push({ path: rel, baseline: base, count, budget, reason: 'within-budget' })
      } else if (count < base) {
        shrinkable.push({ path: rel, baseline: base, count, budget })
      } else {
        unchanged++
      }
    } else if (count > budget) {
      newViolations.push({ path: rel, count, budget })
    }
  }

  for (const rel of [...baselineMap.keys()].sort(compareAscii)) {
    if (!countsByPath.has(rel)) {
      stale.push({
        path: rel,
        baseline: baselineMap.get(rel),
        count: null,
        budget: budgetForPath(rel),
        reason: 'missing-or-excluded'
      })
    }
  }

  stale.sort((a, b) => compareAscii(a.path, b.path))
  return { newViolations, grew, stale, shrinkable, unchanged }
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

// Compute a shrink-only update to `baselineMap`: removes deleted/within-budget entries and
// lowers entries whose count dropped, while NEVER adding entries or raising counts.
export function computeShrunkBaseline(countsByPath, baselineMap) {
  const nextBaseline = new Map()
  const removed = []
  const lowered = []
  const diffLines = []

  for (const rel of [...baselineMap.keys()].sort(compareAscii)) {
    const base = baselineMap.get(rel)
    if (!countsByPath.has(rel)) {
      removed.push({ path: rel, baseline: base, count: null })
      diffLines.push(`-${rel} ${base}`)
      continue
    }
    const cur = countsByPath.get(rel)
    const budget = budgetForPath(rel)
    if (cur <= budget) {
      removed.push({ path: rel, baseline: base, count: cur })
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
