import * as p from '@clack/prompts';
import type { HarnessId, Project } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { canPrompt, isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveProjectId,
  resolveTargetId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { renderTable, shortId, truncate } from '../ui/format';

export type ProjectsCommandOptions = GlobalCliOptions & {
  name?: string;
  target?: string;
  cwd?: string;
  repoUrl?: string;
  clone?: boolean;
  branch?: string;
  harness?: HarnessId;
  model?: string;
  route?: string;
  description?: string;
  yes?: boolean;
};

export const formatProjectListText = (
  projects: Project[],
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (projects.length === 0) {
    return `${bold('Projects (0):')}\n  (no projects registered)`;
  }

  const rows = projects.map((proj) => [
    shortId(proj.id),
    proj.name,
    proj.targetId || 'cloud',
    proj.defaultBranch || '-',
    proj.defaultHarness || '-',
    truncate(proj.cwd || proj.repoUrl || '', 44),
  ]);

  return [
    bold(`Projects (${projects.length}):`),
    renderTable(
      ['ID', 'NAME', 'TARGET', 'BRANCH', 'HARNESS', 'CWD'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const runProjectsCommand = async (
  args: string[],
  options: ProjectsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const projects = await client.listProjects();
      if (isJsonMode(options)) {
        writeJson(runtime, projects);
        return 0;
      }
      writeLine(runtime, formatProjectListText(projects, colorize));
      return 0;
    }

    case 'create':
    case 'new': {
      const name = options.name?.trim() || rest[0]?.trim();
      const cwd = options.cwd?.trim();
      if (!name && !options.repoUrl) {
        throw new SilentError(
          'Usage: ton projects create --name <name> --cwd <path> [--target <id>]'
        );
      }
      // Cloud-first: a GitHub repo without --target (or --target cloud) is a cloud project,
      // checked out on cloud machines through the ton618 GitHub App; nothing is cloned now.
      const cloud =
        options.target?.trim().toLowerCase() === 'cloud' || (!options.target && Boolean(options.repoUrl) && !cwd);
      const targetId = cloud
        ? 'cloud'
        : options.target
          ? await resolveTargetId(client, options.target)
          : 'local-target';

      const created = await client.createProject({
        name: name || '',
        targetId,
        cwd: cwd || '',
        repoUrl: options.repoUrl,
        clone: options.clone,
        defaultBranch: options.branch,
        defaultHarness: options.harness,
        defaultModelKey: options.model,
        defaultRouteId: options.route,
        description: options.description,
      });

      if (isJsonMode(options)) {
        writeJson(runtime, created);
        return 0;
      }
      writeLine(
        runtime,
        created.targetId
          ? `Created project ${created.id} (${shortId(created.id)})  name=${created.name}  cwd=${created.cwd}`
          : `Created cloud project ${created.id} (${shortId(created.id)})  name=${created.name}  repo=${created.repoUrl ?? ''}  (checked out on a cloud machine per thread)`
      );
      return 0;
    }

    case 'update': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton projects update <projectId> [options]');
      }
      const projectId = await resolveProjectId(client, rest[0]);
      const targetId = options.target
        ? await resolveTargetId(client, options.target)
        : undefined;
      const updated = await client.updateProject(projectId, {
        name: options.name,
        description: options.description,
        targetId,
        cwd: options.cwd,
        defaultBranch: options.branch,
        defaultHarness: options.harness,
        defaultModelKey: options.model,
        defaultRouteId: options.route,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, updated);
        return 0;
      }
      writeLine(runtime, `Updated project ${shortId(updated.id)} (${updated.name}).`);
      return 0;
    }

    case 'delete':
    case 'rm': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton projects delete <projectId> [--yes]');
      }
      const projectId = await resolveProjectId(client, rest[0]);
      if (!options.yes) {
        if (!canPrompt(options, runtime)) {
          throw new SilentError(
            `Refusing to delete project ${shortId(projectId)} in non-interactive mode without --yes.`
          );
        }
        const ok = await p.confirm({
          message: `Delete project ${shortId(projectId)}?`,
          initialValue: false,
        });
        if (p.isCancel(ok) || !ok) {
          throw new SilentError('Cancelled.');
        }
      }
      await client.deleteProject(projectId);
      if (isJsonMode(options)) {
        writeJson(runtime, { ok: true, projectId, action: 'delete' });
        return 0;
      }
      writeLine(runtime, `Deleted project ${shortId(projectId)}.`);
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown projects subcommand "${subcommand}". Usage: ton projects <list|create|update|delete>`
      );
  }
};

export const registerProjectsCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
) => {
  cli
    .command('projects [...args]', 'List and manage workspace projects')
    .alias('project')
    .alias('proj')
    .usage('ton projects <list|create|update|delete> [...args]')
    .option('--name <name>', 'Project name')
    .option('--target <id>', 'Execution target ID or name, or "cloud" (default for --repo-url without --cwd)')
    .option('--cwd <path>', 'Project directory on target')
    .option('--repo-url <url>', 'Git remote URL')
    .option('--clone', 'Clone repository if missing')
    .option('--branch <name>', 'Default branch')
    .option('--harness <id>', 'Default harness')
    .option('--model <key>', 'Default model key')
    .option('--route <id>', 'Default model route ID')
    .option('--description <text>', 'Project description')
    .option('-y, --yes', 'Skip delete confirmation')
    .action((args: string[] | undefined, options: ProjectsCommandOptions) =>
      runProjectsCommand(args ?? [], options, runtime)
    );
};
