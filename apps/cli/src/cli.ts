import type { GalaxiaCommandRuntimeOverrides } from './runtime';

/**
 * Minimum Node.js runtime supported by the CLI dependency graph.
 * `cac@7` requires Node.js >= 20.19.0 (also works on Bun).
 */
export const MIN_NODE_VERSION = '20.19.0';

type NodeVersion = {
  major: number;
  minor: number;
  patch: number;
};

/**
 * CLI bootstrap entrypoint. Validates the Node.js runtime floor before lazily
 * loading the command application so unsupported runtimes receive a clear error.
 */
export const runCli = async (
  argv = process.argv,
  cwd = process.cwd(),
  runtime: GalaxiaCommandRuntimeOverrides = {},
  nodeVersion = process.versions.node
): Promise<number> => {
  if (!isSupportedNodeVersion(nodeVersion)) {
    const writeErr =
      runtime.stderr ?? ((msg: string) => process.stderr.write(msg));
    writeErr(formatUnsupportedNodeVersionMessage(nodeVersion));
    return 1;
  }

  const { runCli: runAppCli } = await import('./cli/app');
  return runAppCli(argv, cwd, runtime);
};

/** Parse a Node.js semver string such as `20.19.0` or `v22.14.0`. */
export const parseNodeVersion = (version: string): NodeVersion | undefined => {
  const match = /^v?(\d+)\.(\d+)\.(\d+)/.exec(version);
  if (!match) return undefined;
  return {
    major: Number(match[1]),
    minor: Number(match[2]),
    patch: Number(match[3]),
  };
};

/** Return whether a Node.js version satisfies {@link MIN_NODE_VERSION}. */
export const isSupportedNodeVersion = (version: string): boolean => {
  const current = parseNodeVersion(version);
  const minimum = parseNodeVersion(MIN_NODE_VERSION);
  if (!current || !minimum) return false;

  if (current.major !== minimum.major) {
    return current.major > minimum.major;
  }
  if (current.minor !== minimum.minor) {
    return current.minor > minimum.minor;
  }
  return current.patch >= minimum.patch;
};

/** Format an actionable message when running under an older Node.js version. */
export const formatUnsupportedNodeVersionMessage = (version: string): string =>
  [
    `galaxia requires Node.js >= ${MIN_NODE_VERSION}.`,
    `Current Node.js version: ${version}.`,
    'Please upgrade Node.js (or run with Bun) and try again.',
    '',
  ].join('\n');
