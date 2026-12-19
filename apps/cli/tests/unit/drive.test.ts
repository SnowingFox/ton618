import { describe, expect, test } from 'bun:test';
import {
  buildDriveFilePath,
  validateDriveCaptainId,
  validateDrivePathSegments,
} from '@ton618/core/protocol';
import { Ton618ApiClient } from '@ton618/core/api';
import { runDriveCommand } from '../../src/commands/drive';
import { SilentError } from '../../src/errors';
import { createTestRuntime } from './helpers';

describe('Drive path & captainId validation (Finding #17)', () => {
  test('buildDriveFilePath builds canonical encoded URLs with optional version/sha/download', () => {
    expect(buildDriveFilePath('cap-1', 'renders/shot 01.png')).toBe(
      '/api/drive/cap-1/files/renders/shot%2001.png',
    );
    expect(
      buildDriveFilePath('cap-1', '/reports/audit.md', {
        version: 2,
        sha: 'ABCDEF',
        download: true,
      }),
    ).toBe('/api/drive/cap-1/files/reports/audit.md?v=2&sha=abcdef&download=1');
  });

  test('buildDriveFilePath and validateDrivePathSegments reject dot segments, backslashes, NUL, and empty segments', () => {
    const badPaths = [
      '',
      '/',
      '   ',
      '.',
      '..',
      '../../../threads/foo',
      'renders/../../threads/foo',
      'renders/./shot.png',
      'renders//shot.png',
      'renders\\shot.png',
      'renders/..\\..\\threads\\foo',
      'renders/bad\0name.png',
      'renders/bad\nname.png',
    ];
    for (const bad of badPaths) {
      expect(() => validateDrivePathSegments(bad)).toThrow();
      expect(() => buildDriveFilePath('cap-1', bad)).toThrow();
    }
  });

  test('validateDriveCaptainId rejects traversal, slashes, backslashes, and delimiters', () => {
    const badCaptainIds = [
      '',
      '   ',
      '.',
      '..',
      '../threads',
      'cap/1',
      'cap\\1',
      'cap?x=1',
      'cap#frag',
      'cap\0id',
    ];
    for (const bad of badCaptainIds) {
      expect(() => validateDriveCaptainId(bad)).toThrow();
      expect(() => buildDriveFilePath(bad, 'reports/audit.md')).toThrow();
    }
  });

  test('Ton618ApiClient Drive methods reject traversal paths and bad captainIds BEFORE sending HTTP requests', async () => {
    const calls: string[] = [];
    const client = new Ton618ApiClient({
      baseUrl: 'http://127.0.0.1:8618',
      fetch: (async (input: string | URL | Request) => {
        calls.push(String(input));
        return new Response(JSON.stringify({}), { status: 200 });
      }) as typeof globalThis.fetch,
    });

    expect(() =>
      client.deleteDriveEntry({ captainId: 'cap-1', path: '../../../threads/foo' }),
    ).toThrow();
    expect(() =>
      client.deleteDriveEntry({ captainId: '../other', path: 'ok.txt' }),
    ).toThrow();
    await expect(
      client.fetchDriveFileBytes('cap-1', '../../../threads/foo'),
    ).rejects.toThrow();
    expect(() => client.statDriveEntry('cap-1', 'a/../b.txt')).toThrow();
    expect(() => client.listDriveVersions('cap/bad', 'a.txt')).toThrow();
    expect(() => client.createDriveFolder('cap-1', 'a\\b')).toThrow();
    expect(() =>
      client.moveDriveEntry({ captainId: 'cap-1', from: '../a', to: 'b' }),
    ).toThrow();
    expect(() =>
      client.restoreDriveVersion({ captainId: 'cap-1', path: './a', version: 1 }),
    ).toThrow();
    expect(() => client.getDriveSummary('..')).toThrow();
    expect(calls).toHaveLength(0);
  });

  test('CLI `ton drive rm ../../../threads/foo` refuses locally without sending DELETE', async () => {
    const { runtime, requests } = createTestRuntime(() => ({
      status: 200,
      body: { deleted: 1 },
    }));

    await expect(
      runDriveCommand(
        ['rm', '../../../threads/foo'],
        { bot: 'cap-1' },
        runtime,
      ),
    ).rejects.toBeInstanceOf(SilentError);
    expect(requests).toHaveLength(0);
  });

  test('CLI `ton drive rm` sends DELETE to canonical Drive file URL for valid paths', async () => {
    const capUUID = '11111111-1111-4111-8111-111111111111';
    const { runtime, requests, output } = createTestRuntime((req) => {
      if (req.method === 'DELETE' && req.path === `/api/drive/${capUUID}/files/reports/old%20file.md`) {
        return { status: 200, body: { deleted: 1 } };
      }
      return { status: 404, body: { error: 'unexpected route' } };
    });

    const code = await runDriveCommand(
      ['rm', 'reports/old file.md'],
      { bot: capUUID },
      runtime,
    );
    expect(code).toBe(0);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.method).toBe('DELETE');
    expect(requests[0]?.path).toBe(`/api/drive/${capUUID}/files/reports/old%20file.md`);
    expect(output.stdout).toContain('Removed reports/old file.md (1 item)');
  });
});
