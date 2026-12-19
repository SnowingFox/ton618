import { describe, expect, test } from 'bun:test';
import { GalaxiaApiError } from '@galaxia/core/api';
import {
  formatUnsupportedNodeVersionMessage,
  isSupportedNodeVersion,
  parseNodeVersion,
  runCli as runBootstrapCli,
} from '../../src/cli';
import { buildCli, formatCliError, resolveCliResult, runCli } from '../../src/cli/app';
import { SilentError } from '../../src/errors';
import { createGalaxiaCommandRuntime } from '../../src/runtime';
import { createTestRuntime } from './helpers';

describe('bootstrap Node version check', () => {
  test('parses semver strings', () => {
    expect(parseNodeVersion('20.19.0')).toEqual({ major: 20, minor: 19, patch: 0 });
    expect(parseNodeVersion('v26.11.1')).toEqual({ major: 26, minor: 11, patch: 1 });
    expect(parseNodeVersion('invalid')).toBeUndefined();
  });

  test('enforces Node >= 20.19.0 floor', () => {
    expect(isSupportedNodeVersion('20.19.0')).toBe(true);
    expect(isSupportedNodeVersion('22.14.0')).toBe(true);
    expect(isSupportedNodeVersion('20.18.9')).toBe(false);
    expect(isSupportedNodeVersion('18.20.0')).toBe(false);
  });

  test('returns exit code 1 with clear message on old Node', async () => {
    let errText = '';
    const code = await runBootstrapCli(
      ['node', 'galaxia', 'status'],
      '/repo',
      { stderr: (chunk) => { errText += chunk; } },
      '18.19.1'
    );
    expect(code).toBe(1);
    expect(errText).toContain('galaxia requires Node.js >= 20.19.0');
    expect(errText).toContain('18.19.1');
    expect(formatUnsupportedNodeVersionMessage('18.19.1')).toBe(errText);
  });
});

describe('buildCli & runCli core behavior', () => {
  test('parses global and command options with cac', () => {
    const cli = buildCli(createGalaxiaCommandRuntime('/repo', { env: {} }));
    cli.parse(
      [
        'node',
        'galaxia',
        '--api-url',
        'http://10.0.0.2:8618',
        '--json',
        '--ai',
        'threads',
        'list',
        '--status',
        'running',
        '--limit',
        '15',
      ],
      { run: false }
    );

    expect(cli.matchedCommandName).toBe('threads');
    expect(cli.args).toEqual(['list']);
    expect(cli.options).toMatchObject({
      apiUrl: 'http://10.0.0.2:8618',
      json: true,
      ai: true,
      status: 'running',
      limit: 15,
    });
  });

  test('bare invocation prints root help and exits 0', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    const code = await runCli(['node', 'galaxia'], '/repo', runtime);
    expect(code).toBe(0);
    expect(output.stdout).toContain('Usage:');
    expect(output.stdout).toContain('galaxia <command>');
    expect(output.stderr).toBe('');
  });

  test('--version prints CLI version and exits 0', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    const code = await runCli(['node', 'galaxia', '--version'], '/repo', runtime);
    expect(code).toBe(0);
    expect(output.stdout).toMatch(/^galaxia v\d+\.\d+\.\d+\n$/);
  });

  test('--version is the version in apps/cli/package.json, not the 0.1.0 fallback', async () => {
    // getCliVersion() looks for the package by name; a rename that misses it would ship 0.1.0.
    const pkg = (await import('../../package.json', { with: { type: 'json' } })).default as {
      name: string;
      version: string;
    };
    expect(pkg.name).toBe('@galaxiaio/cli');
    expect(pkg.version).toBe('0.3.0');
    // The command is `galaxia` only (no `ton` alias).
    expect((pkg as { bin?: Record<string, string> }).bin).toEqual({ galaxia: './dist/cli.js' });
    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    expect(await runCli(['node', 'galaxia', '--version'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toBe(`galaxia v${pkg.version}\n`);
  });

  test('unknown command exits 1 with usage hint on stderr', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    const code = await runCli(['node', 'galaxia', 'not-a-command'], '/repo', runtime);
    expect(code).toBe(1);
    expect(output.stderr).toContain('Unknown command: not-a-command');
    expect(output.stderr).toContain('Run galaxia --help for usage.');
  });

  test('formats SilentError, GalaxiaApiError, and connection errors cleanly', () => {
    expect(formatCliError(new SilentError('bad flag'))).toBe('bad flag');
    expect(
      formatCliError(
        new GalaxiaApiError('thread not found', { status: 404, code: 'not_found' })
      )
    ).toBe('API error 404 (not_found): thread not found');
    expect(
      formatCliError(
        new Error('fetch failed: ECONNREFUSED 127.0.0.1:8618'),
        'http://127.0.0.1:8618'
      )
    ).toContain('Cannot reach galaxia-server at http://127.0.0.1:8618');
  });

  test('resolveCliResult coerces sync, promise, and void values', async () => {
    expect(await resolveCliResult(0)).toBe(0);
    expect(await resolveCliResult(2)).toBe(2);
    expect(await resolveCliResult(Promise.resolve(1))).toBe(1);
    expect(await resolveCliResult(undefined)).toBe(0);
  });
});
