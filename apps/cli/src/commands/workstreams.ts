import type { WorkspaceMember, WorkstreamCard, WorkstreamDetail } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { withApiHints } from '../cli/api-errors';
import { writeJson, writeLine } from '../cli/ai-output';
import { optList, optString } from '../cli/args';
import { SilentError } from '../errors';
import { resolveProjectId, resolveTargetId, targetPlace, type GlobalCliOptions, type TonCommandRuntime } from '../runtime';
import { formatRelativeTime, formatStatus, renderTable, shortId, truncate } from '../ui/format';

export type WorkstreamsCommandOptions = GlobalCliOptions & {
  name?: string;
  goal?: string;
  member?: string | string[];
  project?: string;
  target?: string;
  device?: string;
  model?: string;
  route?: string;
  harness?: string;
  effort?: string;
  agentModel?: string;
  agentRoute?: string;
  connector?: string;
  unbind?: boolean;
};

const USAGE = `workstreams <command> [options]

A workstream is a team captain: several people chat with it, every message gets an answer,
and it runs on Cloud or on a chosen device. Its members are its creator and the people invited to it.

Commands:
  list                                     Workstreams you are in
  show <id>                                Goal, people, status
  create --name '<name>' [--goal '<goal>'] [--member <email|id> ...] [--project <id>]
         [--target <id|name|cloud> | --device <id|name>]
         [--model <key> --route <id>] [--agent-model <key> --agent-route <id>]
  invite <id> <email|id> [...]             Add people (owner or admin)
  remove <id> <email|id> [...]             Remove people (owner or admin)
  leave <id>                               Leave a workstream you were invited to
  goal <id> '<new goal>'                   Change the goal
  bind-lark <id> <oc_...> [--connector <connectorId>] [--name '<group>']
  bind-lark <id> --unbind                  Bind or unbind the workstream's single Lark group

Messages: ton threads send <id> '<text>' (while another member's turn runs it waits in the queue).`;

const hints = (ref?: string) => ({ feature: 'workstreams', noun: 'workstream', ref, listCommand: 'ton workstreams list' });

export const formatWorkstreamList = (list: readonly WorkstreamCard[], colorize: boolean, now: Date): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (list.length === 0) {
    return `${bold('Workstreams (0):')}\n  (none yet: ton workstreams create --name <name> --goal '<goal>')`;
  }
  const rows = list.map((w) => [
    shortId(w.id),
    w.title,
    formatStatus(w.status, colorize),
    String(w.members?.length ?? 1),
    `${w.openCrewCount}/${w.crewCount}`,
    formatRelativeTime(w.lastActivityAt, now),
    truncate(w.captainDescription || w.preview, 48),
  ]);
  return [
    bold(`Workstreams (${list.length}):`),
    renderTable(['ID', 'NAME', 'STATUS', 'PEOPLE', 'CREW', 'ACTIVE', 'GOAL'], rows, colorize),
  ].join('\n');
};

const isCloudWorkstream = (w: Pick<WorkstreamDetail, 'runOn' | 'targetId'>): boolean =>
  w.runOn === 'cloud' || Boolean(w.targetId?.startsWith('tgt-cloud-'));

export const formatWorkstreamRuntime = (
  w: Pick<WorkstreamDetail, 'runOn' | 'targetId' | 'targetName' | 'cloudAvailable'>,
  colorize: boolean,
  resolvedTargetName?: string
): string => {
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  if (isCloudWorkstream(w)) {
    return `Cloud${w.cloudAvailable ? '' : dim(' (Cloud is off on this server)')}`;
  }
  const name = resolvedTargetName?.trim() || w.targetName?.trim();
  if (name) return name;
  if (w.targetId?.trim()) return w.targetId.trim();
  return 'Device';
};

export const formatWorkstreamShow = (
  w: WorkstreamDetail,
  colorize: boolean,
  now: Date,
  resolvedTargetName?: string
): string => {
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const runsOn = formatWorkstreamRuntime(w, colorize, resolvedTargetName);
  const lines = [
    `${bold(w.title)} ${dim(`(${w.id})`)}`,
    `Status:  ${formatStatus(w.status, colorize)}   Runs on: ${runsOn}`,
    `Active:  ${formatRelativeTime(w.lastActivityAt, now)}   Crew: ${w.openCrewCount}/${w.crewCount}`,
    '',
    bold('Goal'),
    ...(w.goal ?? '(none)').split('\n').map((l) => `  ${l}`),
    '',
    bold(`People (${w.members.length})`),
    ...w.members.map(
      (m) =>
        `  ${m.name}${m.owner ? dim(' · owner') : ''}${m.email ? dim(` <${m.email}>`) : ''}${
          m.lastMessageAt ? dim(` · wrote ${formatRelativeTime(m.lastMessageAt, now)}`) : ''
        }`
    ),
  ];
  if (w.chat?.available) {
    lines.push('', bold('Chat group'), `  ${w.chat.name ? `${w.chat.provider ?? 'chat'}: ${w.chat.name}` : 'not connected'}`);
  }
  return lines.join('\n');
};

