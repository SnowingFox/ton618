import type {
  ApprovalBlock,
  BackgroundTask,
  ChatBlock,
  PlanBlock,
  QuestionBlock,
  ThreadDetail,
} from '@ton618/core/protocol';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { SilentError } from '../../errors';
import { resolveThreadId, type TonCommandRuntime } from '../../runtime';
import {
  formatCost,
  formatDurationMs,
  formatRelativeTime,
  formatStatus,
  formatTokens,
  renderTable,
  shortId,
  truncate,
} from '../../ui/format';
import { blockCount, blocksWithOpen, getThreadWindow, turnCount } from './thread-window';
import type { ThreadsShowOptions } from './types';

const collectThreadTasks = (detail: ThreadDetail): BackgroundTask[] => {
  const tasks: BackgroundTask[] = [];
  for (const blk of blocksWithOpen(detail)) {
    if (blk.kind === 'task' && blk.task) {
      tasks.push(blk.task);
    }
  }
  return tasks;
};

const KEY_KINDS: ReadonlySet<ChatBlock['kind']> = new Set(['text', 'steer', 'error', 'plan', 'question', 'approval']);

const keyBlocks = (detail: ThreadDetail, options: ThreadsShowOptions): ChatBlock[] =>
  options.blocks ? detail.blocks : detail.blocks.filter((b) => KEY_KINDS.has(b.kind));

/** Turns read and listed without `--full`: a long chat has thousands, with tens of MB of blocks. */
const SHOWN_TURNS = 20;

