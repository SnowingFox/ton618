import { describe, expect, test } from 'bun:test';
import type { AuthMe, GitHubAppStatus } from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import { manifestFormHtml } from '../../src/commands/github';
import { plain, ton } from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const app = {
  appId: 123,
  slug: 'ton618-ab12cd',
  name: 'ton618-ab12cd',
  owner: 'SnowingFox',
  ownerType: 'User',
  htmlUrl: 'https://github.com/apps/ton618-ab12cd',
  clientId: 'Iv1.x',
  installUrl: 'https://github.com/apps/ton618-ab12cd/installations/new',
  settingsUrl: 'https://github.com/settings/apps/ton618-ab12cd',
  permissions: { contents: 'write' },
  createdAt: '2026-12-10T00:00:00Z',
};

const configured: GitHubAppStatus = {
  configured: true,
  app,
  installations: [
    { id: 9, account: 'zeta', accountId: 2, accountType: 'Organization', repositorySelection: 'all', repositories: [] },
    { id: 5, account: 'SnowingFox', accountId: 26035718, accountType: 'User', repositorySelection: 'selected', repositories: ['SnowingFox/ton618'] },
  ],
};

const form = {
  postUrl: 'https://github.com/settings/apps/new?state=abc123',
  manifest: '{"name":"ton618-ab12cd","url":"http://localhost:5178","redirect_url":"http://localhost:5178/settings/github-app/callback"}',
  state: 'abc123',
  baseUrl: 'http://localhost:5178',
};

const me = (over: Partial<AuthMe> = {}): AuthMe => ({
  kind: 'local_owner',
  workspaceId: 'default',
  userId: 'local-owner',
  role: 'owner',
  signedIn: false,
  ...over,
});

describe('ton github-app', () => {
  test('create writes a self-submitting manifest form, opens it, and waits for the app', async () => {
    let polls = 0;
    const files: Record<string, string> = {};
    const opened: string[] = [];
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'GET' && path === '/api/github-app') {
          polls++;
          return { body: polls >= 3 ? configured : { configured: false, installations: [] } };
        }
        if (method === 'POST' && path === '/api/github-app/manifest') return { body: form };
        return { status: 404, body: { code: 'not_found', error: 'nope' } };
      },
      {
        writeFile: (p, c) => {
          files[p] = c;
        },
        openUrl: async (u) => {
          opened.push(u);
          return true;
        },
      }
    );
    expect(await runCli(ton('github-app', 'create', '--org', 'acme'), '/repo', runtime)).toBe(0);
    expect(requests.find((r) => r.path === '/api/github-app/manifest')?.body).toEqual({ org: 'acme', baseUrl: 'http://localhost:5178' });
    const file = '/tmp/ton618-github-app-abc123.html';
    expect(opened).toEqual([file]);
    expect(files[file]).toContain('<form id="f" method="post" action="https://github.com/settings/apps/new?state=abc123">');
    expect(files[file]).toContain('name="manifest" value="{&quot;name&quot;:&quot;ton618-ab12cd&quot;');
    const text = plain(output.stdout);
    expect(text).toContain('http://localhost:5178/settings/github-app/callback');
    expect(text).toContain('Created ton618-ab12cd (app 123, owner SnowingFox)');
    expect(text).toContain(app.installUrl);
  });

  test('create refuses when an app exists; times out with a hint', async () => {
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/github-app' ? { body: configured } : { status: 404, body: {} }
    );
    expect(await runCli(ton('github-app', 'create'), '/repo', runtime)).not.toBe(0);
    expect(plain(output.stderr)).toContain('already set up (ton618-ab12cd)');

    let clock = Date.parse('2026-12-10T00:00:00Z');
    const slow = createTestRuntime(
      ({ method, path }) =>
        method === 'POST' && path === '/api/github-app/manifest' ? { body: form } : { body: { configured: false, installations: [] } },
      {
        now: () => new Date(clock),
        sleep: async (ms) => {
          clock += ms;
        },
        writeFile: () => {},
        openUrl: async () => false,
      }
    );
    expect(await runCli(ton('github-app', 'create', '--timeout', '1'), '/repo', slow.runtime)).not.toBe(0);
    expect(plain(slow.output.stdout)).toContain('Open /tmp/ton618-github-app-abc123.html in a browser');
    expect(plain(slow.output.stderr)).toContain('Timed out waiting for the GitHub App');
  });

  test('show renders the app and installations; --json is raw', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ body: configured }));
    expect(await runCli(ton('github-app', 'show', '--refresh'), '/repo', runtime)).toBe(0);
    expect(requests[0]?.query).toBe('?refresh=1');
    const text = plain(output.stdout);
    expect(text).toContain('GitHub App: ton618-ab12cd (ton618-ab12cd, app 123)');
    expect(text).toMatch(/5\s+SnowingFox\s+User\s+1 selected\s+SnowingFox\/ton618/);
    expect(text.indexOf('SnowingFox  ')).toBeLessThan(text.indexOf('zeta'));
    output.stdout = '';
    expect(await runCli(ton('github-app', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(configured);
  });

  test('delete needs --yes in AI mode and prints the GitHub settings URL', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method }) =>
      method === 'DELETE'
        ? { body: { deleted: true, slug: app.slug, settingsUrl: app.settingsUrl, message: `Removed from ton618. Delete the app on GitHub too: ${app.settingsUrl}` } }
        : { body: configured }
    );
    expect(await runCli(ton('github-app', 'delete', '--yes'), '/repo', runtime)).toBe(0);
    expect(requests.some((r) => r.method === 'DELETE' && r.path === '/api/github-app')).toBe(true);
    expect(plain(output.stdout)).toContain(app.settingsUrl);
  });

  test('manifestFormHtml escapes the manifest', () => {
    const html = manifestFormHtml({ ...form, manifest: '{"a":"<b>&"}' });
    expect(html).toContain('value="{&quot;a&quot;:&quot;&lt;b&gt;&amp;&quot;}"');
  });
});

