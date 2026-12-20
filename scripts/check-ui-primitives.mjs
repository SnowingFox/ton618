import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import process from 'node:process'
import { pathToFileURL } from 'node:url'
import { scanRawControls } from './ui-primitives-scanner.mjs'
import {
  BASELINE_PATH,
  NATIVE_CONTROL_ALLOWLIST,
  WALK_SKIP_DIRS,
  compareAscii,
  compareBaselines,
  computeShrunkBaseline,
  evaluateUiPrimitives,
  formatBaseline,
  isCheckedPath,
  normalizeRelPath,
  parseBaseline,
  partitionControls,
  validateAllowlist
} from './ui-primitives-baseline.mjs'

// Shrink-only @ton618/ui primitives ratchet CLI for ton618 (TON-252).
// Run via: bun scripts/check-ui-primitives.mjs [--base <git-ref>] [--update [--write]]

const ZERO_SHA = '0000000000000000000000000000000000000000'

function walkFiles(root, dir, out) {
  for (const dirent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (dirent.isDirectory()) {
      if (!WALK_SKIP_DIRS.has(dirent.name)) {
        walkFiles(root, path.join(dir, dirent.name), out)
      }
      continue
    }
    if (!dirent.isFile()) continue
    const rel = normalizeRelPath(path.relative(root, path.join(dir, dirent.name)))
    if (isCheckedPath(rel)) {
      out.push(rel)
    }
  }
}

