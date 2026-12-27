import * as p from '@clack/prompts';
import { SERVER_TOO_OLD, Ton618ApiError } from '@ton618/core/api';
import { MAX_PROJECT_FOLDERS, isLocalFolder, projectPlaceProblem, type HarnessId, type Project, type ProjectFolder } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { canPrompt, isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveProjectId,
  resolveTargetId,
  targetPlace,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { renderTable, shortId, truncate } from '../ui/format';
import { deleteSavingSharedWork } from './save-shared-sandbox';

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
  saveSandbox?: boolean;
  /** TON-194: repeatable; on create the first is the primary folder (cwd), the rest extra folders. */
  folder?: string | string[];
  /** TON-408: who a new project is for. Personal unless `--workspace` is given. */
  personal?: boolean;
  workspace?: boolean;
};

const folderList = (raw: string | string[] | undefined): string[] =>
  (Array.isArray(raw) ? raw : raw ? [raw] : []).map((f) => String(f).trim()).filter(Boolean);

/** `--repo-url` of an update: undefined = not given, '' = remove ("none" or ""). */
const repoUrlPatch = (raw: unknown): string | undefined => {
  if (raw === undefined) return undefined;
  const value = String(raw).trim();
  return value.toLowerCase() === 'none' ? '' : value;
};

/** Who sees the project and why the cloud can't use it, when the server just found out. */
const cloudNote = (project: Project): string | undefined => {
  if (!project.gitCheck || project.gitCheck.ok) {
    return project.onlyUserId ? "Personal: only you can open it. Workspace admins see its name, source, device and last use. Share it in the project's settings, or create it with --workspace" : undefined;
  }
  const why = project.gitCheck.message;
  return isLocalFolder(project) ? `Only you can open it, and it runs only on its computer: ${why}` : `Not available in the cloud: ${why}`;
};

const refusePlace = (project: Project, targetId: string): void => {
  const problem = projectPlaceProblem(project, targetPlace(targetId));
  if (problem) throw new SilentError(`${problem}.`);
};

/** A project's folders, primary first (older servers: its one folder). */
export const projectFolderList = (project: Project): ProjectFolder[] => {
  if (project.folders && project.folders.length > 0) {
    return [...project.folders.filter((f) => f.primary), ...project.folders.filter((f) => !f.primary)];
  }
  if (!project.cwd) return [];
  return [
    {
      id: `pf-${project.id}`,
      name: project.cwd.replace(/\/+$/, '').split('/').pop() || project.name,
      primary: true,
      paths: (project.locations ?? [{ targetId: project.targetId, path: project.cwd, primary: true }]).map((l) => ({
        targetId: l.targetId,
        path: l.path,
      })),
    },
  ];
};

export const formatProjectFoldersText = (project: Project, colorize: boolean): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const folders = projectFolderList(project);
  const machines = (project.locations ?? []).map((l) => l.targetId);
  const lines = [bold(`${project.name}: ${folders.length} of ${MAX_PROJECT_FOLDERS} folders`)];
  folders.forEach((f, i) => {
    lines.push(`  ${i + 1}. ${f.name}${f.primary ? '  (primary, thread working directory)' : ''}  ${dim(shortId(f.id))}`);
    const seen = new Set<string>();
    for (const p of f.paths) {
      seen.add(p.targetId);
      lines.push(`       ${p.targetId}  ${p.path}`);
    }
    for (const t of machines) {
      if (!seen.has(t)) lines.push(dim(`       ${t}  not on this machine`));
    }
    if (f.paths.length === 0 && machines.length === 0) lines.push(dim('       not on any machine'));
  });
  return lines.join('\n');
};

