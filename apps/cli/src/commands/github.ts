import type {
  AuthMe,
  GitHubAppManifestForm,
  GitHubAppStatus,
  GitHubInstallation,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { optInt, optString } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { SilentError } from '../errors';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import { paint } from '../ui/cloud';
import { renderTable } from '../ui/format';

export type GitHubCommandOptions = GlobalCliOptions & {
  org?: string;
  name?: string;
  baseUrl?: string;
  timeout?: number | string;
  open?: boolean;
  yes?: boolean;
  refresh?: boolean;
};

/** The browser-facing ton618 URL in local development (Vite proxies /api to the server). */
export const DEFAULT_BASE_URL = 'http://localhost:5178';
const POLL_MS = 3000;
const DEFAULT_TIMEOUT_MIN = 15;

const APP_USAGE = 'ton github-app <create|show|delete> [--org <org>] [--name <name>] [--base-url <url>]';
const AUTH_USAGE = 'ton auth <login|logout|status> [--base-url <url>]';

const escapeHtml = (s: string): string =>
  s.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

/**
 * The page that registers the app: GitHub's manifest flow is a browser form POST, so the CLI
 * writes a self-submitting form and opens it.
 */
export const manifestFormHtml = (form: GitHubAppManifestForm): string =>
  [
    '<!doctype html>',
    '<html><head><meta charset="utf-8"><title>Create the ton618 GitHub App</title></head>',
    '<body style="font-family: system-ui, sans-serif; padding: 2rem">',
    `<form id="f" method="post" action="${escapeHtml(form.postUrl)}">`,
    `<input type="hidden" name="manifest" value="${escapeHtml(form.manifest)}">`,
    '<p>Sending you to GitHub to create the ton618 GitHub App…</p>',
    '<button type="submit">Continue to GitHub</button>',
    '</form>',
    '<script>document.getElementById("f").submit()</script>',
    '</body></html>',
    '',
  ].join('\n');

const formatInstallations = (list: GitHubInstallation[], colorize: boolean): string => {
  if (list.length === 0) return paint('Not installed on any account yet.', 'muted', colorize);
  const rows = [...list]
    .sort((a, b) => a.account.toLowerCase().localeCompare(b.account.toLowerCase()) || a.id - b.id)
    .map((i) => [
      String(i.id),
      i.account,
      i.accountType,
      i.suspendedAt ? 'suspended' : i.repositorySelection === 'all' ? 'all repositories' : `${i.repositories.length} selected`,
      i.repositorySelection === 'all' ? '' : i.repositories.slice(0, 4).join(', ') + (i.repositories.length > 4 ? ` +${i.repositories.length - 4}` : ''),
    ]);
  return renderTable(['ID', 'ACCOUNT', 'TYPE', 'ACCESS', 'REPOSITORIES'], rows, colorize);
};

export const formatGitHubAppStatus = (status: GitHubAppStatus, colorize: boolean): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (!status.configured || !status.app) {
    return [
      `${bold('GitHub App:')} ${paint('not set up', 'warn', colorize)}`,
      'Run `ton github-app create` and confirm on GitHub.',
    ].join('\n');
  }
  const a = status.app;
  const lines = [
    `${bold('GitHub App:')} ${a.name} (${a.slug}, app ${a.appId})`,
    `${bold('Owner:')}      ${a.owner}${a.ownerType ? ` (${a.ownerType})` : ''}`,
    `${bold('Page:')}       ${a.htmlUrl}`,
    `${bold('Install:')}    ${a.installUrl}`,
    `${bold('Settings:')}   ${a.settingsUrl}`,
    '',
    bold('Installations:'),
    formatInstallations(status.installations, colorize),
  ];
  if (status.installationsError) lines.push(paint(`GitHub: ${status.installationsError}`, 'bad', colorize));
  return lines.join('\n');
};

const timeoutMs = (raw: unknown): number => (optInt(raw, '--timeout', 1, 120) ?? DEFAULT_TIMEOUT_MIN) * 60_000;

