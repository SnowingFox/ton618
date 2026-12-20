import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import process from 'node:process'
import { pathToFileURL } from 'node:url'
import { countLogicalLines } from './file-size-counter.mjs'
import {
  BASELINE_PATH,
  SOURCE_BUDGET,
  TEST_BUDGET,
  WALK_SKIP_DIRS,
  budgetForPath,
  compareAscii,
  compareBaselines,
  computeShrunkBaseline,
  evaluateFileSizes,
  formatBaseline,
  isCheckedExtension,
  isExcludedPath,
  normalizeRelPath,
  parseBaseline
} from './file-size-baseline.mjs'

// Shrink-only file-size ratchet CLI for ton618 (TON-234).
// Run via: bun scripts/check-file-size.mjs [--base <git-ref>] [--strict] [--update [--write]]

const ZERO_SHA = '0000000000000000000000000000000000000000'

function walkFiles(root, dir, out) {
  for (const dirent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, dirent.name)
    if (dirent.isDirectory()) {
      if (WALK_SKIP_DIRS.has(dirent.name)) continue
      const relDir = normalizeRelPath(path.relative(root, full))
      if (isExcludedPath(`${relDir}/`)) continue
      walkFiles(root, full, out)
      continue
    }
    if (!dirent.isFile()) continue
    const rel = normalizeRelPath(path.relative(root, full))
    if (isCheckedExtension(rel) && !isExcludedPath(rel)) {
      out.push(rel)
    }
  }
}

export function collectCheckedFiles(root = process.cwd()) {
  if (fs.existsSync(path.join(root, '.git'))) {
    const raw = execFileSync(
      'git',
      [
        'ls-files',
        '--cached',
        '--others',
        '--exclude-standard',
        '--',
        '*.go',
        '*.ts',
        '*.tsx',
        '*.mjs',
        '*.css'
      ],
      { cwd: root, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }
    )
    const seen = new Set()
    const files = []
    for (const line of raw.split('\n')) {
      if (!line) continue
      const rel = normalizeRelPath(line)
      if (seen.has(rel) || !isCheckedExtension(rel) || isExcludedPath(rel)) continue
      seen.add(rel)
      try {
        if (fs.statSync(path.join(root, rel)).isFile()) {
          files.push(rel)
        }
      } catch {
        // Tracked file deleted in working tree; skip.
      }
    }
    return files.sort(compareAscii)
  }

  const files = []
  walkFiles(root, root, files)
  return files.sort(compareAscii)
}

export function measureFiles(root, relPaths) {
  const counts = new Map()
  for (const rel of relPaths) {
    const text = fs.readFileSync(path.join(root, rel), 'utf8')
    counts.set(rel, countLogicalLines(text, rel))
  }
  return counts
}

function readBaselineAtGitRef(root, gitRef) {
  if (!gitRef || gitRef === ZERO_SHA) {
    return { status: 'skipped', reason: 'no base ref' }
  }
  try {
    execFileSync('git', ['cat-file', '-e', `${gitRef}^{commit}`], {
      cwd: root,
      stdio: 'ignore'
    })
  } catch {
    return { status: 'skipped', reason: `base ref ${gitRef} not available locally` }
  }
  try {
    const text = execFileSync('git', ['show', `${gitRef}:${BASELINE_PATH}`], {
      cwd: root,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore']
    })
    return { status: 'ok', text }
  } catch {
    return { status: 'skipped', reason: `${BASELINE_PATH} did not exist at ${gitRef}` }
  }
}

