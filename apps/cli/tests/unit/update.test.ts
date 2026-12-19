import { describe, expect, it } from 'bun:test';
import { runCli } from '../../src/cli/app';
import { createTestRuntime } from './helpers';

describe('galaxia update', () => {
  it('prints available update details from GET /api/updates', async () => {
    const { runtime, output, requests } = createTestRuntime((req) => {
      if (req.method === 'GET' && req.path === '/api/updates') {
        return {
          body: {
            currentVersion: '0.1.0',
            latestVersion: '0.2.0',
            available: true,
            releaseUrl: 'https://github.com/SnowingFox/ton618/releases/tag/v0.2.0',
            checkedAt: '2026-12-10T00:00:00Z',
            source: 'github',
          },
        };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    const code = await runCli(['node', 'galaxia', 'update'], '/repo', runtime);
    expect(code).toBe(0);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.method).toBe('GET');
    expect(requests[0]?.path).toBe('/api/updates');
    expect(output.stdout).toContain('v0.2.0');
    expect(output.stdout).toContain('update available');
  });

  it('supports --refresh and --json via POST /api/updates/check', async () => {
    const { runtime, output, requests } = createTestRuntime((req) => {
      if (req.method === 'POST' && req.path === '/api/updates/check') {
        return {
          body: {
            currentVersion: '0.1.0',
            latestVersion: '0.1.0',
            available: false,
            releaseUrl: 'https://github.com/SnowingFox/ton618/releases',
            checkedAt: '2026-12-10T00:00:00Z',
            source: 'github',
          },
        };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    const code = await runCli(
      ['node', 'galaxia', 'update', '--refresh', '--json'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    expect(requests[0]?.method).toBe('POST');
    expect(requests[0]?.path).toBe('/api/updates/check');
    const parsed = JSON.parse(output.stdout) as { available: boolean; latestVersion: string };
    expect(parsed.available).toBe(false);
    expect(parsed.latestVersion).toBe('0.1.0');
  });
});