/** Resolves a folder by id, id prefix, name or path (case-insensitive name). */
const resolveFolder = (project: Project, input: string): ProjectFolder => {
  const q = input.trim();
  const lower = q.toLowerCase();
  const folders = projectFolderList(project);
  const hit =
    folders.find((f) => f.id === q) ??
    folders.find((f) => f.paths.some((p) => p.path.replace(/\/+$/, '') === q.replace(/\/+$/, ''))) ??
    (folders.filter((f) => f.name.toLowerCase() === lower).length === 1 ? folders.find((f) => f.name.toLowerCase() === lower) : undefined) ??
    (folders.filter((f) => f.id.toLowerCase().startsWith(lower)).length === 1
      ? folders.find((f) => f.id.toLowerCase().startsWith(lower))
      : undefined);
  if (!hit) {
    throw new SilentError(
      `No folder "${q}" in ${project.name}. Folders: ${folders.map((f) => f.name).join(', ') || '(none)'}`
    );
  }
  return hit;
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
    proj.onlyUserId ? 'personal' : 'workspace',
    proj.targetId || (projectPlaceProblem(proj, 'cloud') ? 'device removed' : 'cloud'),
    proj.defaultBranch || '-',
    proj.defaultHarness || '-',
    truncate(proj.cwd || proj.repoUrl || '', 44),
  ]);

  return [
    bold(`Projects (${projects.length}):`),
    renderTable(
      ['ID', 'NAME', 'SCOPE', 'TARGET', 'BRANCH', 'HARNESS', 'CWD'],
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

    case 'folders':
    case 'folder': {
      const [action, projectRef, ...more] = rest;
      const usage =
        'Usage: ton projects folders <list|add|remove|set-primary> <project> [folder...] [--target <id>]';
      if (!action || !projectRef) throw new SilentError(usage);
      const projectId = await resolveProjectId(client, projectRef);
      const project = await client.getProject(projectId);
      let updated: Project;
      switch (action) {
        case 'list':
        case 'ls':
          updated = project;
          break;
        case 'add': {
          const paths = [...more, ...folderList(options.folder)].map((p) => p.trim()).filter(Boolean);
          if (paths.length === 0) throw new SilentError('Usage: ton projects folders add <project> <path...> [--target <id>]');
          const targetId = options.target
            ? await resolveTargetId(client, options.target)
            : project.targetId || project.locations?.[0]?.targetId;
          if (!targetId) throw new SilentError('This project has no machine; pass --target <id>.');
          refusePlace(project, targetId);
          updated = await client.addProjectFolders(projectId, { targetId, folders: paths.map((path) => ({ path })) });
          break;
        }
        case 'remove':
        case 'rm': {
          if (!more[0]) throw new SilentError('Usage: ton projects folders remove <project> <folder>');
          const folder = resolveFolder(project, more[0]);
          if (folder.primary) {
            throw new SilentError(`${folder.name} is the primary folder. Make another folder primary first.`);
          }
          updated = await client.removeProjectFolder(projectId, folder.id);
          break;
        }
        case 'set-primary':
        case 'primary': {
          if (!more[0]) throw new SilentError('Usage: ton projects folders set-primary <project> <folder>');
          const folder = resolveFolder(project, more[0]);
          const targetId = options.target ? await resolveTargetId(client, options.target) : undefined;
          updated = await client.setPrimaryProjectFolder(projectId, folder.id, targetId);
          break;
        }
        default:
          throw new SilentError(`Unknown folders action "${action}". ${usage}`);
      }
      if (isJsonMode(options)) {
        writeJson(runtime, action === 'list' || action === 'ls' ? projectFolderList(updated) : updated);
        return 0;
      }
      writeLine(runtime, formatProjectFoldersText(updated, colorize));
      return 0;
    }

    case 'create':
    case 'new': {
      const name = options.name?.trim() || rest[0]?.trim();
      const folders = folderList(options.folder);
      if (folders.length > MAX_PROJECT_FOLDERS) {
        throw new SilentError(`A project has at most ${MAX_PROJECT_FOLDERS} folders (got ${folders.length}).`);
      }
      if (options.personal && options.workspace) {
        throw new SilentError('Pass either --personal or --workspace, not both.');
      }
      const cwd = options.cwd?.trim() || folders[0];
      if (!name && !options.repoUrl) {
        throw new SilentError(
          'Usage: ton projects create --name <name> (--cwd <path> | --folder <path> [--folder <path>...]) [--target <id>] [--personal | --workspace]'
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
        scope: options.workspace ? 'workspace' : 'personal',
        ...(folders.length > 1 || (folders.length > 0 && options.cwd) ? { folders } : {}),
      }).catch((error: unknown) => {
        throw error instanceof Ton618ApiError && error.code === SERVER_TOO_OLD ? new SilentError(error.message, { cause: error }) : error;
      });

      if (isJsonMode(options)) {
        writeJson(runtime, created);
        return 0;
      }
      const note = cloudNote(created);
      if ((created.folders?.length ?? 0) > 1) {
        writeLine(runtime, `Created project ${created.id} (${shortId(created.id)})  name=${created.name}`);
        writeLine(runtime, formatProjectFoldersText(created, colorize));
        if (note) writeLine(runtime, note);
        return 0;
      }
      writeLine(
        runtime,
        created.targetId
          ? `Created project ${created.id} (${shortId(created.id)})  name=${created.name}  cwd=${created.cwd}`
          : `Created cloud project ${created.id} (${shortId(created.id)})  name=${created.name}  repo=${created.repoUrl ?? ''}  (checked out on a cloud machine per thread)`
      );
      if (note) writeLine(runtime, note);
      return 0;
    }

    case 'update': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton projects update <projectId> [options]');
      }
      const targetId = options.target
        ? await resolveTargetId(client, options.target)
        : undefined;
      // With an address in the same request the server decides: one that works opens other places.
      const place = targetId && options.repoUrl === undefined ? targetPlace(targetId) : undefined;
      const projectId = await resolveProjectId(client, rest[0], place);
      const updated = await client.updateProject(projectId, {
        name: options.name,
        description: options.description,
        targetId,
        cwd: options.cwd,
        repoUrl: repoUrlPatch(options.repoUrl),
        defaultBranch: options.branch,
        defaultHarness: options.harness,
        defaultModelKey: options.model,
        defaultRouteId: options.route,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, updated);
        return 0;
      }
      const address = options.repoUrl === undefined ? '' : updated.repoUrl ? `  repo=${updated.repoUrl}` : '  repo cleared';
      writeLine(runtime, `Updated project ${shortId(updated.id)} (${updated.name}).${address}`);
      if (updated.gitCheck?.note) writeLine(runtime, updated.gitCheck.note);
      return 0;
    }

    case 'delete':
    case 'rm': {
      if (!rest[0]) {
        throw new SilentError('Usage: ton projects delete <projectId> [--yes] [--save-sandbox]');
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
      await deleteSavingSharedWork((save) => client.deleteProject(projectId, save ? { save } : undefined), options, runtime);
      if (isJsonMode(options)) {
        writeJson(runtime, { ok: true, projectId, action: 'delete' });
        return 0;
      }
      writeLine(runtime, `Deleted project ${shortId(projectId)}.`);
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown projects subcommand "${subcommand}". Usage: ton projects <list|create|update|delete|folders>`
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
    .usage('ton projects <list|create|update|delete|folders> [...args]')
    .option('--name <name>', 'Project name')
    .option('--target <id>', 'Execution target ID or name, or "cloud" (default for --repo-url without --cwd)')
    .option('--cwd <path>', 'Project directory on target')
    .option('--folder <path>', `A project folder, repeatable (up to ${MAX_PROJECT_FOLDERS}): on create the first is the primary (working directory); also for folders add`)
    .option('--repo-url <url>', 'Git address the cloud clones; on update "none" removes it')
    .option('--personal', 'Only you can open the new project (default). Workspace admins see its name, source, device and last use')
    .option('--workspace', 'Everyone in the workspace sees the new project')
    .option('--clone', 'Clone repository if missing')
    .option('--branch <name>', 'Default branch')
    .option('--harness <id>', 'Default harness')
    .option('--model <key>', 'Default model key')
    .option('--route <id>', 'Default model route ID')
    .option('--description <text>', 'Project description')
    .option('-y, --yes', 'Skip delete confirmation')
    .option('--save-sandbox', 'Save the work in a cloud sandbox that several threads share first (delete)')
    .action((args: string[] | undefined, options: ProjectsCommandOptions) =>
      runProjectsCommand(args ?? [], options, runtime)
    );
};