export const runGitHubAppCommand = async (
  args: string[],
  options: GitHubCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand = 'show'] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const json = isJsonMode(options);

  return withApiHints({ feature: 'GitHub App' }, async () => {
    switch (subcommand) {
      case 'show':
      case 'status': {
        const status = await client.getGitHubApp({ refresh: Boolean(options.refresh) });
        if (json) writeJson(runtime, status);
        else writeLine(runtime, formatGitHubAppStatus(status, colorize));
        return 0;
      }

      case 'create': {
        const existing = await client.getGitHubApp();
        if (existing.configured && existing.app) {
          throw new SilentError(
            `A GitHub App is already set up (${existing.app.slug}). Remove it first with \`ton github-app delete\`.`
          );
        }
        const form = await client.createGitHubAppManifest({
          org: optString(options.org),
          name: optString(options.name),
          baseUrl: optString(options.baseUrl) ?? DEFAULT_BASE_URL,
        });
        const file = `/tmp/ton618-github-app-${form.state}.html`;
        runtime.writeFile(file, manifestFormHtml(form));
        const opened = options.open === false ? false : await runtime.openUrl(file);
        if (!json) {
          writeLine(
            runtime,
            [
              opened ? `Opened ${file} in your browser.` : `Open ${file} in a browser on this computer.`,
              `GitHub asks you to name and create the app (${form.postUrl.split('?')[0]}).`,
              `After "Create GitHub App", GitHub returns to ${form.baseUrl}/settings/github-app/callback, which finishes the setup.`,
              'Keep that page open; waiting for the app to be registered…',
            ].join('\n')
          );
        } else {
          runtime.stderr(`Opened ${file}; waiting for callback at ${form.baseUrl}/settings/github-app/callback…\n`);
        }
        const deadline = runtime.now().getTime() + timeoutMs(options.timeout);
        while (runtime.now().getTime() < deadline) {
          await runtime.sleep(POLL_MS);
          const status = await client.getGitHubApp();
          if (status.configured && status.app) {
            if (json) writeJson(runtime, status);
            else
              writeLine(
                runtime,
                [
                  `${paint('Created', 'good', colorize)} ${status.app.name} (app ${status.app.appId}, owner ${status.app.owner}).`,
                  `Install it on the repositories agents may use: ${status.app.installUrl}`,
                  `Then sign in at ${form.baseUrl} with "Continue with GitHub".`,
                ].join('\n')
              );
            return 0;
          }
        }
        throw new SilentError(
          `Timed out waiting for the GitHub App. If you created it, open ${form.baseUrl}/settings/github to check; the registration link is valid for one hour.`
        );
      }

      case 'delete':
      case 'remove': {
        const status = await client.getGitHubApp();
        if (!status.configured || !status.app) throw new SilentError('No GitHub App is set up.');
        await confirmDestructive(
          runtime,
          options,
          `Remove the GitHub App ${status.app.slug} from ton618? Agents fall back to the host's gh login.`,
          `remove GitHub App ${status.app.slug}`
        );
        const res = await client.deleteGitHubApp();
        if (json) writeJson(runtime, res);
        else writeLine(runtime, res.message);
        return 0;
      }

      default:
        throw new SilentError(`Unknown github-app subcommand "${subcommand}". Usage: ${APP_USAGE}`);
    }
  });
};

export const formatAuthMe = (me: AuthMe, colorize: boolean): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const lines = [
    `${bold('Principal:')} ${me.kind}${me.role ? ` (${me.role})` : ''}`,
    `${bold('Workspace:')} ${me.workspaceId}`,
  ];
  if (me.userId) lines.push(`${bold('User:')}      ${me.name ? `${me.name} ` : ''}${paint(me.userId, 'muted', colorize)}`);
  lines.push(`${bold('GitHub:')}    ${me.githubLogin ? `@${me.githubLogin} (id ${me.githubId})` : paint('not signed in', 'muted', colorize)}`);
  if (me.apiKeyId) lines.push(`${bold('API key:')}   ${me.apiKeyId}`);
  return lines.join('\n');
};