function printViolations(result, baselineGrowth, opts, error) {
  const { newViolations, grew, stale, shrinkable } = result

  if (baselineGrowth) {
    for (const item of baselineGrowth.addedEntries) {
      error(
        `::error file=${BASELINE_PATH}::Baseline may only shrink: added ${item.path} (${item.count})`
      )
    }
    for (const item of baselineGrowth.raisedEntries) {
      error(
        `::error file=${BASELINE_PATH}::Baseline may only shrink: raised ${item.path} (${item.baseCount} -> ${item.headCount})`
      )
    }
  }
  for (const v of newViolations) {
    error(
      `::error file=${v.path}::Exceeds ${v.budget}-line budget: ${v.count} logical lines (+${v.count - v.budget})`
    )
  }
  for (const g of grew) {
    error(
      `::error file=${g.path}::Grandfathered file grew past baseline: ${g.baseline} -> ${g.count} (+${g.count - g.baseline})`
    )
  }
  for (const s of stale) {
    const detail =
      s.reason === 'within-budget'
        ? `now ${s.count} <= ${s.budget} budget`
        : 'file removed or excluded'
    error(`::error file=${BASELINE_PATH}::Stale baseline entry ${s.path} (${detail})`)
  }
  if (opts.strict) {
    for (const sh of shrinkable) {
      error(
        `::error file=${BASELINE_PATH}::Shrinkable baseline entry ${sh.path} (${sh.baseline} -> ${sh.count})`
      )
    }
  }

  error('')
  if (
    baselineGrowth &&
    (baselineGrowth.addedEntries.length > 0 || baselineGrowth.raisedEntries.length > 0)
  ) {
    error(`Baseline grew relative to ${opts.baseRef} (ratchet allows shrinking only):`)
    for (const item of baselineGrowth.addedEntries) {
      error(`  + ${item.path} ${item.count}  (added — split the file instead)`)
    }
    for (const item of baselineGrowth.raisedEntries) {
      error(
        `  ^ ${item.path} ${item.baseCount} -> ${item.headCount}  (raised — extract new code instead)`
      )
    }
    error('')
  }

  if (newViolations.length > 0) {
    error(
      `${newViolations.length} file(s) exceed the file-size budget (${SOURCE_BUDGET} source / ${TEST_BUDGET} test logical lines):`
    )
    for (const v of newViolations) {
      error(`  • ${v.path}: ${v.count} lines (budget ${v.budget}, +${v.count - v.budget})`)
    }
    error('  Fix: split along concrete responsibilities instead of adding to the baseline.')
    error('  See CLAUDE.md -> "Code size and module naming".\n')
  }

  if (grew.length > 0) {
    error(`${grew.length} grandfathered file(s) grew past their baseline count:`)
    for (const g of grew) {
      error(`  • ${g.path}: ${g.count} lines (baseline ${g.baseline}, +${g.count - g.baseline})`)
    }
    error(
      '  Fix: move new logic into a concretely named sibling file so the oversized file does not grow.'
    )
    error('  See CLAUDE.md -> "Code size and module naming".\n')
  }

  if (stale.length > 0) {
    error(`${stale.length} stale baseline entr(y/ies) must be pruned:`)
    for (const s of stale) {
      const detail =
        s.reason === 'within-budget'
          ? `now ${s.count} <= ${s.budget} budget`
          : 'file removed or excluded'
      error(`  • ${s.path} (baseline ${s.baseline}; ${detail})`)
    }
    error('  Fix: bun run check:file-size -- --update --write\n')
  }

  if (opts.strict && shrinkable.length > 0) {
    error(`${shrinkable.length} baseline entr(y/ies) can be tightened (--strict):`)
    for (const sh of shrinkable) {
      error(`  • ${sh.path}: ${sh.baseline} -> ${sh.count} (-${sh.baseline - sh.count})`)
    }
    error('  Fix: bun run check:file-size -- --update --write\n')
  }
}

export function runCheck(root = process.cwd(), opts = {}) {
  const log = opts.log ?? console.log
  const error = opts.error ?? console.error
  const baselineFile = path.join(root, BASELINE_PATH)
  if (!fs.existsSync(baselineFile)) {
    error(
      `::error::Missing ${BASELINE_PATH}. Generate it once with: bun scripts/check-file-size.mjs --init`
    )
    return 1
  }

  const parsed = parseBaseline(fs.readFileSync(baselineFile, 'utf8'))
  if (parsed.errors.length > 0) {
    for (const err of parsed.errors) {
      error(`::error file=${BASELINE_PATH}::${err}`)
    }
    return 1
  }

  let baselineGrowth = null
  if (opts.baseRef) {
    const baseRead = readBaselineAtGitRef(root, opts.baseRef)
    if (baseRead.status === 'ok') {
      const baseParsed = parseBaseline(baseRead.text)
      baselineGrowth = compareBaselines(parsed.entries, baseParsed.entries)
    }
  }

  const files = collectCheckedFiles(root)
  const counts = measureFiles(root, files)
  const result = evaluateFileSizes(counts, parsed.entries)

  const hasBaselineGrowth =
    baselineGrowth !== null &&
    (baselineGrowth.addedEntries.length > 0 || baselineGrowth.raisedEntries.length > 0)
  const hasErrors =
    hasBaselineGrowth ||
    result.newViolations.length > 0 ||
    result.grew.length > 0 ||
    result.stale.length > 0 ||
    (Boolean(opts.strict) && result.shrinkable.length > 0)

  if (hasErrors) {
    printViolations(result, baselineGrowth, opts, error)
    return 1
  }

  log(
    `file-size ratchet OK — ${files.length} files checked, ${parsed.entries.size} grandfathered (budget ${SOURCE_BUDGET} source / ${TEST_BUDGET} test).`
  )
  if (result.shrinkable.length > 0) {
    const saved = result.shrinkable.reduce((sum, item) => sum + (item.baseline - item.count), 0)
    log(
      `Note: ${result.shrinkable.length} grandfathered file(s) shrank by ${saved} line(s). Tighten with: bun run check:file-size -- --update --write`
    )
  }
  return 0
}

