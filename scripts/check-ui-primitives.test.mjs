import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { afterEach, describe, expect, it } from 'bun:test'
import { scanRawControls } from './ui-primitives-scanner.mjs'
import {
  BASELINE_PATH,
  NATIVE_CONTROL_ALLOWLIST,
  compareBaselines,
  computeShrunkBaseline,
  evaluateUiPrimitives,
  formatBaseline,
  hasHiddenUtilityClass,
  isCheckedPath,
  isExcludedPath,
  parseBaseline,
  partitionControls,
  validateAllowlist
} from './ui-primitives-baseline.mjs'
import { parseCliArgs, runCheck, runInit, runUpdate } from './check-ui-primitives.mjs'

const tempDirs = []

function makeTempDir() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ton618-ui-primitives-test-'))
  tempDirs.push(dir)
  return dir
}

function writeFile(dir, relPath, content) {
  const full = path.join(dir, relPath)
  fs.mkdirSync(path.dirname(full), { recursive: true })
  fs.writeFileSync(full, content)
}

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

afterEach(() => {
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop()
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

describe('scanRawControls', () => {
  it('detects raw button, input, select, and textarea tags with accurate line numbers', () => {
    const src = [
      'import { Button, Pressable, Input, Select, Textarea } from "@ton618/ui"',
      '',
      'export function Demo() {',
      '  return (',
      '    <div>',
      '      <Button variant="outline">OK</Button>',
      '      <Pressable onClick={() => {}}>Row</Pressable>',
      '      <Input placeholder="name" />',
      '      <Select />',
      '      <Textarea />',
      '      <button type="button">Raw btn</button>',
      '      <input',
      '        type="text"',
      '        placeholder="raw"',
      '      />',
      '      <select value="a"><option value="a">A</option></select>',
      '      <textarea rows={3} />',
      '    </div>',
      '  )',
      '}'
    ].join('\n')

    const hits = scanRawControls(src)
    expect(hits.map((h) => ({ tag: h.tag, line: h.line, selfClosing: h.selfClosing }))).toEqual([
      { tag: 'button', line: 11, selfClosing: false },
      { tag: 'input', line: 12, selfClosing: true },
      { tag: 'select', line: 16, selfClosing: false },
      { tag: 'textarea', line: 17, selfClosing: true }
    ])
    expect(hits[0].attrs.type).toBe('button')
    expect(hits[1].attrs.type).toBe('text')
  })

  it('ignores comments, strings, templates, regexes, custom tags, and TS generics/comparisons', () => {
    const src = [
      '// <button>line comment</button>',
      '/* <input type="text" /> <select /> <textarea /> */',
      '/** JSDoc `<input type=file>` and `<button>` mention */',
      'const s1 = "<button>double</button>"',
      "const s2 = '<input />'",
      'const s3 = `<select><textarea /></select>`',
      'const re = /<button[^>]*>/g',
      'type Fake = Array<input>',
      'const fn1 = <T extends Record<string, unknown>>(x: T) => x',
      'const fn2 = <T,>(x: T) => x',
      'export function Safe({ button, input }: { button: number; input: number }) {',
      '  const ok = button < input && input > 0',
      '  return (',
      '    <div>',
      '      {/* <button>jsx comment</button> */}',
      '      <button-group />',
      '      <input-field />',
      '      {ok ? <Button>Clean</Button> : null}',
      '    </div>',
      '  )',
      '}'
    ].join('\n')

    expect(scanRawControls(src)).toEqual([])
  })

  it('handles JSX text with /*, //, apostrophes, and backticks without losing sync', () => {
    const src = [
      'export function Tricky({ prefix }: { prefix: string }) {',
      '  return (',
      '    <div>',
      '      <span>{prefix}/*</span>',
      '      <span>https://example.com // keep scanning</span>',
      "      <p>Don't miss <button type=\"button\">this</button> if you can't</p>",
      '      <code>`literal backticks`</code>',
      '      <textarea rows={2} />',
      '    </div>',
      '  )',
      '}'
    ].join('\n')

    const hits = scanRawControls(src)
    expect(hits.map((h) => ({ tag: h.tag, line: h.line }))).toEqual([
      { tag: 'button', line: 6 },
      { tag: 'textarea', line: 8 }
    ])
  })

  it('detects raw controls nested inside JSX attribute expressions, spreads, generic components, and template expressions', () => {
    const src = [
      'export function Nested({ items }: { items: string[] }) {',
      '  const tpl = `x ${items.length > 0 ? <input type="text" /> : ""}`',
      '  return (',
      '    <>',
      '      <Popover trigger={<button type="button">Open</button>} />',
      '      <List<string> items={items} renderItem={() => <select />} />',
      '      <Wrapper {...({ el: <textarea /> })} />',
      '      {tpl}',
      '    </>',
      '  )',
      '}'
    ].join('\n')

    const hits = scanRawControls(src)
    expect(hits.map((h) => ({ tag: h.tag, line: h.line }))).toEqual([
      { tag: 'input', line: 2 },
      { tag: 'button', line: 5 },
      { tag: 'select', line: 6 },
      { tag: 'textarea', line: 7 }
    ])
  })

  it('normalizes CRLF and UTF-8 BOM and extracts static expression attributes', () => {
    const src =
      '﻿export const A = () => (\r\n  <input type={"file"} className={`sr-only`} />\r\n)\r\n'
    const hits = scanRawControls(src)
    expect(hits).toHaveLength(1)
    expect(hits[0].line).toBe(2)
    expect(hits[0].attrs.type).toBe('file')
    expect(hits[0].attrs.className).toBe('sr-only')
  })
})

describe('NATIVE_CONTROL_ALLOWLIST and validation', () => {
  it('allowlists only genuinely hidden <input type="file"> controls', () => {
    const src = [
      'export function Uploaders({ cls }: { cls: string }) {',
      '  return (',
      '    <div>',
      '      <input type="file" className="hidden" />',
      '      <input type="file" className="sr-only" />',
      '      <input type={"file"} className="pointer-events-none hidden" />',
      '      <input type="file" />',
      '      <input type="file" className="overflow-hidden" />',
      '      <input type="file" className="hidden sm:block" />',
      '      <input type="file" className="sr-only focus:not-sr-only" />',
      '      <input type="file" className={cn("hidden", cls)} />',
      '      <input type="text" className="hidden" />',
      '      <button type="button" className="hidden">No</button>',
      '    </div>',
      '  )',
      '}'
    ].join('\n')

    const { violations, allowlisted } = partitionControls(scanRawControls(src))
    expect(allowlisted.map((a) => ({ line: a.control.line, id: a.rule.id }))).toEqual([
      { line: 4, id: 'hidden-file-input' },
      { line: 5, id: 'hidden-file-input' },
      { line: 6, id: 'hidden-file-input' }
    ])
    expect(violations.map((v) => v.line)).toEqual([7, 8, 9, 10, 11, 12, 13])
  })

  it('hasHiddenUtilityClass rejects visibility overrides and partial matches', () => {
    expect(hasHiddenUtilityClass('hidden')).toBe(true)
    expect(hasHiddenUtilityClass('sr-only')).toBe(true)
    expect(hasHiddenUtilityClass('pointer-events-none hidden')).toBe(true)
    expect(hasHiddenUtilityClass('overflow-hidden')).toBe(false)
    expect(hasHiddenUtilityClass('hidden md:flex')).toBe(false)
    expect(hasHiddenUtilityClass('sr-only focus:not-sr-only')).toBe(false)
    expect(hasHiddenUtilityClass(undefined)).toBe(false)
  })

  it('enforces mandatory non-empty reasons and unique ids on allowlist entries', () => {
    expect(() => validateAllowlist(NATIVE_CONTROL_ALLOWLIST)).not.toThrow()
    expect(() =>
      validateAllowlist([{ id: 'x', tag: 'input', match: () => true, reason: '   ' }])
    ).toThrow(/reason/)
    expect(() =>
      validateAllowlist([{ id: '', tag: 'input', match: () => true, reason: 'ok' }])
    ).toThrow(/id/)
    expect(() =>
      validateAllowlist([{ id: 'bad-tag', tag: 'div', match: () => true, reason: 'ok' }])
    ).toThrow(/invalid tag/)
    expect(() =>
      validateAllowlist([
        { id: 'dup', tag: 'input', match: () => true, reason: 'a' },
        { id: 'dup', tag: 'input', match: () => false, reason: 'b' }
      ])
    ).toThrow(/Duplicate/)
  })
})

describe('scope and exclusions', () => {
  it('checks packages/views and apps/{web,desktop,site} TSX/JSX while excluding packages/ui, tests, stories, and fixtures', () => {
    const checked = [
      'packages/views/thread/thread-page.tsx',
      'packages/views/composer/composer-card.jsx',
      'apps/web/src/App.tsx',
      'apps/desktop/src/renderer/src/platform/desktop-tab-strip.tsx',
      'apps/site/src/components/hero.tsx',
      'apps/site/app/(landing)/page.tsx',
      'apps/site/components/site/theme-toggle.tsx'
    ]
    for (const p of checked) {
      expect(isCheckedPath(p)).toBe(true)
    }

    const unchecked = [
      'packages/ui/components/ui/button.tsx',
      'packages/ui/components/ui/textarea.tsx',
      'packages/core/platform/context.tsx',
      'packages/views/composer/composer-logic.ts',
      'packages/views/thread/turn-view.test.tsx',
      'packages/views/thread/turn-view.spec.tsx',
      'packages/views/thread/turn-view.stories.tsx',
      'packages/views/__tests__/smoke.tsx',
      'packages/views/__fixtures__/thread.tsx',
      'packages/views/fixtures/sample.tsx',
      'packages/views/thread/thread-fixtures.tsx',
      'packages/views/generated/schema.tsx',
      'packages/views/types.generated.tsx',
      'apps/site/.next/types/page.tsx',
      'apps/docs/app/page.tsx',
      'scripts/check-ui-primitives.mjs'
    ]
    for (const p of unchecked) {
      expect(isCheckedPath(p)).toBe(false)
    }
    expect(isExcludedPath('packages/views/a.stories.tsx')).toBe(true)
    expect(isExcludedPath('packages/views/a.test.tsx')).toBe(true)
  })
})

describe('baseline parsing, evaluation, and shrink-only diffing', () => {
  it('round-trips formatted baselines and rejects invalid, zero, duplicate, or out-of-scope entries', () => {
    const map = new Map([
      ['packages/views/z/panel.tsx', 4],
      ['apps/web/src/App.tsx', 1]
    ])
    const parsed = parseBaseline(formatBaseline(map))
    expect(parsed.errors).toEqual([])
    expect([...parsed.entries.entries()]).toEqual([
      ['apps/web/src/App.tsx', 1],
      ['packages/views/z/panel.tsx', 4]
    ])

    const invalid = parseBaseline(
      [
        '# comment',
        'bad line without count',
        'packages/views/clean.tsx 0',
        'packages/views/dup.tsx 2',
        'packages/views/dup.tsx 3',
        'packages/views/foo.test.tsx 1',
        'packages/ui/components/ui/textarea.tsx 1'
      ].join('\n')
    )
    expect(invalid.errors).toHaveLength(5)
  })

  it('classifies new violations, growth, and all stale states (shrunk, clean, missing)', () => {
    const baseline = new Map([
      ['packages/views/a/grew.tsx', 2],
      ['packages/views/b/unchanged.tsx', 3],
      ['packages/views/c/shrunk.tsx', 4],
      ['packages/views/d/clean.tsx', 2],
      ['packages/views/e/deleted.tsx', 1]
    ])
    const findings = new Map([
      ['packages/views/a/grew.tsx', { count: 3, violations: [], allowlisted: [] }],
      ['packages/views/b/unchanged.tsx', { count: 3, violations: [], allowlisted: [] }],
      ['packages/views/c/shrunk.tsx', { count: 2, violations: [], allowlisted: [] }],
      ['packages/views/d/clean.tsx', { count: 0, violations: [], allowlisted: [] }],
      ['packages/views/f/new-offender.tsx', { count: 1, violations: [], allowlisted: [] }],
      ['packages/views/g/clean-new.tsx', { count: 0, violations: [], allowlisted: [] }]
    ])

    const res = evaluateUiPrimitives(findings, baseline)
    expect(res.newViolations).toEqual([
      { path: 'packages/views/f/new-offender.tsx', count: 1, violations: [] }
    ])
    expect(res.grew).toEqual([
      { path: 'packages/views/a/grew.tsx', count: 3, baseline: 2, violations: [] }
    ])
    expect(res.stale).toEqual([
      { path: 'packages/views/c/shrunk.tsx', baseline: 4, count: 2, reason: 'shrunk' },
      { path: 'packages/views/d/clean.tsx', baseline: 2, count: 0, reason: 'clean' },
      {
        path: 'packages/views/e/deleted.tsx',
        baseline: 1,
        count: null,
        reason: 'missing-or-excluded'
      }
    ])
    expect(res.unchanged).toBe(1)
  })

  it('detects baseline growth against a base ref', () => {
    const base = new Map([
      ['packages/views/a.tsx', 4],
      ['packages/views/b.tsx', 2],
      ['packages/views/c.tsx', 1]
    ])
    const shrunkHead = new Map([
      ['packages/views/a.tsx', 4],
      ['packages/views/b.tsx', 1]
    ])
    expect(compareBaselines(shrunkHead, base)).toEqual({ addedEntries: [], raisedEntries: [] })

    const grownHead = new Map([
      ['packages/views/a.tsx', 5],
      ['packages/views/b.tsx', 2],
      ['packages/views/d.tsx', 1]
    ])
    expect(compareBaselines(grownHead, base)).toEqual({
      addedEntries: [{ path: 'packages/views/d.tsx', count: 1 }],
      raisedEntries: [{ path: 'packages/views/a.tsx', baseCount: 4, headCount: 5 }]
    })
  })

  it('computeShrunkBaseline only removes or lowers entries and never adds or raises', () => {
    const baseline = new Map([
      ['packages/views/a/grew.tsx', 2],
      ['packages/views/b/shrunk.tsx', 5],
      ['packages/views/c/clean.tsx', 3],
      ['packages/views/d/deleted.tsx', 1]
    ])
    const findings = new Map([
      ['packages/views/a/grew.tsx', { count: 4 }],
      ['packages/views/b/shrunk.tsx', { count: 2 }],
      ['packages/views/c/clean.tsx', { count: 0 }],
      ['packages/views/e/new.tsx', { count: 3 }]
    ])

    const shrunk = computeShrunkBaseline(findings, baseline)
    expect([...shrunk.nextBaseline.entries()]).toEqual([
      ['packages/views/a/grew.tsx', 2], // kept at baseline, never raised to 4
      ['packages/views/b/shrunk.tsx', 2] // lowered
    ])
    expect(shrunk.nextBaseline.has('packages/views/e/new.tsx')).toBe(false)
    expect(shrunk.removed.map((r) => r.path)).toEqual([
      'packages/views/c/clean.tsx',
      'packages/views/d/deleted.tsx'
    ])
    expect(shrunk.lowered).toEqual([
      { path: 'packages/views/b/shrunk.tsx', baseline: 5, count: 2 }
    ])
    expect(shrunk.diffText).toBe(
      [
        `--- ${BASELINE_PATH}`,
        `+++ ${BASELINE_PATH}`,
        '-packages/views/b/shrunk.tsx 5',
        '+packages/views/b/shrunk.tsx 2',
        '-packages/views/c/clean.tsx 3',
        '-packages/views/d/deleted.tsx 1'
      ].join('\n')
    )
  })
})

describe('CLI integration (init, check, update, and --base ratchet)', () => {
  it('enforces all ratchet rules: new files, grown files, stale entries, allowlist, and --update --write', () => {
    const dir = makeTempDir()
    writeFile(
      dir,
      'packages/views/legacy.tsx',
      'export const Legacy = () => <div><button>A</button><button>B</button><input type="text" /></div>\n'
    )
    writeFile(
      dir,
      'packages/views/uploader.tsx',
      'export const Uploader = () => <div><input type="file" className="hidden" /><Button>Upload</Button></div>\n'
    )
    writeFile(
      dir,
      'packages/views/legacy.test.tsx',
      'export const Test = () => <button>ignored in tests</button>\n'
    )
    writeFile(
      dir,
      'packages/ui/components/ui/textarea.tsx',
      'export const Textarea = () => <textarea />\n'
    )

    // Bootstrap baseline: only packages/views/legacy.tsx (3) appears.
    expect(runInit(dir, makeIo().opts)).toBe(0)
    expect(runInit(dir, makeIo().opts)).toBe(1) // refuses overwrite without --force
    const initial = parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8'))
    expect([...initial.entries.entries()]).toEqual([['packages/views/legacy.tsx', 3]])
    expect(runCheck(dir, makeIo().opts)).toBe(0)

    // (a) A NEW file with raw controls fails check AND --update refuses to add it.
    writeFile(dir, 'packages/views/new-panel.tsx', 'export const P = () => <button>Bad</button>\n')
    const newIo = makeIo()
    expect(runCheck(dir, newIo.opts)).toBe(1)
    expect(newIo.err.join('\n')).toContain('packages/views/new-panel.tsx')
    expect(newIo.err.join('\n')).toContain('Pressable')
    const updNewIo = makeIo()
    expect(runUpdate(dir, { ...updNewIo.opts, write: true })).toBe(1)
    expect(updNewIo.err.join('\n')).toContain('only removes or lowers entries')
    expect(
      parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8')).entries.has(
        'packages/views/new-panel.tsx'
      )
    ).toBe(false)
    fs.unlinkSync(path.join(dir, 'packages/views/new-panel.tsx'))

    // A NEW file with ONLY @ton618/ui primitives + allowlisted hidden file input passes.
    writeFile(
      dir,
      'apps/web/src/new-upload.tsx',
      'export const U = () => <><Button>Pick</Button><Pressable>Row</Pressable><input type="file" className="sr-only" /></>\n'
    )
    expect(runCheck(dir, makeIo().opts)).toBe(0)

    // (b) Growing a grandfathered file fails check.
    writeFile(
      dir,
      'packages/views/legacy.tsx',
      'export const Legacy = () => <div><button>A</button><button>B</button><input /><select /></div>\n'
    )
    const grewIo = makeIo()
    expect(runCheck(dir, grewIo.opts)).toBe(1)
    expect(grewIo.err.join('\n')).toContain('3 -> 4')

    // (d) Dropping count below baseline makes the entry stale -> fails CI until tightened.
    writeFile(
      dir,
      'packages/views/legacy.tsx',
      'export const Legacy = () => <div><Button>A</Button><button>B</button></div>\n'
    )
    const staleIo = makeIo()
    expect(runCheck(dir, staleIo.opts)).toBe(1)
    expect(staleIo.err.join('\n')).toContain('count dropped 3 -> 1')
    expect(staleIo.err.join('\n')).toContain('bun run check:ui-primitives -- --update --write')

    // Dry-run --update prints diff without mutating baseline.
    const dryIo = makeIo()
    expect(runUpdate(dir, { ...dryIo.opts, write: false })).toBe(0)
    expect(dryIo.out.join('\n')).toContain(
      '-packages/views/legacy.tsx 3\n+packages/views/legacy.tsx 1'
    )
    expect(
      parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8')).entries.get(
        'packages/views/legacy.tsx'
      )
    ).toBe(3)

    // --update --write lowers baseline to 1 and check passes.
    expect(runUpdate(dir, { ...makeIo().opts, write: true })).toBe(0)
    expect(
      parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8')).entries.get(
        'packages/views/legacy.tsx'
      )
    ).toBe(1)
    expect(runCheck(dir, makeIo().opts)).toBe(0)

    // Migrating the last raw control makes the entry stale (now 0) -> pruned by --update --write.
    writeFile(dir, 'packages/views/legacy.tsx', 'export const Legacy = () => <Button>Done</Button>\n')
    expect(runCheck(dir, makeIo().opts)).toBe(1)
    expect(runUpdate(dir, { ...makeIo().opts, write: true })).toBe(0)
    expect(parseBaseline(fs.readFileSync(path.join(dir, BASELINE_PATH), 'utf8')).entries.size).toBe(
      0
    )
    expect(runCheck(dir, makeIo().opts)).toBe(0)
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
    writeFile(
      dir,
      'packages/views/legacy.tsx',
      'export const L = () => <><button>1</button><button>2</button></>\n'
    )
    expect(runInit(dir, makeIo().opts)).toBe(0)
    git(['add', '.'])
    git(['commit', '-q', '--no-verify', '-m', 'init'])

    // (c) Raising the baseline count manually must fail --base HEAD.
    writeFile(
      dir,
      'packages/views/legacy.tsx',
      'export const L = () => <><button>1</button><button>2</button><button>3</button></>\n'
    )
    fs.writeFileSync(
      path.join(dir, BASELINE_PATH),
      formatBaseline(new Map([['packages/views/legacy.tsx', 3]]))
    )
    const raisedIo = makeIo()
    expect(runCheck(dir, { ...raisedIo.opts, baseRef: 'HEAD' })).toBe(1)
    expect(raisedIo.err.join('\n')).toContain('raised packages/views/legacy.tsx (2 -> 3)')

    // Adding a brand-new baseline entry manually must fail --base HEAD.
    writeFile(
      dir,
      'packages/views/legacy.tsx',
      'export const L = () => <><button>1</button><button>2</button></>\n'
    )
    writeFile(dir, 'packages/views/added.tsx', 'export const A = () => <input />\n')
    fs.writeFileSync(
      path.join(dir, BASELINE_PATH),
      formatBaseline(
        new Map([
          ['packages/views/legacy.tsx', 2],
          ['packages/views/added.tsx', 1]
        ])
      )
    )
    const addedIo = makeIo()
    expect(runCheck(dir, { ...addedIo.opts, baseRef: 'HEAD' })).toBe(1)
    expect(addedIo.err.join('\n')).toContain('added packages/views/added.tsx (1)')

    // Shrinking the baseline passes --base HEAD.
    fs.unlinkSync(path.join(dir, 'packages/views/added.tsx'))
    writeFile(dir, 'packages/views/legacy.tsx', 'export const L = () => <button>1</button>\n')
    fs.writeFileSync(
      path.join(dir, BASELINE_PATH),
      formatBaseline(new Map([['packages/views/legacy.tsx', 1]]))
    )
    expect(runCheck(dir, { ...makeIo().opts, baseRef: 'HEAD' })).toBe(0)
  })

  it('parses CLI flags and rejects unknown or incomplete options', () => {
    expect(parseCliArgs(['--update', '--write'])).toMatchObject({ mode: 'update', write: true })
    expect(parseCliArgs(['--base', 'origin/main'])).toMatchObject({
      mode: 'check',
      baseRef: 'origin/main'
    })
    expect(parseCliArgs(['--base=HEAD~1'])).toMatchObject({ baseRef: 'HEAD~1' })
    expect(parseCliArgs(['--init', '--force'])).toMatchObject({ mode: 'init', force: true })
    expect(() => parseCliArgs(['--base'])).toThrow()
    expect(() => parseCliArgs(['--base='])).toThrow()
    expect(() => parseCliArgs(['--bogus'])).toThrow()
  })
})
