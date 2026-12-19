import { describe, expect, test } from 'bun:test';
import type { PairedDevice } from '@galaxia/core/protocol';
import { createTestRuntime } from '../../tests/unit/helpers';
import { runCli } from '../cli/app';
import {
  INSTALL_COMMAND,
  deviceStatusWord,
  formatDeviceListText,
  formatInstallAndPairCommand,
  formatPairCommand,
  formatSetupKeyText,
} from './devices';

const stripAnsi = (s: string) => s.replace(/\x1b\[[0-9;]*m/g, '');

describe('galaxia devices setup-key', () => {
  test('prints the install line and a single-use pair command', () => {
    const command = formatPairCommand('https://ton618.ai-skills.sh/', ' ton_dk_abc ');
    expect(command).toBe('galaxia-daemon pair --server https://ton618.ai-skills.sh --key ton_dk_abc');
    // Pool hosts are retired with the docker machines (TON-207): no --pool in the command.
    expect(command).not.toContain('--pool');
    const text = formatSetupKeyText(
      command,
      '2026-12-15T10:15:00Z',
      false,
      new Date('2026-12-15T10:00:00Z')
    );
    expect(text).toContain(INSTALL_COMMAND);
    expect(text).toContain(command);
    expect(text).toContain('Single use');
  });

  test('one line installs from the key\'s own server and pairs', () => {
    expect(formatInstallAndPairCommand('https://int.example/', 'ton_dk_abc')).toBe(
      'curl -fsSL https://int.example/install.sh | sh -s -- --server https://int.example --key ton_dk_abc'
    );
    const text = formatSetupKeyText('pair', '2026-12-15T10:15:00Z', false, new Date('2026-12-15T10:00:00Z'), 'curl -fsSL https://int.example/install.sh | sh', 'ONE');
    expect(text).toContain('  ONE\nOr in two steps:\n  curl -fsSL https://int.example/install.sh | sh');
  });
});

const KEY = '-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQ\n-----END OPENSSH PRIVATE KEY-----\n';
const HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHostKey';
const HOST_FP = 'ED25519 SHA256:abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG';

const sshDevice = (over: Partial<PairedDevice> = {}): PairedDevice => ({
  nodeId: 'ssh-1111',
  name: 'gpu-box',
  hostname: 'gpu.example.com',
  os: '',
  arch: '',
  kind: 'ssh',
  access: 'personal',
  online: true,
  createdAt: '2026-12-16T08:00:00Z',
  lastSeenAt: '2026-12-16T09:59:00Z',
  runsAs: 'ssh',
  ssh: { host: 'gpu.example.com', port: 2222, user: 'dev', hostKeyFingerprint: HOST_FP, keyFingerprint: 'ED25519 SHA256:key' },
  ...over,
});

describe('galaxia devices: SSH hosts (TON-160)', () => {
  test('list shows SSH hosts with the Devices page status words', () => {
    const now = new Date('2026-12-16T10:00:00Z');
    const text = formatDeviceListText(
      [
        sshDevice(),
        sshDevice({ nodeId: 'ssh-2222', name: 'cn-devbox', online: false, ssh: { host: 'cn-devbox', needsKey: true } }),
        sshDevice({ nodeId: 'ssh-3333', name: 'moved', online: false, ssh: { host: 'h', user: 'u', error: 'Host key changed' } }),
      ],
      false,
      now
    );
    expect(text).toContain('Online');
    expect(text).toContain('Needs a key');
    expect(text).toContain('Host key changed');
    expect(text).toContain('dev@gpu.example.com:2222');
    expect(text).toContain('SSH');
    expect(deviceStatusWord(sshDevice({ online: false, ssh: { host: 'h' } }))).toBe('Offline');
  });

  test('add-ssh reads only the key file, tests, confirms the host key and adds', async () => {
    const reads: string[] = [];
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/devices/ssh/test') {
          return { body: { ok: true, hostKey: HOST_KEY, hostKeyFingerprint: HOST_FP, keyFingerprint: 'ED25519 SHA256:key' } };
        }
        if (method === 'POST' && path === '/api/devices/ssh') {
          return { status: 201, body: { device: sshDevice(), target: { id: '1111' } } };
        }
        return { status: 404, body: { message: 'not found' } };
      },
      {
        readFile: (p) => {
          reads.push(p);
          return KEY;
        },
        isTTY: true,
        confirm: async () => true,
      }
    );
    const code = await runCli(
      ['node', 'galaxia', 'devices', 'add-ssh', '--host', 'gpu.example.com', '--port', '2222', '--user', 'dev', '--key', '~/.ssh/gpu_ed25519', '--name', 'gpu-box'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    expect(reads).toEqual(['~/.ssh/gpu_ed25519']);
    const test = requests.find((r) => r.path === '/api/devices/ssh/test');
    expect(test?.body).toMatchObject({ host: 'gpu.example.com', port: 2222, user: 'dev', privateKey: KEY, access: 'personal' });
    const add = requests.find((r) => r.method === 'POST' && r.path === '/api/devices/ssh');
    expect(add?.body).toMatchObject({ hostKey: HOST_KEY, privateKey: KEY, name: 'gpu-box' });
    const out = stripAnsi(output.stdout);
    expect(out).toContain(HOST_FP);
    expect(out).toContain('gpu-box');
  });

  test('add-ssh refuses without --yes when it cannot ask, and never stores', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ path }) =>
        path === '/api/devices/ssh/test'
          ? { body: { ok: true, hostKey: HOST_KEY, hostKeyFingerprint: HOST_FP } }
          : { status: 500, body: { message: 'should not be called' } },
      { readFile: () => KEY }
    );
    const code = await runCli(
      ['node', 'galaxia', 'devices', 'add-ssh', '--host', 'h.example.com', '--user', 'dev', '--key', 'k', '--ai'],
      '/repo',
      runtime
    );
    expect(code).not.toBe(0);
    expect(output.stderr).toContain('--yes');
    expect(requests.some((r) => r.method === 'POST' && r.path === '/api/devices/ssh')).toBe(false);
  });

  test('add-ssh reports a failed test and stores nothing', async () => {
    const { runtime, output, requests } = createTestRuntime(
      () => ({ body: { ok: false, error: 'Key not accepted' } }),
      { readFile: () => KEY }
    );
    const code = await runCli(
      ['node', 'galaxia', 'devices', 'add-ssh', '--host', 'h.example.com', '--user', 'dev', '--key', 'k', '--yes'],
      '/repo',
      runtime
    );
    expect(code).not.toBe(0);
    expect(output.stderr).toContain('Key not accepted');
    expect(requests.map((r) => r.path)).toEqual(['/api/devices/ssh/test']);
  });

  test('add-ssh rejects a file that is not a private key before calling the server', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ body: {} }), {
      readFile: () => 'ssh-ed25519 AAAA me@laptop',
    });
    const code = await runCli(
      ['node', 'galaxia', 'devices', 'add-ssh', '--host', 'h', '--user', 'u', '--key', 'id.pub', '--yes'],
      '/repo',
      runtime
    );
    expect(code).not.toBe(0);
    expect(output.stderr).toContain('not a private key');
    expect(requests.length).toBe(0);
  });

  test('ssh-key confirms the host key the server shows, then saves', async () => {
    let calls = 0;
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'GET' && path === '/api/devices') {
          return { body: [sshDevice({ nodeId: 'ssh-2222', name: 'cn-devbox', online: false, ssh: { host: 'cn', needsKey: true } })] };
        }
        if (method === 'PUT' && path === '/api/devices/ssh-2222/ssh-key') {
          calls++;
          if (!(body as { hostKey?: string }).hostKey) {
            return { status: 422, body: { ok: false, error: 'Confirm the host key', hostKey: HOST_KEY, hostKeyFingerprint: HOST_FP } };
          }
          return { body: { device: sshDevice({ nodeId: 'ssh-2222', name: 'cn-devbox' }), target: { id: '2222' } } };
        }
        return { status: 404, body: { message: 'not found' } };
      },
      { readFile: () => KEY }
    );
    const code = await runCli(['node', 'galaxia', 'devices', 'ssh-key', 'cn-devbox', '--key', 'k', '--yes'], '/repo', runtime);
    expect(code).toBe(0);
    expect(calls).toBe(2);
    expect(requests.at(-1)?.body).toMatchObject({ privateKey: KEY, hostKey: HOST_KEY });
    expect(stripAnsi(output.stdout)).toContain(HOST_FP);
  });
});