export const formatThreadDetailText = (
  detail: ThreadDetail,
  options: ThreadsShowOptions,
  colorize: boolean,
  now: Date
): string => {
  const t = detail.thread;
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const lines: string[] = [];

  // Header metadata
  const staleNote =
    t.status === 'running' && detail.liveActive === false
      ? colorize
        ? ` ${pc.yellow('[stale: no active turn in coordinator]')}`
        : ' [stale: no active turn in coordinator]'
      : t.status === 'running' && detail.liveActive === true
        ? colorize
          ? ` ${pc.green('[live]')}`
          : ' [live]'
        : '';

  lines.push(`${bold('Thread:')}   ${t.title || 'untitled'} (${t.id})`);
  lines.push(
    `${bold('Status:')}   ${formatStatus(t.status, colorize)}${staleNote}` +
      (detail.activeTurnId ? `  activeTurn=${shortId(detail.activeTurnId)}` : '')
  );
  lines.push(
    `${bold('Config:')}   harness=${t.harness}  model=${t.modelKey || '-'}  route=${t.routeId || '-'}  effort=${t.effort || '-'}  permission=${t.permissionMode || '-'}`
  );
  lines.push(
    `${bold('Location:')} target=${t.targetId}  cwd=${t.worktreePath || t.cwd || '-'}` +
      (t.branch ? `  branch=${t.branch}` : '')
  );
  const checkoutLine = formatCheckoutStatusLine(t.checkoutStatus);
  if (checkoutLine) lines.push(`${bold('Checkout:')} ${checkoutLine}`);
  const roleInfo = t.isCaptain
    ? `bot${t.captainDescription ? ` (${t.captainDescription})` : ''}`
    : t.captainId
      ? `crew of bot ${shortId(t.captainId)}`
      : 'standalone';
  lines.push(
    `${bold('Meta:')}     role=${roleInfo}  cost=${formatCost(t.totalCostUsd)}  turns=${turnCount(detail)}  blocks=${blockCount(detail)}  active=${formatRelativeTime(t.lastActivityAt, now)}`
  );

  // Pending interactive gates (approvals, questions, plans)
  const blocks = blocksWithOpen(detail);
  const pendingApprovals = blocks.filter(
    (b): b is ApprovalBlock => b.kind === 'approval' && b.status === 'pending'
  );
  const pendingQuestions = blocks.filter(
    (b): b is QuestionBlock => b.kind === 'question' && b.status === 'pending'
  );
  const proposedPlans = blocks.filter(
    (b): b is PlanBlock => b.kind === 'plan' && b.status === 'proposed'
  );

  if (
    pendingApprovals.length > 0 ||
    pendingQuestions.length > 0 ||
    proposedPlans.length > 0
  ) {
    lines.push('');
    lines.push(
      colorize
        ? pc.yellow(pc.bold('Pending Interactions:'))
        : 'Pending Interactions:'
    );

    for (const ap of pendingApprovals) {
      lines.push(
        `  [approval] id=${ap.approvalId}  tool=${ap.toolName}` +
          (ap.reason ? `  reason=${truncate(ap.reason, 80)}` : '')
      );
      lines.push(
        `    input: ${truncate(JSON.stringify(ap.input), options.full ? 500 : 140)}`
      );
      lines.push(
        `    resolve: ton threads approve ${shortId(t.id)} ${ap.approvalId} approve|approve_for_session|deny`
      );
    }

    for (const qb of pendingQuestions) {
      lines.push(`  [question] id=${qb.questionId}`);
      for (const item of qb.questions) {
        const opts = item.options
          .map((o, idx) => `${idx + 1}. ${o.label}`)
          .join(' | ');
        lines.push(`    - (${item.id}) ${item.prompt}`);
        if (opts) {
          lines.push(`      options: ${opts}`);
        }
      }
      lines.push(
        `    resolve: ton threads answer ${shortId(t.id)} ${qb.questionId} --answer "<itemId>=<choice>"`
      );
    }

    for (const pb of proposedPlans) {
      lines.push(
        `  [plan] id=${pb.planId}  title=${pb.title || 'Proposed Plan'}`
      );
      if (pb.overview) {
        lines.push(`    overview: ${truncate(pb.overview, 160)}`);
      }
      lines.push(
        `    resolve: ton threads plan ${shortId(t.id)} ${pb.planId} approve|request_changes`
      );
    }
  }

  // Background tasks
  const tasks = collectThreadTasks(detail);
  const taskTotal = detail.totalTasks ?? tasks.length;
  if (taskTotal > 0) {
    const activeTasks = tasks.filter(
      (tk) => tk.status === 'running' || tk.status === 'waiting'
    );
    const shownTasks = options.full ? tasks : activeTasks.length > 0 ? activeTasks : tasks.slice(-5);
    lines.push('');
    lines.push(
      bold(`Tasks (${activeTasks.length} active / ${taskTotal} total${taskTotal > tasks.length ? `; all with ton tasks list --thread ${shortId(t.id)} --all` : ''}):`)
    );
    const taskRows = shownTasks.map((tk) => [
      tk.taskId,
      tk.kind,
      formatStatus(tk.status, colorize),
      formatRelativeTime(tk.startedAt, now),
      truncate(tk.title, 40),
      truncate(tk.liveActivity || tk.error, 34),
    ]);
    if (taskRows.length > 0) {
      lines.push(
        renderTable(
          ['TASK_ID', 'KIND', 'STATUS', 'STARTED', 'TITLE', 'ACTIVITY'],
          taskRows,
          colorize
        )
      );
    }
  }

  // Turns
  lines.push('');
  lines.push(
    bold(
      detail.hasMoreTurns
        ? `Turns (the last ${detail.turns.length} of ${turnCount(detail)}; all with --full):`
        : `Turns (${detail.turns.length}):`
    )
  );
  if (detail.turns.length === 0) {
    lines.push('  (no turns yet)');
  } else {
    const turnRows = detail.turns.map((turn, idx) => {
      const tokens = turn.usage
        ? formatTokens(
            turn.usage.totalTokens ??
              turn.usage.inputTokens + turn.usage.outputTokens
          )
        : '-';
      const msg = truncate(turn.userMessage, options.full ? 240 : 64);
      const errNote = turn.errorMessage
        ? ` [err: ${truncate(turn.errorMessage, 48)}]`
        : '';
      return [
        String(turn.turnIndex ?? idx + 1),
        shortId(turn.id),
        formatStatus(turn.status, colorize),
        formatDurationMs(turn.durationMs),
        tokens,
        `${msg}${errNote}`,
      ];
    });
    lines.push(
      renderTable(
        ['#', 'TURN_ID', 'STATUS', 'DUR', 'TOKENS', 'MESSAGE'],
        turnRows,
        colorize
      )
    );
  }

  // Recent blocks
  const filteredBlocks = keyBlocks(detail, options);

  const tailCount = options.tail ?? 12;
  const recentBlocks =
    options.full || tailCount <= 0
      ? filteredBlocks
      : filteredBlocks.slice(-tailCount);

  if (recentBlocks.length > 0) {
    lines.push('');
    lines.push(
      bold(
        `Recent transcript (${recentBlocks.length}/${filteredBlocks.length} ${options.blocks ? 'blocks' : 'key blocks'}${detail.hasMoreTurns ? ' of these turns' : ''}):`
      )
    );
    for (const blk of recentBlocks) {
      lines.push(formatBlockSummary(blk, options.full === true, colorize, dim));
    }
  }

  return lines.join('\n');
};

