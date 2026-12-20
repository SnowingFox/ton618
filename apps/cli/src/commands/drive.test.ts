import { describe, expect, test } from 'bun:test';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { DriveEntry, DriveListResponse, DriveStatResponse } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { createTestRuntime, type MockRouteHandler } from '../../tests/unit/helpers';
import { formatDriveMarkdownLink, isDriveImage } from './drive';

const CAP_ID = '22222222-2222-4222-8222-222222222222';

const SAMPLE_ENTRY: DriveEntry = {
  id: 'drv-1',
  workspaceId: 'ws-1',
  scope: 'captain',
  captainId: CAP_ID,
  path: 'renders/home.png',
  parentPath: 'renders',
  name: 'home.png',
  kind: 'file',
  sha256: 'a'.repeat(64),
  sizeBytes: 2048,
  mimeType: 'image/png',
  version: 2,
  authorKind: 'agent',
  authorId: 'th-1',
  authorName: 'TH-9',
  threadId: 'th-1',
  url: `/api/drive/${CAP_ID}/files/renders/home.png`,
  createdAt: '2026-12-19T10:00:00Z',
  updatedAt: '2026-12-19T10:05:00Z',
};

describe('drive helpers', () => {
  test('isDriveImage & formatDriveMarkdownLink', () => {
    expect(isDriveImage('home.png')).toBe(true);
    expect(isDriveImage('report.md', 'text/markdown')).toBe(false);
    expect(formatDriveMarkdownLink('home.png', '/api/drive/c/files/home.png', 'image/png')).toBe(
      '![home.png](/api/drive/c/files/home.png)',
    );
    expect(formatDriveMarkdownLink('audit.md', '/api/drive/c/files/audit.md', 'text/markdown', 'Audit Report')).toBe(
      '[Audit Report](/api/drive/c/files/audit.md)',
    );
  });
});