/** Resolves people given by email or id to workspace member ids. */
export const resolveMemberRefs = (refs: readonly string[], members: readonly WorkspaceMember[]): string[] => {
  const out: string[] = [];
  for (const raw of refs) {
    const ref = raw.trim();
    if (!ref) continue;
    const hit =
      members.find((m) => m.userId === ref) ??
      members.find((m) => m.email.toLowerCase() === ref.toLowerCase()) ??
      members.find((m) => m.name.toLowerCase() === ref.toLowerCase());
    if (!hit) throw new SilentError(`No one in this workspace matches "${ref}". Use an email or user id from \`ton workspace members\`.`);
    if (!out.includes(hit.userId)) out.push(hit.userId);
  }
  return out;
};

export const runWorkstreamsCommand = async (
  args: string[],
  options: WorkstreamsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();

  const membersOfWorkspace = async (): Promise<WorkspaceMember[]> => {
    const me = await client.whoami();
    return client.listWorkspaceMembers(me.workspaceId);
  };
  const resolveDisplayTargetName = async (w: WorkstreamDetail): Promise<string | undefined> => {
    if (isCloudWorkstream(w) || w.targetName?.trim() || !w.targetId?.trim()) return undefined;
    try {
      const targets = await client.listTargets();
      return targets.find((t) => t.id === w.targetId)?.name;
    } catch {
      return undefined;
    }
  };
  const printDetail = async (w: WorkstreamDetail, verb?: string): Promise<number> => {
    if (isJsonMode(options)) {
      writeJson(runtime, w);
      return 0;
    }
    const targetName = await resolveDisplayTargetName(w);
    if (verb) writeLine(runtime, `${verb} ${w.title} (${w.id})`);
    writeLine(runtime, formatWorkstreamShow(w, colorize, now, targetName));
    return 0;
  };
  const needId = (usage: string): string => {
    const id = optString(rest[0]);
    if (!id) throw new SilentError(`Usage: ton workstreams ${usage}`);
    return id;
  };

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const list = await withApiHints(hints(), () => client.listWorkstreams());
      if (isJsonMode(options)) {
        writeJson(runtime, list);
        return 0;
      }
      writeLine(runtime, formatWorkstreamList(list, colorize, now));
      return 0;
    }
    case 'show':
    case 'get': {
      const id = needId('show <id>');
      return printDetail(await withApiHints(hints(id), () => client.getWorkstream(id)));
    }
    case 'create':
    case 'new': {
      const name = optString(options.name);
      const goal = optString(options.goal) ?? (rest.join(' ').trim() || undefined);
      if (!name) throw new SilentError("Usage: ton workstreams create --name '<name>' [--goal '<what it should get done>']");
      const targetFlag = optString(options.target);
      const deviceFlag = optString(options.device);
      if (targetFlag && deviceFlag && targetFlag !== deviceFlag) {
        throw new SilentError('Pass either --target or --device, not both.');
      }
      if (deviceFlag && deviceFlag.toLowerCase() === 'cloud') {
        throw new SilentError('--device requires a device target ID or name; use --target cloud for Cloud.');
      }
      const targetRef = deviceFlag ?? targetFlag;
      let runOn: 'cloud' | 'target' | undefined;
      let targetId: string | undefined;
      if (targetRef) {
        if (targetRef.toLowerCase() === 'cloud') {
          runOn = 'cloud';
        } else {
          const resolved = await resolveTargetId(client, targetRef);
          if (resolved.startsWith('tgt-cloud-')) {
            if (deviceFlag) {
              throw new SilentError('--device requires a device target ID or name; use --target cloud for Cloud.');
            }
            runOn = 'cloud';
          } else {
            runOn = 'target';
            targetId = resolved;
          }
        }
      }
      const refs = optList(options.member);
      const memberUserIds = refs.length > 0 ? resolveMemberRefs(refs, await membersOfWorkspace()) : [];
      const project = optString(options.project);
      const place = runOn === 'cloud' ? 'cloud' : targetId ? targetPlace(targetId) : undefined;
      const projectId = project ? await resolveProjectId(client, project, place) : undefined;
      const agentModel = optString(options.agentModel);
      const detail = await withApiHints(hints(), () =>
        client.createWorkstream({
          name,
          ...(goal ? { goal } : {}),
          template: 'custom',
          memberUserIds,
          projectId,
          ...(runOn ? { runOn } : {}),
          ...(targetId ? { targetId } : {}),
          harness: optString(options.harness) as never,
          modelKey: optString(options.model),
          routeId: optString(options.route),
          effort: optString(options.effort),
          agentModel: agentModel ? { modelKey: agentModel, routeId: optString(options.agentRoute) } : undefined,
        })
      );
      if (detail.startError) {
        // Created, but the goal didn't start (a model the runtime can't use, a quota): say so and
        // fail, so scripts notice. The workstream exists; fix it and resend from the chat.
        if (isJsonMode(options)) writeJson(runtime, detail);
        else writeLine(runtime, `Created ${detail.title} (${detail.id}), but it couldn't start: ${detail.startError}`);
        return 1;
      }
      const waits = detail.firstMessage?.waits;
      const code = await printDetail(detail, goal && !waits ? 'Started' : 'Created');
      if (waits && !isJsonMode(options)) writeLine(runtime, `Its goal waits: ${waits}.`);
      return code;
    }
    case 'invite':
    case 'add':
    case 'remove':
    case 'rm': {
      const id = needId(`${subcommand} <id> <email|id> [...]`);
      const refs = rest.slice(1);
      if (refs.length === 0) throw new SilentError(`Usage: ton workstreams ${subcommand} <id> <email|id> [...]`);
      const [current, members] = await Promise.all([withApiHints(hints(id), () => client.getWorkstream(id)), membersOfWorkspace()]);
      const ids = resolveMemberRefs(refs, members);
      const editors = current.members.filter((m) => !m.owner).map((m) => m.userId);
      const adding = subcommand === 'invite' || subcommand === 'add';
      const next = adding ? [...new Set([...editors, ...ids])] : editors.filter((x) => !ids.includes(x));
      const detail = await withApiHints(hints(id), () => client.setWorkstreamMembers(id, next));
      return printDetail(detail, adding ? 'Invited to' : 'Removed from');
    }
    case 'leave': {
      const id = needId('leave <id>');
      await withApiHints(hints(id), () => client.leaveWorkstream(id));
      if (isJsonMode(options)) writeJson(runtime, { left: id });
      else writeLine(runtime, `Left workstream ${id}`);
      return 0;
    }
    case 'goal': {
      const id = needId("goal <id> '<new goal>'");
      const goal = optString(options.goal) ?? (rest.slice(1).join(' ').trim() || undefined);
      if (!goal) throw new SilentError("Usage: ton workstreams goal <id> '<new goal>'");
      return printDetail(await withApiHints(hints(id), () => client.updateWorkstream(id, { goal })), 'Updated');
    }
    case 'bind-lark': {
      const id = needId('bind-lark <id> <oc_...> [--connector <connectorId>] [--name "<group>"] | --unbind');
      if (options.unbind) {
        await withApiHints(hints(id), () => client.deleteWorkstreamChatBinding(id));
        if (isJsonMode(options)) writeJson(runtime, { unbound: id });
        else writeLine(runtime, `Unbound Lark group from workstream ${id}`);
        return 0;
      }
      const chatId = optString(rest[1]);
      if (!chatId || !chatId.startsWith('oc_') || /\s/.test(chatId)) {
        throw new SilentError(
          'Usage: ton workstreams bind-lark <id> <oc_...> [--connector <connectorId>] [--name "<group>"] (or --unbind)'
        );
      }
      const binding = await withApiHints(hints(id), () =>
        client.putWorkstreamChatBinding(id, {
          connectorId: optString(options.connector),
          externalChatId: chatId,
          externalChatName: optString(options.name),
        })
      );
      if (isJsonMode(options)) {
        writeJson(runtime, binding);
        return 0;
      }
      writeLine(
        runtime,
        `Bound workstream ${id} to Lark group ${binding.name || binding.externalChatId || chatId} (${binding.externalChatId || chatId}). Only @mentions in this group are answered.`
      );
      return 0;
    }
    default:
      throw new SilentError(`Unknown workstreams command "${subcommand}".\n\n${USAGE}`);
  }
};