const formatBlockSummary = (
  blk: ChatBlock,
  full: boolean,
  colorize: boolean,
  dim: (s: string) => string
): string => {
  const maxText = full ? 10_000 : 320;
  switch (blk.kind) {
    case 'text': {
      const body = full ? blk.content.trim() : truncate(blk.content, maxText);
      return `  [assistant] ${body}`;
    }
    case 'thinking': {
      const body = truncate(blk.content, full ? 1000 : 140);
      return `  ${dim(`[thinking ${formatDurationMs(blk.durationMs)}] ${body}`)}`;
    }
    case 'tool_call': {
      const inp = truncate(JSON.stringify(blk.input), full ? 400 : 100);
      const err = blk.error ? ` err=${truncate(blk.error, 80)}` : '';
      return `  [tool:${blk.toolName} ${formatStatus(blk.status, colorize)}] ${inp}${err}`;
    }
    case 'error':
      return `  ${colorize ? pc.red(`[error ${blk.code}]`) : `[error ${blk.code}]`} ${blk.message}`;
    case 'plan':
      return `  [plan ${blk.planId} ${formatStatus(blk.status, colorize)}] ${blk.title || 'Plan'}: ${truncate(blk.overview || blk.markdown, maxText)}`;
    case 'approval':
      return `  [approval ${blk.approvalId} ${formatStatus(blk.status, colorize)}] ${blk.toolName} ${blk.reason || ''}`.trimEnd();
    case 'question':
      return `  [question ${blk.questionId} ${formatStatus(blk.status, colorize)}] ${blk.questions.map((q) => q.prompt).join(' / ')}`;
    case 'task':
      return `  [task ${blk.task.taskId} ${formatStatus(blk.task.status, colorize)}] ${blk.task.kind}: ${blk.task.title}`;
    case 'steer':
      return `  [steer] ${truncate(blk.steerText || blk.text, maxText)}`;
    case 'diff':
      return `  [diff] ${blk.files.length} files (+${blk.totalAdditions} -${blk.totalDeletions})`;
  }
};

export const runThreadsShowCommand = async (
  rawId: string | undefined,
  options: ThreadsShowOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  if (!rawId) {
    throw new SilentError('Usage: ton threads show <threadId> [options]');
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);
  if (isJsonMode(options)) {
    writeJson(runtime, await client.getThread(threadId, undefined, { includeTasks: true }));
    return 0;
  }

  const wanted = options.tail ?? 12;
  const everything = options.full === true || wanted <= 0;
  let detail = everything ? await client.getThread(threadId) : await getThreadWindow(client, threadId, SHOWN_TURNS);
  if (detail.hasMoreTurns && keyBlocks(detail, options).length < wanted) {
    detail = await client.getThread(threadId);
  }

  writeLine(
    runtime,
    formatThreadDetailText(
      detail,
      options,
      shouldColorize(options, runtime),
      runtime.now()
    )
  );
  return 0;
};

/** One line for a thread's project checkout (TON-77); null once it is ready. */
export function formatCheckoutStatusLine(
  st: { phase: string; repo?: string; step?: string; percent?: number; path?: string; error?: string; fix?: string } | undefined
): string | null {
  if (!st || st.phase === 'ready') return null;
  const repo = st.repo || 'repository';
  if (st.phase === 'error') return `${st.error || `couldn't clone ${repo}`}${st.fix ? `  fix=${st.fix}` : ''}`;
  const pct = typeof st.percent === 'number' ? ` ${Math.round(st.percent)}%` : '';
  const step = st.step ? ` (${st.step})` : '';
  return st.phase === 'cloning' ? `cloning ${repo}${pct}${step}` : `preparing ${repo}${step}`;
}
