import { describe, expect, test } from 'bun:test';
import { buildCli, runCli } from '../../src/cli/app';
import { renderHelp, renderTree } from '../../src/cli/help';
import { createGalaxiaCommandRuntime } from '../../src/runtime';
import { BANNER_LINES, renderLogo } from '../../src/ui/banner';
import { padVisible, stripAnsi, truncate, visibleLength } from '../../src/ui/format';
import { createTestRuntime } from './helpers';

describe('help & banner rendering', () => {
  test('renders 6-line Galaxia ASCII banner', () => {
    expect(BANNER_LINES).toHaveLength(6);
    const logo = renderLogo();
    expect(stripAnsi(logo).split('\n')).toHaveLength(6);
  });

  test('--help prints once without duplication', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    const code = await runCli(['node', 'galaxia', '--help'], '/repo', runtime);
    expect(code).toBe(0);
    const plain = stripAnsi(output.stdout);
    expect(plain.match(/Usage:/g)?.length).toBe(1);
    expect(plain).toContain('fleet');
    expect(plain).toContain('threads list');
    expect(plain).toContain('issues list');
    expect(plain).toContain('prs restack');
    expect(plain).toContain('bots crew');
    expect(plain).toContain('bot memory');
    expect(plain).toContain('bot crew-rules');
    expect(plain).toContain('galaxia help issues');
    expect(plain).toContain('galaxia help prs');
    expect(plain).toContain('Control plane CLI for Galaxia fleets, bots, and sessions.');
  });

  test('renders command tree with --tree and `help --tree`', async () => {
    const cli = buildCli(createGalaxiaCommandRuntime('/repo', { env: {} }));
    const tree = stripAnsi(renderTree(cli));
    expect(tree).toContain('├── status');
    expect(tree).toContain('├── threads show');
    expect(tree).toContain('└── mcp');

    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    const code = await runCli(['node', 'galaxia', 'help', '--tree'], '/repo', runtime);
    expect(code).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('├── fleet');
  });

  test('renders detailed command group help via `galaxia help <group>` and `-h`', async () => {
    const cli = buildCli(createGalaxiaCommandRuntime('/repo', { env: {} }));
    const threadsHelp = stripAnsi(renderHelp(cli, 'threads'));
    expect(threadsHelp).toContain('galaxia threads');
    expect(threadsHelp).toContain('threads approve');
    expect(threadsHelp).toContain('threads watch');
    expect(threadsHelp).toContain('Aliases: "thread", "th"');

    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    // `captains` stays an alias of `bots`.
    const code = await runCli(['node', 'galaxia', 'captains', '-h'], '/repo', runtime);
    expect(code).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('galaxia bots');
    expect(stripAnsi(output.stdout)).toContain('bots recruit');
    expect(stripAnsi(output.stdout)).toContain('Aliases: "captains", "captain", "cap"');
    expect(stripAnsi(renderHelp(cli, 'bot'))).toContain('bot soul [--set-file <path>]');
    expect(stripAnsi(renderHelp(cli, 'bot'))).toContain('bot crew-rules [--set-file <path>]');
    expect(stripAnsi(renderHelp(cli, 'bot'))).toContain('bot notes [--set-file <path>]');
    expect(stripAnsi(renderHelp(cli, 'bot'))).toContain('bot files');

    const issuesHelp = stripAnsi(renderHelp(cli, 'iss'));
    expect(issuesHelp).toContain('galaxia issues');
    expect(issuesHelp).toContain('issues import-github');
    expect(issuesHelp).toContain('Aliases: "issue", "iss"');

    const prsHelp = stripAnsi(renderHelp(cli, 'pr'));
    expect(prsHelp).toContain('galaxia prs');
    expect(prsHelp).toContain('prs restack');
    expect(prsHelp).toContain('--stack-on <prNumber|branch>');
    expect(prsHelp).toContain('Alias: "pr"');
  });

  test('handles CJK display widths in visibleLength, padVisible, and truncate', () => {
    expect(visibleLength('abc')).toBe(3);
    expect(visibleLength('中文')).toBe(4);
    expect(visibleLength('a中b')).toBe(4);
    expect(visibleLength(padVisible('中文', 6))).toBe(6);
    expect(visibleLength(truncate('顺便给我们做一个更新检测测试', 10))).toBeLessThanOrEqual(10);
    expect(truncate('顺便给我们做一个更新检测测试', 10).endsWith('…')).toBe(true);
  });
});