export function runUpdate(root = process.cwd(), opts = {}) {
  const log = opts.log ?? console.log
  const error = opts.error ?? console.error
  const baselineFile = path.join(root, BASELINE_PATH)
  if (!fs.existsSync(baselineFile)) {
    error(`::error::Missing ${BASELINE_PATH}. Run --init first.`)
    return 1
  }
  const parsed = parseBaseline(fs.readFileSync(baselineFile, 'utf8'))
  if (parsed.errors.length > 0) {
    for (const err of parsed.errors) {
      error(`::error file=${BASELINE_PATH}::${err}`)
    }
    return 1
  }

  const files = collectCheckedFiles(root)
  const counts = measureFiles(root, files)
  const shrunk = computeShrunkBaseline(counts, parsed.entries)
  const result = evaluateFileSizes(counts, shrunk.nextBaseline)

  if (shrunk.diffText) {
    log(shrunk.diffText)
    const droppedLines =
      shrunk.removed.reduce((sum, r) => sum + r.baseline, 0) +
      shrunk.lowered.reduce((sum, l) => sum + (l.baseline - l.count), 0)
    if (opts.write) {
      fs.writeFileSync(baselineFile, formatBaseline(shrunk.nextBaseline))
      log(
        `Updated ${BASELINE_PATH}: ${shrunk.removed.length} removed, ${shrunk.lowered.length} lowered (${shrunk.nextBaseline.size} entries remaining, -${droppedLines} baseline lines).`
      )
    } else {
      log(
        `Dry run: ${shrunk.removed.length} removed, ${shrunk.lowered.length} lowered (${shrunk.nextBaseline.size} entries would remain). Pass --update --write to apply.`
      )
    }
  } else {
    log(`Baseline is already minimal (${parsed.entries.size} entries).`)
  }

  if (result.newViolations.length > 0 || result.grew.length > 0) {
    error(
      `::error::--update only removes or lowers entries; ${result.newViolations.length} new violation(s) and ${result.grew.length} grown file(s) remain — split those files instead.`
    )
    printViolations(
      { ...result, stale: [], shrinkable: [] },
      null,
      { strict: false, baseRef: null },
      error
    )
    return 1
  }
  return 0
}

export function runInit(root = process.cwd(), opts = {}) {
  const log = opts.log ?? console.log
  const error = opts.error ?? console.error
  const baselineFile = path.join(root, BASELINE_PATH)
  if (fs.existsSync(baselineFile) && !opts.force) {
    error(
      `::error::${BASELINE_PATH} already exists. Use --update --write to shrink it, or --init --force to regenerate.`
    )
    return 1
  }
  const files = collectCheckedFiles(root)
  const counts = measureFiles(root, files)
  const offenders = new Map()
  for (const rel of files) {
    const count = counts.get(rel)
    if (count > budgetForPath(rel)) {
      offenders.set(rel, count)
    }
  }
  fs.mkdirSync(path.dirname(baselineFile), { recursive: true })
  fs.writeFileSync(baselineFile, formatBaseline(offenders))
  log(`Wrote ${BASELINE_PATH} with ${offenders.size} entries (${files.length} files scanned).`)
  return 0
}

export function parseCliArgs(argv) {
  const opts = {
    mode: 'check',
    write: false,
    strict: false,
    force: false,
    baseRef: null,
    help: false
  }
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--update') opts.mode = 'update'
    else if (arg === '--write') opts.write = true
    else if (arg === '--init') opts.mode = 'init'
    else if (arg === '--force') opts.force = true
    else if (arg === '--strict') opts.strict = true
    else if (arg === '--base') {
      const next = argv[++i]
      if (!next || next.startsWith('-')) {
        throw new Error('--base requires a git ref argument')
      }
      opts.baseRef = next
    } else if (arg.startsWith('--base=')) {
      const value = arg.slice('--base='.length)
      if (!value) throw new Error('--base requires a git ref argument')
      opts.baseRef = value
    } else if (arg === '--help' || arg === '-h') opts.help = true
    else throw new Error(`Unknown option: ${arg}`)
  }
  return opts
}

function printHelp() {
  console.log(
    [
      'Usage: bun scripts/check-file-size.mjs [options]',
      '',
      'Options:',
      '  (default)          Check all source/test files against budgets and baseline',
      '  --base <git-ref>   Also fail if config/file-size-baseline.txt grew relative to <git-ref>',
      '  --strict           Also fail when any grandfathered file shrank without updating baseline',
      '  --update           Print a shrink-only diff for config/file-size-baseline.txt (dry run)',
      '  --update --write   Apply the shrink-only update to config/file-size-baseline.txt',
      '  --init             Bootstrap config/file-size-baseline.txt (refuses overwrite without --force)',
      '  -h, --help         Show this help'
    ].join('\n')
  )
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  let opts
  try {
    opts = parseCliArgs(process.argv.slice(2))
  } catch (err) {
    console.error(`::error::${err.message}`)
    printHelp()
    process.exit(2)
  }

  if (opts.help) {
    printHelp()
    process.exit(0)
  }

  const root = process.cwd()
  if (opts.mode === 'init') process.exit(runInit(root, opts))
  if (opts.mode === 'update') process.exit(runUpdate(root, opts))
  process.exit(runCheck(root, opts))
}
