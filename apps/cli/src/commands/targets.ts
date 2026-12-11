import type {
  DockerAction,
  ExecutionTarget,
  GitStatusAndDiff,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveTargetId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { formatStatus, renderTable, truncate } from '../ui/format';

export type TargetsCommandOptions = GlobalCliOptions & {
  cwd?: string;
  query?: string;
  limit?: number;
  node?: string;
  diff?: boolean;
};

export const formatTargetListText = (
  targets: ExecutionTarget[],
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (targets.length === 0) {
    return `${bold('Targets (0):')}\n  (no targets configured)`;
  }

  const rows = targets.map((t) => {
    const installed = (t.harnesses ?? [])
      .filter((h) => h.installed)
      .map((h) => h.harness)
      .join(',');
    const endpoint =
      t.kind === 'ssh' && t.ssh
        ? `${t.ssh.user ? `${t.ssh.user}@` : ''}${t.ssh.hostAlias || t.ssh.host}`
        : t.kind === 'docker' && t.docker
          ? t.docker.containerName || t.docker.containerId || t.docker.image || '-'
          : t.defaultCwd || '-';
    return [
      t.id,
      t.name + (t.isDefault ? ' *' : ''),
      t.kind,
      formatStatus(t.status, colorize),
      installed || '-',
      truncate(endpoint, 36),
    ];
  });

  return [
    bold(`Targets (${targets.length}):`),
    renderTable(
      ['ID', 'NAME', 'KIND', 'STATUS', 'HARNESSES', 'LOCATION'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatGitStatusText = (
  git: GitStatusAndDiff,
  showDiff: boolean,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (!git.isRepo) {
    return 'Not a git repository.';
  }
  const lines: string[] = [];
  const sync =
    git.ahead || git.behind
      ? ` (ahead ${git.ahead ?? 0}, behind ${git.behind ?? 0})`
      : '';
  lines.push(
    `${bold('Branch:')} ${git.branch || 'HEAD'}${git.upstream ? ` -> ${git.upstream}` : ''}${sync}`
  );
  lines.push(
    `${bold('State:')}  ${git.dirty ? 'dirty' : 'clean'}  files=${git.files.length}  +${git.totalAdditions} -${git.totalDeletions}`
  );

  if (git.files.length > 0) {
    lines.push('');
    const rows = git.files.slice(0, 50).map((f) => [
      f.staged ? 'staged' : 'unstaged',
      f.status,
      f.oldPath ? `${f.oldPath} -> ${f.path}` : f.path,
    ]);
    lines.push(renderTable(['STAGE', 'STATUS', 'PATH'], rows, colorize));
    if (git.files.length > 50) {
      lines.push(`  ... and ${git.files.length - 50} more files`);
    }
  }

  if (showDiff && git.diffs.length > 0) {
    for (const d of git.diffs) {
      lines.push('');
      lines.push(bold(`--- ${d.path} (+${d.additions} -${d.deletions}) ---`));
      if (d.patch) {
        lines.push(d.patch);
      }
    }
  }

  return lines.join('\n');
};

export const runTargetsCommand = async (
  args: string[],
  options: TargetsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const targets = await client.listTargets();
      if (isJsonMode(options)) {
        writeJson(runtime, targets);
        return 0;
      }
      writeLine(runtime, formatTargetListText(targets, colorize));
      return 0;
    }

    case 'probe': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton targets probe <targetId>');
      }
      const targetId = await resolveTargetId(client, rest[0]);
      const probed = await client.probeTarget(targetId);
      if (isJsonMode(options)) {
        writeJson(runtime, probed);
        return 0;
      }
      writeLine(runtime, formatTargetListText([probed], colorize));
      return 0;
    }

    case 'git': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton targets git <targetId> [--cwd <path>] [--diff]');
      }
      const targetId = await resolveTargetId(client, rest[0]);
      const git = await client.getTargetGit(targetId, options.cwd ?? '');
      if (isJsonMode(options)) {
        writeJson(runtime, git);
        return 0;
      }
      writeLine(runtime, formatGitStatusText(git, options.diff === true, colorize));
      return 0;
    }

    case 'files': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton targets files <targetId> [--cwd <path>] [-q <query>]');
      }
      const targetId = await resolveTargetId(client, rest[0]);
      const files = await client.listTargetFiles(
        targetId,
        options.cwd ?? '',
        options.query
      );
      if (isJsonMode(options)) {
        writeJson(runtime, files);
        return 0;
      }
      for (const f of files) {
        writeLine(runtime, f.path);
      }
      return 0;
    }

    case 'dirs': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton targets dirs <targetId> [-q <query>] [--limit <n>]');
      }
      const targetId = await resolveTargetId(client, rest[0]);
      const dirs = await client.listTargetDirs(
        targetId,
        options.query,
        options.limit
      );
      if (isJsonMode(options)) {
        writeJson(runtime, dirs);
        return 0;
      }
      const rows = dirs.map((d) => [
        d.path,
        d.isGitRepo ? d.branch || 'git' : '-',
      ]);
      writeLine(runtime, renderTable(['PATH', 'GIT'], rows, colorize));
      return 0;
    }

    case 'branches': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton targets branches <targetId> [--cwd <path>]');
      }
      const targetId = await resolveTargetId(client, rest[0]);
      const result = await client.listTargetBranches(targetId, options.cwd ?? '');
      if (isJsonMode(options)) {
        writeJson(runtime, result);
        return 0;
      }
      const lines = [
        `Current: ${result.current || '-'}  Default: ${result.defaultBranch || '-'}`,
        ...result.branches.map((b) => `  ${b === result.current ? '*' : ' '} ${b}`),
        ...(result.remoteBranches ?? []).map((b) => `    origin/${b}`),
      ];
      writeLine(runtime, lines.join('\n'));
      return 0;
    }

    case 'discover': {
      const kind = rest[0]?.toLowerCase();
      if (kind === 'ssh') {
        const hosts = await client.discoverSshHosts(options.node);
        if (isJsonMode(options)) {
          writeJson(runtime, hosts);
          return 0;
        }
        const rows = hosts.map((h) => [
          h.alias,
          `${h.user ? `${h.user}@` : ''}${h.hostName}${h.port ? `:${h.port}` : ''}`,
          h.proxyJump || '-',
        ]);
        writeLine(
          runtime,
          hosts.length === 0
            ? 'No SSH hosts discovered.'
            : renderTable(['ALIAS', 'ENDPOINT', 'PROXY_JUMP'], rows, colorize)
        );
        return 0;
      }
      if (kind === 'docker') {
        const containers = await client.discoverDockerContainers(options.node);
        if (isJsonMode(options)) {
          writeJson(runtime, containers);
          return 0;
        }
        const rows = containers.map((c) => [
          c.id.slice(0, 12),
          c.name,
          formatStatus(c.state, colorize),
          truncate(c.image, 36),
          c.workdir || '-',
        ]);
        writeLine(
          runtime,
          containers.length === 0
            ? 'No Docker containers discovered.'
            : renderTable(['ID', 'NAME', 'STATE', 'IMAGE', 'WORKDIR'], rows, colorize)
        );
        return 0;
      }
      throw new SilentError('Usage: ton targets discover <ssh|docker> [--node <id>]');
    }

    case 'docker': {
      const [rawId, action] = rest;
      if (
        !rawId ||
        (action !== 'start' && action !== 'stop' && action !== 'restart')
      ) {
        throw new SilentError(
          'Usage: ton targets docker <targetId> <start|stop|restart>'
        );
      }
      const targetId = await resolveTargetId(client, rawId);
      const updated = await client.dockerAction(targetId, action as DockerAction);
      if (isJsonMode(options)) {
        writeJson(runtime, updated ?? { ok: true, targetId, action });
        return 0;
      }
      writeLine(runtime, `Docker ${action} completed for target ${targetId}.`);
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown targets subcommand "${subcommand}". Usage: ton targets <list|probe|git|files|dirs|branches|discover|docker>`
      );
  }
};

export const registerTargetsCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
) => {
  cli
    .command(
      'targets [...args]',
      'Inspect execution targets, git status, files, and branches'
    )
    .alias('target')
    .alias('tgt')
    .usage('ton targets <list|probe|git|files|dirs|branches|discover|docker> [...args]')
    .option('--cwd <path>', 'Working directory (git, files, branches)')
    .option('-q, --query <text>', 'Search filter (files, dirs)')
    .option('--limit <n>', 'Max directory entries (dirs)')
    .option('--node <id>', 'Host node ID (discover)')
    .option('--diff', 'Include patch diffs (git)')
    .action((args: string[] | undefined, options: TargetsCommandOptions) =>
      runTargetsCommand(args ?? [], options, runtime)
    );
};
