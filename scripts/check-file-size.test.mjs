import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { afterEach, describe, expect, it } from 'bun:test'
import { countLogicalLines } from './file-size-counter.mjs'
import {
  BASELINE_PATH,
  SOURCE_BUDGET,
  TEST_BUDGET,
  budgetForPath,
  compareBaselines,
  computeShrunkBaseline,
  evaluateFileSizes,
  formatBaseline,
  isExcludedPath,
  isTestFile,
  parseBaseline
} from './file-size-baseline.mjs'
import { parseCliArgs, runCheck, runInit, runUpdate } from './check-file-size.mjs'

const tempDirs = []

function makeTempDir() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ton618-file-size-test-'))
  tempDirs.push(dir)
  return dir
}

function writeLines(dir, relPath, lineCount, bodyLine = 'export const x = 1') {
  const full = path.join(dir, relPath)
  fs.mkdirSync(path.dirname(full), { recursive: true })
  const lines = Array.from({ length: lineCount }, (_, idx) =>
    bodyLine.replaceAll('__I__', String(idx))
  )
  fs.writeFileSync(full, `${lines.join('\n')}\n`)
}

afterEach(() => {
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop()
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

describe('countLogicalLines', () => {
  it('ignores blank lines, line comments, and block comments in Go', () => {
    const src = [
      'package demo',
      '',
      '// Top comment',
      '/* Multi-line',
      '   block comment */',
      'import "fmt" // trailing comment counts as code',
      '',
      'func run() {',
      '  /* inline comment */ fmt.Println("https://example.com /* not a comment */")',
      "  r := '/' // rune literal",
      '  raw := `',
      '    // inside raw string is code',
      '',
      '    /* also inside raw string */',
      '  `',
      '  fmt.Println(r, raw)',
      '}'
    ].join('\n')

    // Counted lines: package, import, func, fmt.Println, r :=, raw := `, // inside, /* also, `, fmt.Println, }
    expect(countLogicalLines(src, 'demo.go')).toBe(11)
  })

  it('handles Go raw strings with trailing backslashes (no escape semantics)', () => {
    const src = [
      'package demo',
      'const s = `\\` // comment after closed raw string',
      '// full comment line',
      'const y = 2'
    ].join('\n')
    expect(countLogicalLines(src, '.go')).toBe(3)
  })

  it('handles TS/MJS comments, hashbang, strings, template expressions, and regexes', () => {
    const src = [
      '#!/usr/bin/env bun',
      '// leading comment',
      'const url = "https://example.com/a/*b*/"',
      "const single = '// still code'",
      'const re1 = /\\/\\*/g // regex containing /* does not open block comment',
      'const re2 = /[/]/ // slash inside character class',
      'const ratio = (10 + 2) / 2',
      'const tpl = `',
      '  // literal line in template',
      '  ${',
      '    // real comment inside interpolation',
      '    1 + 2',
      '  }',
      '`',
      '/* block',
      '   comment */ export const ok = true'
    ].join('\n')

    // Counted: url, single, re1, re2, ratio, tpl = `, // literal, ${, 1 + 2, }, `, export const ok
    expect(countLogicalLines(src, 'sample.ts')).toBe(12)
    expect(countLogicalLines(src, 'sample.mjs')).toBe(12)
  })

  it('skips JSX comments in TSX while keeping closing tags and JSX apostrophes accurate', () => {
    const src = [
      'export function Card({ count, total }: { count: number; total: number }) {',
      '  return (',
      '    <div>',
      '      {/* single-line JSX comment */}',
      '      {/*',
      '        multi-line JSX comment',
      '      */}',
      "      <p>Don't break on apostrophe</p>",
      '      <span>{count} / {total}</span>',
      '      <>fragment</>',
      '    </div>',
      '  )',
      '}'
    ].join('\n')

    // 13 total lines minus 4 JSX comment lines = 9 logical lines.
    expect(countLogicalLines(src, 'card.tsx')).toBe(9)
  })

  it('counts CSS rules while ignoring block comments and keeping URLs inside strings', () => {
    const src = [
      '/* Header comment',
      '   spanning two lines */',
      '',
      '.btn {',
      '  color: red; /* inline comment */',
      '  background-image: url("https://example.com/a.svg");',
      '  content: "/* not a comment */";',
      '}'
    ].join('\n')

    expect(countLogicalLines(src, 'styles.css')).toBe(5)
  })

  it('normalizes CRLF and UTF-8 BOM', () => {
    const src = '﻿// comment\r\n\r\nconst a = 1\r\nconst b = 2'
    expect(countLogicalLines(src, '.ts')).toBe(2)
  })

  it('throws on unsupported extensions', () => {
    expect(() => countLogicalLines('hello', 'README.md')).toThrow()
  })
})

describe('exclusions and budgets', () => {
  it('assigns 600 to source files and 1000 to tests', () => {
    expect(isTestFile('server/internal/turn/coordinator.go')).toBe(false)
    expect(budgetForPath('server/internal/turn/coordinator.go')).toBe(SOURCE_BUDGET)
    expect(budgetForPath('packages/views/thread/thread-page.tsx')).toBe(SOURCE_BUDGET)
    expect(budgetForPath('packages/ui/styles/motion.css')).toBe(SOURCE_BUDGET)
    expect(budgetForPath('scripts/check-file-size.mjs')).toBe(SOURCE_BUDGET)

    expect(isTestFile('server/internal/turn/coordinator_test.go')).toBe(true)
    expect(budgetForPath('server/internal/turn/coordinator_test.go')).toBe(TEST_BUDGET)
    expect(budgetForPath('packages/core/stores/thread-stream-store.test.ts')).toBe(TEST_BUDGET)
    expect(budgetForPath('packages/views/thread/turn-view.spec.tsx')).toBe(TEST_BUDGET)
    expect(budgetForPath('scripts/check-file-size.test.mjs')).toBe(TEST_BUDGET)
  })

  it('excludes generated files, migrations, fixtures, vendored/build dirs, and lockfiles', () => {
    const excluded = [
      'server/internal/api/types.generated.go',
      'packages/core/generated/schema.ts',
      'packages/core/__generated__/types.ts',
      'server/internal/proto/service.pb.go',
      'server/internal/model/status_string.go',
      'apps/docs/next-env.d.ts',
      'server/internal/db/migrations/001_initial.sql',
      'server/internal/db/migrations/runner.go',
      'packages/core/fixtures/cloud.ts',
      'apps/cli/tests/unit/cloud-fixtures.ts',
      'server/internal/turn/testdata/sample.go',
      'packages/views/__fixtures__/thread.tsx',
      'vendor/github.com/foo/bar.go',
      'third_party/lib/index.ts',
      'sandbox/e2b-runtime/packages/api/internal/handlers/sandboxes.go',
      'sandbox/e2b-runtime/embed/compose/scripts/node/smoke.mjs',
      'node_modules/pkg/index.ts',
      'apps/cli/dist/cli.mjs',
      'apps/docs/.next/types/routes.ts',
      'apps/docs/.source/index.ts',
      'bun.lock',
      'bun.lockb',
      'package-lock.json',
      'pnpm-lock.yaml',
      'yarn.lock',
      'server/go.sum'
    ]
    for (const p of excluded) {
      expect(isExcludedPath(p)).toBe(true)
    }

    const included = [
      'packages/core/api/client.ts',
      'server/internal/turn/coordinator.go',
      'server/internal/db/migration_029_test.go',
      'packages/ui/styles/motion.css',
      'scripts/check-file-size.mjs',
      'sandbox/e2bd/manager.go',
      'sandbox/bare-metal/check.mjs',
      'sandbox/templates/ubuntu-24-04/check.ts'
    ]
    for (const p of included) {
      expect(isExcludedPath(p)).toBe(false)
    }
  })
})

describe('baseline parsing, evaluation, and shrink-only diffing', () => {
  it('round-trips formatted baselines and validates invalid entries', () => {
    const map = new Map([
      ['z/file.go', 700],
      ['a/file.ts', 650]
    ])
    const formatted = formatBaseline(map)
    const parsed = parseBaseline(formatted)
    expect(parsed.errors).toEqual([])
    expect([...parsed.entries.entries()]).toEqual([
      ['a/file.ts', 650],
      ['z/file.go', 700]
    ])

    const invalid = parseBaseline(
      [
        '# comment',
        'bad line without count',
        'a/small.ts 600',
        'a/dup.ts 700',
        'a/dup.ts 701',
        'packages/core/fixtures/cloud.ts 900'
      ].join('\n')
    )
    expect(invalid.errors.length).toBe(4)
  })

  it('classifies new violations, growth, stale entries, and shrinkable entries', () => {
    const baseline = new Map([
      ['a/grew.ts', 700],
      ['b/unchanged.go', 800],
      ['c/shrank.tsx', 900],
      ['d/fixed.ts', 650],
      ['e/deleted.go', 750],
      ['f/big_test.go', 1100]
    ])
    const current = new Map([
      ['a/grew.ts', 701],
      ['b/unchanged.go', 800],
      ['c/shrank.tsx', 820],
      ['d/fixed.ts', 580],
      ['f/big_test.go', 1100],
      ['g/new-over.ts', 601],
      ['h/new-test-over.test.ts', 1001],
      ['i/ok.ts', 600],
      ['j/ok.test.ts', 1000]
    ])

    const res = evaluateFileSizes(current, baseline)
    expect(res.newViolations).toEqual([
      { path: 'g/new-over.ts', count: 601, budget: 600 },
      { path: 'h/new-test-over.test.ts', count: 1001, budget: 1000 }
    ])
    expect(res.grew).toEqual([{ path: 'a/grew.ts', count: 701, baseline: 700, budget: 600 }])
    expect(res.stale).toEqual([
      { path: 'd/fixed.ts', baseline: 650, count: 580, budget: 600, reason: 'within-budget' },
      {
        path: 'e/deleted.go',
        baseline: 750,
        count: null,
        budget: 600,
        reason: 'missing-or-excluded'
      }
    ])
    expect(res.shrinkable).toEqual([
      { path: 'c/shrank.tsx', baseline: 900, count: 820, budget: 600 }
    ])
    expect(res.unchanged).toBe(2)
  })

  it('detects baseline growth against a base ref', () => {
    const base = new Map([
      ['a.ts', 700],
      ['b.ts', 800],
      ['c.ts', 900]
    ])
    const shrunkHead = new Map([
      ['a.ts', 700],
      ['b.ts', 750]
    ])
    expect(compareBaselines(shrunkHead, base)).toEqual({ addedEntries: [], raisedEntries: [] })

    const grownHead = new Map([
      ['a.ts', 705],
      ['b.ts', 800],
      ['d.ts', 650]
    ])
    expect(compareBaselines(grownHead, base)).toEqual({
      addedEntries: [{ path: 'd.ts', count: 650 }],
      raisedEntries: [{ path: 'a.ts', baseCount: 700, headCount: 705 }]
    })
  })

  it('computeShrunkBaseline only removes or lowers entries and never adds or raises', () => {
    const baseline = new Map([
      ['a/grew.ts', 700],
      ['b/shrank.ts', 800],
      ['c/fixed.ts', 650],
      ['d/deleted.go', 720]
    ])
    const current = new Map([
      ['a/grew.ts', 750],
      ['b/shrank.ts', 680],
      ['c/fixed.ts', 590],
      ['e/brand-new-huge.ts', 999]
    ])

    const shrunk = computeShrunkBaseline(current, baseline)
    expect([...shrunk.nextBaseline.entries()]).toEqual([
      ['a/grew.ts', 700], // kept at baseline, never raised to 750
      ['b/shrank.ts', 680] // lowered
    ])
    expect(shrunk.nextBaseline.has('e/brand-new-huge.ts')).toBe(false)
    expect(shrunk.removed.map((r) => r.path)).toEqual(['c/fixed.ts', 'd/deleted.go'])
    expect(shrunk.lowered).toEqual([{ path: 'b/shrank.ts', baseline: 800, count: 680 }])
    expect(shrunk.diffText).toBe(
      [
        `--- ${BASELINE_PATH}`,
        `+++ ${BASELINE_PATH}`,
        '-b/shrank.ts 800',
        '+b/shrank.ts 680',
        '-c/fixed.ts 650',
        '-d/deleted.go 720'
      ].join('\n')
    )
  })
})

function makeIo() {
  const out = []
  const err = []
  return {
    out,
    err,
    opts: {
      log: (msg) => out.push(String(msg)),
      error: (msg) => err.push(String(msg))
    }
  }
}

describe('CLI integration (init, check, update, and --base ratchet)', () => {
  it('enforces the budget, shrinks via --update --write, and never adds new violations', () => {
    const dir = makeTempDir()
    writeLines(dir, 'src/small.ts', 20, 'export const v__I__ = __I__')
    writeLines(dir, 'src/legacy.ts', 650, 'export const v__I__ = __I__')
    writeLines(dir, 'packages/core/fixtures/huge.ts', 900, 'export const f__I__ = __I__')

    // Bootstrap baseline: only src/legacy.ts should appear (fixture and vendored e2b-runtime are excluded).
    writeLines(dir, 'sandbox/e2b-runtime/packages/api/huge.go', 950, 'var v__I__ = __I__')
    writeLines(dir, 'sandbox/e2bd/ok.go', 120, 'var e__I__ = __I__')
    expect(runInit(dir, makeIo().opts)).toBe(0)
    expect(runInit(dir, makeIo().opts)).toBe(1) // refuses overwrite without --force
    const initial = parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8'))
    expect([...initial.entries.entries()]).toEqual([['src/legacy.ts', 650]])
    expect(runCheck(dir, makeIo().opts)).toBe(0)

    // Oversized custom code in sandbox/e2bd/ MUST still fail the 600-line budget.
    writeLines(dir, 'sandbox/e2bd/too-big.go', 605, 'var big__I__ = __I__')
    const e2bdIo = makeIo()
    expect(runCheck(dir, e2bdIo.opts)).toBe(1)
    expect(e2bdIo.err.join('\n')).toContain('sandbox/e2bd/too-big.go')
    fs.unlinkSync(path.join(dir, 'sandbox/e2bd/too-big.go'))
    expect(runCheck(dir, makeIo().opts)).toBe(0)

    // Growing a grandfathered file fails.
    writeLines(dir, 'src/legacy.ts', 651, 'export const v__I__ = __I__')
    const grewIo = makeIo()
    expect(runCheck(dir, grewIo.opts)).toBe(1)
    expect(grewIo.err.join('\n')).toContain('650 -> 651')

    // Shrinking a grandfathered file still over budget passes default check, fails --strict.
    writeLines(dir, 'src/legacy.ts', 620, 'export const v__I__ = __I__')
    const shrankIo = makeIo()
    expect(runCheck(dir, shrankIo.opts)).toBe(0)
    expect(shrankIo.out.join('\n')).toContain('shrank by 30 line(s)')
    expect(runCheck(dir, { ...makeIo().opts, strict: true })).toBe(1)

    // Dry-run --update prints diff without editing the baseline file.
    const dryIo = makeIo()
    expect(runUpdate(dir, { ...dryIo.opts, write: false })).toBe(0)
    expect(dryIo.out.join('\n')).toContain('-src/legacy.ts 650\n+src/legacy.ts 620')
    expect(
      parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8')).entries.get(
        'src/legacy.ts'
      )
    ).toBe(650)

    // --update --write lowers the baseline to 620.
    expect(runUpdate(dir, { ...makeIo().opts, write: true })).toBe(0)
    expect(
      parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8')).entries.get(
        'src/legacy.ts'
      )
    ).toBe(620)

    // Dropping below budget makes the baseline entry stale -> fails until pruned.
    writeLines(dir, 'src/legacy.ts', 500, 'export const v__I__ = __I__')
    expect(runCheck(dir, makeIo().opts)).toBe(1)
    expect(runUpdate(dir, { ...makeIo().opts, write: true })).toBe(0)
    expect(parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8')).entries.size).toBe(
      0
    )
    expect(runCheck(dir, makeIo().opts)).toBe(0)

    // A new file over 600 fails check AND --update refuses to add it.
    writeLines(dir, 'src/new-offender.ts', 610, 'export const n__I__ = __I__')
    expect(runCheck(dir, makeIo().opts)).toBe(1)
    const addIo = makeIo()
    expect(runUpdate(dir, { ...addIo.opts, write: true })).toBe(1)
    expect(addIo.err.join('\n')).toContain('only removes or lowers entries')
    expect(parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8')).entries.size).toBe(
      0
    )
  })

  it('rejects manual baseline additions or count bumps relative to --base <git-ref>', () => {
    const dir = makeTempDir()
    const git = (args) =>
      execFileSync('git', args, {
        cwd: dir,
        stdio: 'ignore',
        env: {
          ...process.env,
          GIT_CONFIG_NOSYSTEM: '1',
          GIT_CONFIG_GLOBAL: '/dev/null',
          GIT_AUTHOR_NAME: 'Test',
          GIT_AUTHOR_EMAIL: 'test@example.com',
          GIT_COMMITTER_NAME: 'Test',
          GIT_COMMITTER_EMAIL: 'test@example.com'
        }
      })

    git(['init', '-q', '--template='])
    writeLines(dir, 'src/legacy.ts', 650, 'export const v__I__ = __I__')
    expect(runInit(dir, makeIo().opts)).toBe(0)
    git(['add', '.'])
    git(['commit', '-q', '--no-verify', '-m', 'init'])

    // Raising the baseline count manually in the working tree must fail --base HEAD.
    writeLines(dir, 'src/legacy.ts', 660, 'export const v__I__ = __I__')
    fs.writeFileSync(
      path.join(dir, BASELINE_PATH),
      formatBaseline(new Map([['src/legacy.ts', 660]]))
    )
    const raisedIo = makeIo()
    expect(runCheck(dir, { ...raisedIo.opts, baseRef: 'HEAD' })).toBe(1)
    expect(raisedIo.err.join('\n')).toContain('raised src/legacy.ts (650 -> 660)')

    // Adding a brand-new entry manually must also fail --base HEAD.
    writeLines(dir, 'src/legacy.ts', 650, 'export const v__I__ = __I__')
    writeLines(dir, 'src/added.ts', 620, 'export const a__I__ = __I__')
    fs.writeFileSync(
      path.join(dir, BASELINE_PATH),
      formatBaseline(
        new Map([
          ['src/legacy.ts', 650],
          ['src/added.ts', 620]
        ])
      )
    )
    const addedIo = makeIo()
    expect(runCheck(dir, { ...addedIo.opts, baseRef: 'HEAD' })).toBe(1)
    expect(addedIo.err.join('\n')).toContain('added src/added.ts (620)')

    // Shrinking the baseline passes --base HEAD.
    fs.unlinkSync(path.join(dir, 'src/added.ts'))
    writeLines(dir, 'src/legacy.ts', 620, 'export const v__I__ = __I__')
    fs.writeFileSync(
      path.join(dir, BASELINE_PATH),
      formatBaseline(new Map([['src/legacy.ts', 620]]))
    )
    expect(runCheck(dir, { ...makeIo().opts, baseRef: 'HEAD' })).toBe(0)
  })

  it('parses CLI flags and rejects unknown or incomplete options', () => {
    expect(parseCliArgs(['--update', '--write'])).toMatchObject({ mode: 'update', write: true })
    expect(parseCliArgs(['--base', 'origin/main', '--strict'])).toMatchObject({
      mode: 'check',
      baseRef: 'origin/main',
      strict: true
    })
    expect(parseCliArgs(['--base=HEAD~1'])).toMatchObject({ baseRef: 'HEAD~1' })
    expect(() => parseCliArgs(['--base'])).toThrow()
    expect(() => parseCliArgs(['--bogus'])).toThrow()
  })
})