describe('ton drive commands', () => {
  test('put, ls, link, get, mv, rm, history, restore round-trip through Ton618ApiClient', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-drive-cli-'));
    try {
      const localFile = join(dir, 'home.png');
      writeFileSync(localFile, Buffer.from('\x89PNG\r\n\x1a\nfake'));

      const handler: MockRouteHandler = (req) => {
        if (req.method === 'POST' && req.path === `/api/drive/${CAP_ID}/upload`) {
          return { status: 201, body: { entry: SAMPLE_ENTRY, unchanged: false } };
        }
        if (req.method === 'GET' && req.path === `/api/drive/${CAP_ID}/entries`) {
          const res: DriveListResponse = {
            captainId: CAP_ID,
            path: req.query.get('path') || '',
            entries: [SAMPLE_ENTRY],
            usedBytes: 2048,
            workspaceUsedBytes: 2048,
            quotaBytes: 10 * 1024 * 1024 * 1024,
            maxFileBytes: 100 * 1024 * 1024,
          };
          return { body: res };
        }
        if (req.method === 'GET' && req.path === `/api/drive/${CAP_ID}/stat`) {
          const res: DriveStatResponse = {
            entry: SAMPLE_ENTRY,
            versions: [
              {
                id: 'drvv-2',
                entryId: 'drv-1',
                workspaceId: 'ws-1',
                captainId: CAP_ID,
                version: 2,
                sha256: 'a'.repeat(64),
                sizeBytes: 2048,
                mimeType: 'image/png',
                authorName: 'TH-9',
                note: 'retina',
                createdAt: '2026-12-19T10:05:00Z',
              },
            ],
          };
          return { body: res };
        }
        if (req.method === 'GET' && req.path === `/api/drive/${CAP_ID}/files/renders/home.png`) {
          return new Response(new Uint8Array([1, 2, 3, 4]), {
            status: 200,
            headers: { 'Content-Type': 'image/png' },
          });
        }
        if (req.method === 'POST' && req.path === `/api/drive/${CAP_ID}/move`) {
          return { body: { ...SAMPLE_ENTRY, path: 'archive/home.png', parentPath: 'archive' } };
        }
        if (req.method === 'GET' && req.path === `/api/drive/${CAP_ID}/versions`) {
          return {
            body: {
              captainId: CAP_ID,
              path: 'renders/home.png',
              versions: [
                {
                  id: 'drvv-2',
                  entryId: 'drv-1',
                  workspaceId: 'ws-1',
                  captainId: CAP_ID,
                  version: 2,
                  sha256: 'a'.repeat(64),
                  sizeBytes: 2048,
                  mimeType: 'image/png',
                  authorName: 'TH-9',
                  note: 'retina',
                  createdAt: '2026-12-19T10:05:00Z',
                },
              ],
            },
          };
        }
        if (req.method === 'POST' && req.path === `/api/drive/${CAP_ID}/restore`) {
          return { body: { ...SAMPLE_ENTRY, version: 3 } };
        }
        if (req.method === 'DELETE' && req.path === `/api/drive/${CAP_ID}/files/archive/home.png`) {
          return { body: { deleted: 1 } };
        }
        return { status: 404, body: { error: `unexpected ${req.method} ${req.path}` } };
      };

      const run = async (argv: string[]) => {
        const harness = createTestRuntime(handler, {
          cwd: dir,
          env: { TON618_CAPTAIN_ID: CAP_ID },
        });
        const code = await runCli(['node', 'ton', ...argv], dir, harness.runtime);
        return { code, out: harness.output.stdout, err: harness.output.stderr, requests: harness.requests };
      };

      const putRes = await run(['drive', 'put', 'home.png', 'renders/', '--ai']);
      expect(putRes.code).toBe(0);
      expect(putRes.out).toContain('Uploaded renders/home.png');
      expect(putRes.out).toContain(`![home.png](/api/drive/${CAP_ID}/files/renders/home.png)`);

      const lsRes = await run(['drive', 'ls', '-r', '--ai']);
      expect(lsRes.code).toBe(0);
      expect(lsRes.out).toContain('renders/home.png');
      expect(lsRes.out).toContain('v2');

      const linkUrl = await run(['drive', 'link', 'renders/home.png', '--ai']);
      expect(linkUrl.code).toBe(0);
      expect(linkUrl.out.trim()).toBe(`/api/drive/${CAP_ID}/files/renders/home.png`);

      const linkMd = await run(['drive', 'link', 'renders/home.png', '--markdown', '--rev', '1', '--ai']);
      expect(linkMd.code).toBe(0);
      expect(linkMd.out.trim()).toBe(`![home.png](/api/drive/${CAP_ID}/files/renders/home.png?v=1)`);

      const outPath = join(dir, 'downloaded.png');
      const getRes = await run(['drive', 'get', 'renders/home.png', '-o', outPath, '--rev', '1', '--ai']);
      expect(getRes.code).toBe(0);
      expect(Array.from(readFileSync(outPath))).toEqual([1, 2, 3, 4]);
      expect(getRes.requests[0]?.query).toContain('v=1');

      const mvRes = await run(['drive', 'mv', 'renders/home.png', 'archive/', '--ai']);
      expect(mvRes.code).toBe(0);
      expect(mvRes.out).toContain('Moved renders/home.png -> archive/home.png');
      expect(mvRes.requests[0]?.body).toEqual({ from: 'renders/home.png', to: 'archive/home.png', overwrite: false });

      const histRes = await run(['drive', 'history', 'renders/home.png', '--ai']);
      expect(histRes.code).toBe(0);
      expect(histRes.out).toContain('retina');

      const restoreRes = await run(['drive', 'restore', 'renders/home.png', '--rev', '1', '--ai']);
      expect(restoreRes.code).toBe(0);
      expect(restoreRes.out).toContain('as v3');

      const rmRes = await run(['drive', 'rm', 'archive/home.png', '-r', '--yes', '--ai']);
      expect(rmRes.code).toBe(0);
      expect(rmRes.out).toContain('Removed archive/home.png (1 item)');
      expect(rmRes.requests[0]?.query).toContain('recursive=1');

      // Binary `-o -` writes raw bytes via stdoutBytes without UTF-8 corruption.
      const binaryChunks: Uint8Array[] = [];
      const binHarness = createTestRuntime(handler, {
        cwd: dir,
        env: { TON618_CAPTAIN_ID: CAP_ID },
        stdoutBytes: (chunk) => binaryChunks.push(chunk),
      });
      const binCode = await runCli(['node', 'ton', 'drive', 'get', 'renders/home.png', '-o', '-', '--ai'], dir, binHarness.runtime);
      expect(binCode).toBe(0);
      expect(Array.from(binaryChunks[0] ?? [])).toEqual([1, 2, 3, 4]);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  test('resolves --captain by captain name via listCaptains', async () => {
    const handler: MockRouteHandler = (req) => {
      if (req.method === 'GET' && req.path === '/api/captains') {
        return {
          body: [
            { id: CAP_ID, threadId: CAP_ID, name: 'Atlas', title: 'Atlas', isCaptain: true },
          ],
        };
      }
      if (req.method === 'GET' && req.path === `/api/drive/${CAP_ID}/entries`) {
        return {
          body: {
            captainId: CAP_ID,
            path: '',
            entries: [SAMPLE_ENTRY],
            usedBytes: 2048,
            workspaceUsedBytes: 2048,
            quotaBytes: 10 * 1024 * 1024 * 1024,
            maxFileBytes: 100 * 1024 * 1024,
          },
        };
      }
      return { status: 404, body: { error: `unexpected ${req.method} ${req.path}` } };
    };
    const harness = createTestRuntime(handler, { env: {} });
    const code = await runCli(['node', 'ton', 'drive', 'ls', '--captain', 'Atlas', '--ai'], '/tmp', harness.runtime);
    expect(code).toBe(0);
    expect(harness.output.stdout).toContain('renders/home.png');
  });

  test('crew defaults to parent captain without --captain (via $TON618_THREAD_ID fallback when $TON618_CAPTAIN_ID is unset)', async () => {
    const CREW_ID = '33333333-3333-4333-8333-333333333333';
    const SIDE_ID = '44444444-4444-4444-8444-444444444444';
    const SOLO_ID = '55555555-5555-4555-8555-555555555555';
    const handler: MockRouteHandler = (req) => {
      if (req.method === 'GET' && req.path === `/api/threads/${CREW_ID}`) {
        return {
          body: {
            thread: { id: CREW_ID, title: 'Crew', captainId: CAP_ID, isCaptain: false },
            turns: [],
            blocks: [],
          },
        };
      }
      if (req.method === 'GET' && req.path === `/api/threads/${SIDE_ID}`) {
        return {
          body: {
            thread: { id: SIDE_ID, title: 'Side', parentThreadId: CREW_ID, isCaptain: false },
            turns: [],
            blocks: [],
          },
        };
      }
      if (req.method === 'GET' && req.path === `/api/threads/${SOLO_ID}`) {
        return {
          body: {
            thread: { id: SOLO_ID, title: 'Solo', isCaptain: false },
            turns: [],
            blocks: [],
          },
        };
      }
      if (req.method === 'GET' && req.path === `/api/drive/${CAP_ID}/entries`) {
        return {
          body: {
            captainId: CAP_ID,
            path: '',
            entries: [SAMPLE_ENTRY],
            usedBytes: 2048,
            workspaceUsedBytes: 2048,
            quotaBytes: 10 * 1024 * 1024 * 1024,
            maxFileBytes: 100 * 1024 * 1024,
          },
        };
      }
      return { status: 404, body: { error: `unexpected ${req.method} ${req.path}` } };
    };

    // Crew with only $TON618_THREAD_ID resolves parent captainId automatically.
    const crewHarness = createTestRuntime(handler, { env: { TON618_THREAD_ID: CREW_ID } });
    const crewCode = await runCli(['node', 'ton', 'drive', 'ls', '--ai'], '/tmp', crewHarness.runtime);
    expect(crewCode).toBe(0);
    expect(crewHarness.output.stdout).toContain('renders/home.png');

    // Side thread of crew follows parentThreadId -> captainId automatically.
    const sideHarness = createTestRuntime(handler, { env: { TON618_THREAD_ID: SIDE_ID } });
    const sideCode = await runCli(['node', 'ton', 'drive', 'ls', '--ai'], '/tmp', sideHarness.runtime);
    expect(sideCode).toBe(0);
    expect(sideHarness.output.stdout).toContain('renders/home.png');

    // Solo thread with no parent captain reports a clear hint.
    const soloHarness = createTestRuntime(handler, { env: { TON618_THREAD_ID: SOLO_ID } });
    const soloCode = await runCli(['node', 'ton', 'drive', 'ls', '--ai'], '/tmp', soloHarness.runtime);
    expect(soloCode).not.toBe(0);
    expect(soloHarness.output.stderr).toContain('has no parent captain');
  });

  test('drive rm -r refuses without --yes in --ai, --json, and non-TTY modes, succeeds with --yes / -y, and prompts in TTY (TON-299)', async () => {
    const deleteHandler: MockRouteHandler = (req) => {
      if (req.method === 'DELETE' && req.path === `/api/drive/${CAP_ID}/files/renders`) {
        return { body: { deleted: 4 } };
      }
      return { status: 404, body: { error: `unexpected ${req.method} ${req.path}` } };
    };

    const refuseCases: Array<{ name: string; argv: string[]; isTTY: boolean }> = [
      { name: '--ai without --yes', argv: ['drive', 'rm', 'renders', '-r', '--ai'], isTTY: true },
      { name: '--json without --yes', argv: ['drive', 'rm', 'renders', '--recursive', '--json'], isTTY: true },
      { name: 'non-TTY without --yes', argv: ['drive', 'rm', 'renders', '-r'], isTTY: false },
      { name: 'delete alias -r in --ai', argv: ['drive', 'delete', 'renders', '-r', '--ai'], isTTY: false },
    ];
    for (const tc of refuseCases) {
      const harness = createTestRuntime(deleteHandler, {
        env: { TON618_CAPTAIN_ID: CAP_ID },
        isTTY: tc.isTTY,
      });
      const code = await runCli(['node', 'ton', ...tc.argv], '/tmp', harness.runtime);
      expect(code).not.toBe(0);
      expect(harness.output.stderr + harness.output.stdout).toContain('--yes');
      expect(harness.requests).toHaveLength(0);
    }

    for (const yesFlag of ['--yes', '-y']) {
      const harness = createTestRuntime(deleteHandler, {
        env: { TON618_CAPTAIN_ID: CAP_ID },
        isTTY: false,
      });
      const code = await runCli(['node', 'ton', 'drive', 'rm', 'renders', '-r', yesFlag, '--ai'], '/tmp', harness.runtime);
      expect(code).toBe(0);
      expect(harness.requests).toHaveLength(1);
      expect(harness.requests[0]?.method).toBe('DELETE');
      expect(harness.requests[0]?.query).toContain('recursive=1');
      expect(harness.output.stdout).toContain('Removed renders (4 items)');
    }

    // Interactive TTY without $TON618_CAPTAIN_ID: cancel refuses without sending DELETE; confirm deletes.
    let prompted = '';
    const cancelHarness = createTestRuntime(deleteHandler, {
      env: {},
      isTTY: true,
      confirm: async (q) => {
        prompted = q;
        return false;
      },
    });
    expect(await runCli(['node', 'ton', 'drive', 'rm', 'renders', '-r', '--bot', CAP_ID], '/tmp', cancelHarness.runtime)).not.toBe(0);
    expect(prompted).toContain('renders');
    expect(cancelHarness.requests).toHaveLength(0);

    const okHarness = createTestRuntime(deleteHandler, {
      env: {},
      isTTY: true,
      confirm: async () => true,
    });
    expect(await runCli(['node', 'ton', 'drive', 'rm', 'renders', '-r', '--bot', CAP_ID], '/tmp', okHarness.runtime)).toBe(0);
    expect(okHarness.requests).toHaveLength(1);
    expect(okHarness.requests[0]?.method).toBe('DELETE');
  });
});
