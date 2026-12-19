import type { UpdateCheckResponse } from '@galaxia/core/api';
import { isNewerVersion } from '@galaxia/core/platform/version';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { getCliVersion } from '../cli/help-data/root';
import type { GlobalCliOptions, GalaxiaCommandRuntime } from '../runtime';

export type UpdateCommandOptions = GlobalCliOptions & {
  refresh?: boolean;
};

export type UpdateReport = {
  cliVersion: string;
  serverVersion: string;
  latestVersion: string;
  available: boolean;
  cliUpdateAvailable: boolean;
  serverUpdateAvailable: boolean;
  releaseUrl?: string;
  releaseNotes?: string;
  publishedAt?: string;
  checkedAt: string;
  source: string;
  error?: string;
};

export const formatUpdateReport = (
  report: UpdateReport,
  colorize: boolean
): string => {
  const lines: string[] = [];
  const label = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const ok = (s: string) => (colorize ? pc.green(s) : s);
  const warn = (s: string) => (colorize ? pc.yellow(s) : s);
  const err = (s: string) => (colorize ? pc.red(s) : s);

  lines.push(`${label('CLI version:')}     v${report.cliVersion}`);
  lines.push(`${label('Server version:')}  v${report.serverVersion}`);

  if (report.error) {
    lines.push(`${label('Status:')}          ${err(`check failed — ${report.error}`)}`);
    return lines.join('\n');
  }

  lines.push(`${label('Latest release:')}  v${report.latestVersion}`);
  if (report.available) {
    lines.push(
      `${label('Status:')}          ${warn(`update available (v${report.latestVersion})`)}`
    );
  } else {
    lines.push(`${label('Status:')}          ${ok('up to date')}`);
  }
  if (report.releaseUrl) {
    lines.push(`${label('Release URL:')}     ${dim(report.releaseUrl)}`);
  }
  return lines.join('\n');
};

export const runUpdateCommand = async (
  options: UpdateCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);
  const cliVersion = getCliVersion();
  const res: UpdateCheckResponse = options.refresh
    ? await client.checkUpdates()
    : await client.getUpdates();

  const cliUpdateAvailable =
    !res.error && isNewerVersion(res.latestVersion, cliVersion);
  const serverUpdateAvailable = !res.error && Boolean(res.available);
  const report: UpdateReport = {
    cliVersion,
    serverVersion: res.currentVersion || cliVersion,
    latestVersion: res.latestVersion || cliVersion,
    available: cliUpdateAvailable || serverUpdateAvailable,
    cliUpdateAvailable,
    serverUpdateAvailable,
    releaseUrl: res.releaseUrl,
    releaseNotes: res.releaseNotes,
    publishedAt: res.publishedAt,
    checkedAt: res.checkedAt,
    source: res.source,
    ...(res.error ? { error: res.error } : {}),
  };

  if (isJsonMode(options)) {
    writeJson(runtime, report);
    return report.error ? 1 : 0;
  }

  writeLine(runtime, formatUpdateReport(report, shouldColorize(options, runtime)));
  return report.error ? 1 : 0;
};

export const registerUpdateCommand = (
  cli: CAC,
  runtime: GalaxiaCommandRuntime
): void => {
  cli
    .command('update', 'Check for newer Galaxia releases')
    .alias('check-update')
    .option('--refresh', 'Bypass server cache and query GitHub Releases directly')
    .action((options: UpdateCommandOptions) => runUpdateCommand(options, runtime));
};