export function collectCheckedFiles(root = process.cwd()) {
  if (fs.existsSync(path.join(root, '.git'))) {
    const raw = execFileSync(
      'git',
      ['ls-files', '--cached', '--others', '--exclude-standard', '--', '*.tsx', '*.jsx'],
      { cwd: root, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }
    )
    const seen = new Set()
    const files = []
    for (const line of raw.split('\n')) {
      if (!line) continue
      const rel = normalizeRelPath(line)
      if (seen.has(rel) || !isCheckedPath(rel)) continue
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

export function measureFiles(root, relPaths, allowlist = NATIVE_CONTROL_ALLOWLIST) {
  validateAllowlist(allowlist)
  const findings = new Map()
  for (const rel of relPaths) {
    const text = fs.readFileSync(path.join(root, rel), 'utf8')
    const controls = scanRawControls(text)
    const { violations, allowlisted } = partitionControls(controls, allowlist)
    findings.set(rel, {
      count: violations.length,
      violations,
      allowlisted
    })
  }
  return findings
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

function summarizeControlLocations(violations, limit = 8) {
  if (!violations || violations.length === 0) return ''
  const shown = violations.slice(0, limit).map((v) => `<${v.tag}> L${v.line}`)
  if (violations.length > limit) {
    shown.push(`+${violations.length - limit} more`)
  }
  return shown.join(', ')
}

function staleDetail(item) {
  if (item.reason === 'clean') {
    return `now 0 raw controls (was ${item.baseline})`
  }
  if (item.reason === 'shrunk') {
    return `count dropped ${item.baseline} -> ${item.count}`
  }
  return 'file removed or excluded'
}

function printViolations(result, baselineGrowth, opts, error) {
  const { newViolations, grew, stale } = result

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
    if (v.violations && v.violations.length > 0) {
      for (const hit of v.violations) {
        error(
          `::error file=${v.path},line=${hit.line}::Raw <${hit.tag}> is disallowed in new or clean UI files; use @ton618/ui primitives (Button, Pressable, Input, Select, Textarea)`
        )
      }
    } else {
      error(
        `::error file=${v.path}::Disallowed raw HTML control(s) in new or clean UI file (${v.count})`
      )
    }
  }
  for (const g of grew) {
    error(
      `::error file=${g.path}::Grandfathered file introduced more raw HTML controls than baseline: ${g.baseline} -> ${g.count} (+${g.count - g.baseline})`
    )
  }
  for (const s of stale) {
    error(`::error file=${BASELINE_PATH}::Stale baseline entry ${s.path} (${staleDetail(s)})`)
  }

  error('')
  if (
    baselineGrowth &&
    (baselineGrowth.addedEntries.length > 0 || baselineGrowth.raisedEntries.length > 0)
  ) {
    error(`Baseline grew relative to ${opts.baseRef} (ratchet allows shrinking only):`)
    for (const item of baselineGrowth.addedEntries) {
      error(`  + ${item.path} ${item.count}  (added — use @ton618/ui primitives instead)`)
    }
    for (const item of baselineGrowth.raisedEntries) {
      error(
        `  ^ ${item.path} ${item.baseCount} -> ${item.headCount}  (raised — use @ton618/ui primitives instead)`
      )
    }
    error('')
  }

  if (newViolations.length > 0) {
    error(`${newViolations.length} new or clean UI file(s) contain raw HTML controls:`)
    for (const v of newViolations) {
      const locs = summarizeControlLocations(v.violations)
      error(`  • ${v.path}: ${v.count} raw control(s)${locs ? ` (${locs})` : ''}`)
    }
    error(
      '  Fix: reuse @ton618/ui primitives — Button for action/icon buttons, Pressable for clickable rows/cards/tabs/disclosures, Input, Select, Textarea, Switch.'
    )
    error(
      '  Layout safety: NEVER wrap multi-line rows/cards/section headers in <Button> — use <Pressable>.'
    )
    error('  See CLAUDE.md -> "UI primitives (@ton618/ui)".\n')
  }

  if (grew.length > 0) {
    error(`${grew.length} grandfathered UI file(s) increased their raw HTML control count:`)
    for (const g of grew) {
      const locs = summarizeControlLocations(g.violations)
      error(
        `  • ${g.path}: ${g.count} raw control(s) (baseline ${g.baseline}, +${g.count - g.baseline})${locs ? ` (${locs})` : ''}`
      )
    }
    error(
      '  Fix: use @ton618/ui primitives (Button, Pressable, Input, Select, Textarea) for new or modified controls.'
    )
    error(
      '  Layout safety: NEVER wrap multi-line rows/cards/section headers in <Button> — use <Pressable>.'
    )
    error('  See CLAUDE.md -> "UI primitives (@ton618/ui)".\n')
  }

  if (stale.length > 0) {
    error(`${stale.length} stale baseline entr(y/ies) must be tightened:`)
    for (const s of stale) {
      error(`  • ${s.path} (baseline ${s.baseline}; ${staleDetail(s)})`)
    }
    error('  Fix: bun run check:ui-primitives -- --update --write\n')
  }
}

export function runCheck(root = process.cwd(), opts = {}) {
  const log = opts.log ?? console.log
  const error = opts.error ?? console.error
  validateAllowlist(opts.allowlist ?? NATIVE_CONTROL_ALLOWLIST)

  const baselineFile = path.join(root, BASELINE_PATH)
  if (!fs.existsSync(baselineFile)) {
    error(
      `::error::Missing ${BASELINE_PATH}. Generate it once with: bun scripts/check-ui-primitives.mjs --init`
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
  const findings = measureFiles(root, files, opts.allowlist ?? NATIVE_CONTROL_ALLOWLIST)
  const result = evaluateUiPrimitives(findings, parsed.entries)

  const hasBaselineGrowth =
    baselineGrowth !== null &&
    (baselineGrowth.addedEntries.length > 0 || baselineGrowth.raisedEntries.length > 0)
  const hasErrors =
    hasBaselineGrowth ||
    result.newViolations.length > 0 ||
    result.grew.length > 0 ||
    result.stale.length > 0

  if (hasErrors) {
    printViolations(result, baselineGrowth, opts, error)
    return 1
  }

  let totalRaw = 0
  let totalAllowlisted = 0
  for (const item of findings.values()) {
    totalRaw += item.count
    totalAllowlisted += item.allowlisted.length
  }
  log(
    `ui-primitives ratchet OK — ${files.length} files checked, ${parsed.entries.size} grandfathered (${totalRaw} raw controls), ${totalAllowlisted} allowlisted native control(s).`
  )
  return 0
}

export function runUpdate(root = process.cwd(), opts = {}) {
  const log = opts.log ?? console.log
  const error = opts.error ?? console.error
  validateAllowlist(opts.allowlist ?? NATIVE_CONTROL_ALLOWLIST)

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
  const findings = measureFiles(root, files, opts.allowlist ?? NATIVE_CONTROL_ALLOWLIST)
  const shrunk = computeShrunkBaseline(findings, parsed.entries)
  const result = evaluateUiPrimitives(findings, shrunk.nextBaseline)

  if (shrunk.diffText) {
    log(shrunk.diffText)
    const droppedControls =
      shrunk.removed.reduce((sum, r) => sum + r.baseline, 0) +
      shrunk.lowered.reduce((sum, l) => sum + (l.baseline - l.count), 0)
    if (opts.write) {
      fs.writeFileSync(baselineFile, formatBaseline(shrunk.nextBaseline))
      log(
        `Updated ${BASELINE_PATH}: ${shrunk.removed.length} removed, ${shrunk.lowered.length} lowered (${shrunk.nextBaseline.size} entries remaining, -${droppedControls} raw control(s)).`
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
      `::error::--update only removes or lowers entries; ${result.newViolations.length} new violation(s) and ${result.grew.length} grown file(s) remain — use @ton618/ui primitives instead.`
    )
    printViolations({ ...result, stale: [] }, null, { baseRef: null }, error)
    return 1
  }
  return 0
}

export function runInit(root = process.cwd(), opts = {}) {
  const log = opts.log ?? console.log
  const error = opts.error ?? console.error
  validateAllowlist(opts.allowlist ?? NATIVE_CONTROL_ALLOWLIST)

  const baselineFile = path.join(root, BASELINE_PATH)
  if (fs.existsSync(baselineFile) && !opts.force) {
    error(
      `::error::${BASELINE_PATH} already exists. Use --update --write to shrink it, or --init --force to regenerate.`
    )
    return 1
  }
  const files = collectCheckedFiles(root)
  const findings = measureFiles(root, files, opts.allowlist ?? NATIVE_CONTROL_ALLOWLIST)
  const offenders = new Map()
  let totalRaw = 0
  let totalAllowlisted = 0
  for (const rel of files) {
    const item = findings.get(rel)
    totalAllowlisted += item.allowlisted.length
    if (item.count > 0) {
      offenders.set(rel, item.count)
      totalRaw += item.count
    }
  }
  fs.mkdirSync(path.dirname(baselineFile), { recursive: true })
  fs.writeFileSync(baselineFile, formatBaseline(offenders))
  log(
    `Wrote ${BASELINE_PATH} with ${offenders.size} entries (${totalRaw} raw controls across ${files.length} files scanned; ${totalAllowlisted} allowlisted native control(s)).`
  )
  return 0
}

export function parseCliArgs(argv) {
  const opts = {
    mode: 'check',
    write: false,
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
      'Usage: bun scripts/check-ui-primitives.mjs [options]',
      '',
      'Options:',
      '  (default)          Check scoped UI files for raw <button>/<input>/<select>/<textarea> against baseline',
      '  --base <git-ref>   Also fail if config/ui-primitives-baseline.txt grew relative to <git-ref>',
      '  --update           Print a shrink-only diff for config/ui-primitives-baseline.txt (dry run)',
      '  --update --write   Apply the shrink-only update to config/ui-primitives-baseline.txt',
      '  --init             Bootstrap config/ui-primitives-baseline.txt (refuses overwrite without --force)',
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