export const registerWorkstreamsCommand = (cli: CAC, runtime: TonCommandRuntime): void => {
  cli
    .command('workstreams [...args]', 'Workstreams: team captains several people chat with')
    .alias('workstream')
    .alias('ws')
    .usage(USAGE)
    .option('--name <name>', 'Name (create)')
    .option('--goal <text>', 'What it should get done (create, goal)')
    .option('--member <ref>', 'Person to invite, by email or user id; repeatable (create)')
    .option('--project <id>', 'Project (create)')
    .option('--target <id>', 'Runtime target ID or name, or "cloud" (create)')
    .option('--device <id>', 'Device target ID or name to run on; alias for --target (create)')
    .option('--harness <id>', 'Captain harness: claude-code | codex | opencode (create)')
    .option('--model <key>', 'Captain model key (create)')
    .option('--route <id>', 'Captain model route (create)')
    .option('--effort <level>', 'Captain effort (create)')
    .option('--agent-model <key>', 'Crew model key; default the same as the captain (create)')
    .option('--agent-route <id>', 'Crew model route (create)')
    .option('--connector <id>', 'Lark connector id (bind-lark; optional when the workstream has one)')
    .option('--unbind', 'Unbind the workstream Lark group (bind-lark)')
    .action((args: string[] | undefined, options: WorkstreamsCommandOptions) =>
      runWorkstreamsCommand((args ?? []).map(String), options, runtime)
    );
};