export const runAuthCommand = async (
  args: string[],
  options: GitHubCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand = 'status'] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const json = isJsonMode(options);
  const base = (optString(options.baseUrl) ?? DEFAULT_BASE_URL).replace(/\/+$/, '');

  return withApiHints({ feature: 'auth' }, async () => {
    switch (subcommand) {
      case 'status':
      case 'whoami': {
        const me = await client.authMe();
        if (json) writeJson(runtime, me);
        else writeLine(runtime, formatAuthMe(me, colorize));
        return 0;
      }

      case 'login': {
        const providers = await client.getAuthProviders();
        if (!providers.github) {
          // An App without sign-in: TON618_GITHUB_SIGNIN=off (it still serves repositories and PRs).
          throw new SilentError(
            providers.installUrl
              ? 'GitHub sign-in is turned off on this server. Sign in another way, then connect GitHub in Settings → Account → Integrations → GitHub.'
              : 'GitHub sign-in is not set up on this server. Run `ton github-app create` first.',
          );
        }
        const before = await client.authMe().catch(() => undefined);
        const url = `${base}/api/auth/github/login?return=${encodeURIComponent('/settings/github')}`;
        const opened = options.open === false ? false : await runtime.openUrl(url);
        if (json) {
          // stdout stays one JSON document; the link still has to reach a person who may
          // need to open it by hand (--no-open, or no browser), so it goes to stderr (TON-25).
          if (!before?.githubLogin) runtime.stderr(`Open this URL to sign in with GitHub: ${url}\n`);
        } else {
          writeLine(runtime, `${opened ? 'Opened' : 'Open'} ${url} ${opened ? 'in your browser' : 'in a browser'} and continue with GitHub.`);
          if (before?.githubLogin) {
            writeLine(runtime, `Currently linked to @${before.githubLogin}. Complete the flow in your browser to refresh your token or switch accounts.`);
          } else {
            writeLine(runtime, 'Waiting for the sign-in…');
          }
        }
        if (before?.githubLogin) {
          // Already linked: the browser flow refreshes the OAuth token in-place, so don't spin waiting for a login-name change.
          if (json) writeJson(runtime, { opened, url, me: before });
          return 0;
        }
        const deadline = runtime.now().getTime() + timeoutMs(options.timeout);
        while (runtime.now().getTime() < deadline) {
          await runtime.sleep(POLL_MS);
          // The browser holds the session cookie; the server links the GitHub account to the
          // user (the local owner for the first sign-in), which this poll sees.
          const me = await client.authMe().catch(() => undefined);
          if (me?.githubLogin) {
            if (json) writeJson(runtime, me);
            else writeLine(runtime, `${paint('Signed in', 'good', colorize)} as @${me.githubLogin}.`);
            return 0;
          }
        }
        throw new SilentError('Timed out waiting for the GitHub sign-in.');
      }

      case 'logout': {
        const res = await client.logout();
        if (json) writeJson(runtime, res);
        else if (res.revoked === false)
          writeLine(
            runtime,
            `No session to end for this client (it signs in with an API key or the local secret). Manage sessions in Settings > Account (${base}/settings/account).`
          );
        else
          writeLine(
            runtime,
            `Signed out this client. Other sessions: Settings > Account > Sessions (${base}/settings/account).`
          );
        return 0;
      }

      default:
        throw new SilentError(`Unknown auth subcommand "${subcommand}". Usage: ${AUTH_USAGE}`);
    }
  });
};

export const runGitHubCommand = async (
  args: string[],
  options: GitHubCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand = 'installations'] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const json = isJsonMode(options);
  return withApiHints({ feature: 'GitHub' }, async () => {
    switch (subcommand) {
      case 'installations':
      case 'installs': {
        let list: GitHubInstallation[];
        try {
          list = await client.listMyGitHubInstallations();
        } catch (err) {
          // Not signed in with GitHub (e.g. the CLI on the server's computer): the app's view.
          if ((err as { code?: string }).code !== 'github_signin_required') throw err;
          list = (await client.getGitHubApp({ refresh: Boolean(options.refresh) })).installations;
        }
        if (json) writeJson(runtime, list);
        else writeLine(runtime, formatInstallations(list, colorize));
        return 0;
      }
      default:
        throw new SilentError(`Unknown github subcommand "${subcommand}". Usage: ton github installations [--refresh]`);
    }
  });
};

export const registerGitHubCommands = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('github-app [...args]', 'The ton618 GitHub App: create (manifest flow), show, delete')
    .usage(APP_USAGE)
    .option('--org <org>', 'Create the app under an organization (create)')
    .option('--name <name>', 'App name (create; default ton618-<random>)')
    .option('--base-url <url>', `Browser URL of ton618 (create; default ${DEFAULT_BASE_URL})`)
    .option('--timeout <minutes>', `Wait this long for the registration (create; default ${DEFAULT_TIMEOUT_MIN})`)
    .option('--no-open', 'Print the page instead of opening a browser (create)')
    .option('--refresh', 'Re-list installations from GitHub (show)')
    .option('-y, --yes', 'Skip the delete prompt (required with --ai)')
    .action((args: string[] | undefined, options: GitHubCommandOptions) =>
      runGitHubAppCommand((args ?? []).map(String), options, runtime)
    );

  cli
    .command('auth [...args]', 'Sign in with GitHub: login, logout, status')
    .usage(AUTH_USAGE)
    .option('--base-url <url>', `Browser URL of ton618 (default ${DEFAULT_BASE_URL})`)
    .option('--timeout <minutes>', `Wait this long for the sign-in (default ${DEFAULT_TIMEOUT_MIN})`)
    .option('--no-open', 'Print the URL instead of opening a browser')
    .action((args: string[] | undefined, options: GitHubCommandOptions) =>
      runAuthCommand((args ?? []).map(String), options, runtime)
    );

  cli
    .command('github [...args]', 'GitHub: installations of the ton618 app you can see')
    .usage('ton github installations [--refresh]')
    .option('--refresh', 'Re-list installations from GitHub')
    .action((args: string[] | undefined, options: GitHubCommandOptions) =>
      runGitHubCommand((args ?? []).map(String), options, runtime)
    );
};
