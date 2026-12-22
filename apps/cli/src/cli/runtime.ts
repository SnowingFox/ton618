import { turnEndedText } from '../turn-ended';
import type { CAC } from 'cac';
import { Ton618ApiError } from '@ton618/core/api';
import { SilentError, formatError } from '../errors';
import { keepStringFlagValues } from './args';
import { missingCredentialHint, type GlobalCliOptions, type TonCommandRuntime } from '../runtime';
import { renderHelp, renderTree } from './help';
import { getCliVersion } from './help-data/root';

/**
 * Parse and execute a configured cac instance with one unified error policy.
 * - Bare `ton` renders root help (exit 0).
 * - `--help` / `-h` / `--tree` / `--version` writes directly to `runtime.stdout`
 *   so tests and non-TTY callers capture output cleanly without double-printing.
 * - `SilentError` prints the message plus a focused command usage hint.
 * - Unexpected / API / connection errors print formatted diagnostics with the
 *   resolved server URL.
 */
export const runParsedCli = async (
  cli: CAC,
  argv: string[],
  runtime: TonCommandRuntime
): Promise<number> => {
  try {
    if (isBareInvocation(argv)) {
      runtime.stdout(renderHelp(cli));
      return 0;
    }

    cli.parse(argv, { run: false });
    keepStringFlagValues(
      argv.slice(2),
      [...cli.globalCommand.options, ...(cli.matchedCommand?.options ?? [])],
      cli.options
    );
    const opts = cli.options as GlobalCliOptions & {
      help?: boolean;
      version?: boolean;
    };

    if (opts.version === true && cli.matchedCommandName === undefined) {
      runtime.stdout(`ton v${getCliVersion()}\n`);
      return 0;
    }

    if (opts.tree === true && cli.matchedCommandName !== 'help') {
      runtime.stdout(renderTree(cli));
      return 0;
    }

    if (opts.help === true || hasHelpFlag(argv)) {
      runtime.stdout(renderHelp(cli, cli.matchedCommandName ?? undefined));
      return 0;
    }

    if (cli.matchedCommandName === undefined && argv.slice(2).length > 0) {
      runtime.stderr(`Unknown command: ${argv.slice(2).join(' ')}\n`);
      runtime.stderr('Run ton --help for usage.\n');
      return 1;
    }

    return await resolveCliResult(cli.runMatchedCommand());
  } catch (error) {
    const opts = cli.options as GlobalCliOptions;
    const apiUrl = runtime.resolveApiUrl(opts);
    const ended = turnEndedText(error, () => runtime.resolveToken?.(opts), apiUrl);
    if (ended) {
      runtime.stderr(`${ended}\n`); // once, and no usage hint: nothing was wrong with the command
      return 1;
    }
    runtime.stderr(`${formatCliError(error, apiUrl)}\n`);
    const unauthorized =
      error instanceof Ton618ApiError ||
      (error instanceof Error && error.cause instanceof Ton618ApiError)
        ? ((error instanceof Ton618ApiError ? error : (error.cause as Ton618ApiError)).status === 401)
        : false;
    if (unauthorized && runtime.hasCredential) {
      // Say which server needs a login instead of a bare 401 (TON-140).
      const hint = missingCredentialHint(apiUrl, runtime.readConfig(), runtime.hasCredential(opts));
      if (hint) runtime.stderr(`${hint}\n`);
    }
    if (error instanceof SilentError) {
      runtime.stderr(`${formatDetailedUsageHint(cli)}\n`);
    } else {
      runtime.stderr('Run ton --help for usage.\n');
    }
    return 1;
  }
};

/** Coerce a command's return value into a numeric exit code (default 0). */
export const resolveCliResult = async (result: unknown): Promise<number> => {
  if (isPromiseLike(result)) {
    const resolved = await result;
    return typeof resolved === 'number' ? resolved : 0;
  }
  if (typeof result === 'number') {
    return result;
  }
  return 0;
};

export const formatCliError = (error: unknown, apiUrl?: string): string =>
  formatError(error, apiUrl);

const isBareInvocation = (argv: string[]): boolean =>
  argv.slice(2).length === 0;

const hasHelpFlag = (argv: string[]): boolean =>
  argv.slice(2).includes('--help') || argv.slice(2).includes('-h');

const formatDetailedUsageHint = (cli: CAC): string => {
  if (cli.matchedCommandName) {
    return `Run ton ${cli.matchedCommandName} -h for detailed usage.`;
  }
  return 'Run ton -h for detailed usage.';
};

const isPromiseLike = (value: unknown): value is Promise<unknown> =>
  typeof value === 'object' &&
  value !== null &&
  'then' in value &&
  typeof (value as { then?: unknown }).then === 'function';