describe('ton auth', () => {
  test('login opens the sign-in URL and waits until the GitHub account is linked', async () => {
    let calls = 0;
    const opened: string[] = [];
    const { runtime, output } = createTestRuntime(
      ({ path }) => {
        if (path === '/api/auth/providers') return { body: { github: true, appSlug: app.slug, localMode: true } };
        if (path === '/api/auth/me') {
          calls++;
          return { body: calls >= 3 ? me({ githubLogin: 'SnowingFox', githubId: 26035718 }) : me() };
        }
        return { status: 404, body: {} };
      },
      {
        openUrl: async (u) => {
          opened.push(u);
          return true;
        },
      }
    );
    expect(await runCli(ton('auth', 'login'), '/repo', runtime)).toBe(0);
    expect(opened).toEqual(['http://localhost:5178/api/auth/github/login?return=%2Fsettings%2Fgithub']);
    expect(plain(output.stdout)).toContain('Signed in as @SnowingFox.');
  });

  test('login --json prints the sign-in URL to stderr while it waits', async () => {
    let tick = 0;
    const { runtime, output } = createTestRuntime(
      ({ path }) => {
        if (path === '/api/auth/providers') return { body: { github: true, appSlug: app.slug, localMode: true } };
        if (path === '/api/auth/me') return { body: me() };
        return { status: 404, body: {} };
      },
      {
        // Advance the clock past the wait deadline so the poll exits after printing the URL.
        now: () => new Date((tick += 60 * 60 * 1000)),
        openUrl: async () => false,
      }
    );

    expect(await runCli(ton('auth', 'login', '--json', '--no-open'), '/repo', runtime)).not.toBe(0);
    expect(output.stderr).toContain('Open this URL to sign in:');
    expect(output.stderr).toContain('/api/auth/github/login');
  });

  test('login without an app explains the setup', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: { github: false, localMode: true } }));
    expect(await runCli(ton('auth', 'login'), '/repo', runtime)).not.toBe(0);
    expect(plain(output.stderr)).toContain('ton github-app create');
  });

  test('status, logout and whoami show the GitHub login', async () => {
    const linked = me({ githubLogin: 'SnowingFox', githubId: 26035718, name: 'Snow' });
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (path === '/api/auth/me') return { body: linked };
      if (path === '/api/auth/whoami') return { body: me() };
      if (method === 'POST' && path === '/api/auth/logout') return { body: { ok: true } };
      return { status: 404, body: {} };
    });
    expect(await runCli(ton('auth', 'status'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('GitHub:    @SnowingFox (id 26035718)');
    output.stdout = '';
    expect(await runCli(ton('whoami'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('GitHub:    @SnowingFox');
    expect(await runCli(ton('auth', 'logout'), '/repo', runtime)).toBe(0);
    expect(requests.some((r) => r.method === 'POST' && r.path === '/api/auth/logout')).toBe(true);
  });
});

describe('ton github installations', () => {
  test('lists the signed-in user installations, falling back to the app view', async () => {
    const mine = createTestRuntime(({ path }) =>
      path === '/api/github/installations' ? { body: configured.installations } : { status: 404, body: {} }
    );
    expect(await runCli(ton('github', 'installations'), '/repo', mine.runtime)).toBe(0);
    expect(plain(mine.output.stdout)).toMatch(/9\s+zeta\s+Organization\s+all repositories/);

    const fallback = createTestRuntime(({ path }) =>
      path === '/api/github/installations'
        ? { status: 409, body: { code: 'github_signin_required', error: 'no GitHub sign-in for this user' } }
        : { body: configured }
    );
    expect(await runCli(ton('github', 'installations', '--json'), '/repo', fallback.runtime)).toBe(0);
    expect(JSON.parse(fallback.output.stdout)).toEqual(configured.installations);
  });
});
