import type {
  BackgroundTask,
  BackgroundTaskStep,
  TaskBlock,
} from "../protocol/blocks";
import type { StreamEvent } from "../protocol/events";
import {
  closeOpenTurnStreams,
  computeDurationMs,
  type ThreadStreamState,
} from "./thread-stream-state";

export type TaskStreamEvent = Extract<
  StreamEvent,
  { type: "task_started" | "task_updated" | "task_completed" }
>;

function mergeTaskSteps(
  existing: BackgroundTaskStep[] | undefined,
  incomingStep: BackgroundTaskStep | undefined,
  incomingSteps: BackgroundTaskStep[] | undefined,
): BackgroundTaskStep[] | undefined {
  if (!incomingStep && (!incomingSteps || incomingSteps.length === 0)) {
    return existing;
  }
  const result = existing ? [...existing] : [];
  const toApply = [
    ...(incomingSteps ?? []),
    ...(incomingStep ? [incomingStep] : []),
  ];
  for (const step of toApply) {
    const idx = result.findIndex((item) => item.id === step.id);
    if (idx === -1) {
      result.push(step);
    } else {
      result[idx] = { ...result[idx]!, ...step };
    }
  }
  return result;
}

/**
 * Metadata from a server task snapshot that event fields don't carry (usage, agent id, prompt,
 * messages, interruption). Status/steps/output stay owned by the event reducers.
 */
function taskSnapshotMetadata(
  snapshot: (Partial<BackgroundTask> & { id?: string }) | undefined,
): Partial<BackgroundTask> {
  if (!snapshot) return {};
  const out: Partial<BackgroundTask> = {};
  if (snapshot.usage) out.usage = snapshot.usage;
  if (snapshot.agentId) out.agentId = snapshot.agentId;
  if (snapshot.prompt) out.prompt = snapshot.prompt;
  if (snapshot.subagentType) out.subagentType = snapshot.subagentType;
  if (snapshot.messages && snapshot.messages.length > 0) out.messages = snapshot.messages;
  if (snapshot.parentTaskId) out.parentTaskId = snapshot.parentTaskId;
  if (snapshot.resumedFrom) out.resumedFrom = snapshot.resumedFrom;
  if (snapshot.interrupted !== undefined) out.interrupted = snapshot.interrupted;
  if (snapshot.resumable !== undefined) out.resumable = snapshot.resumable;
  return out;
}

export function reduceTaskEvent(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: TaskStreamEvent,
): ThreadStreamState {
  switch (event.type) {
    case "task_started": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const id =
        event.blockId ??
        prev.taskBlockIdByTaskId[event.taskId] ??
        `task-${event.taskId}`;
      const existing = closed.blocksById[id];
      const existingTask =
        existing && existing.kind === "task" ? existing.task : undefined;

      const task: BackgroundTask = {
        taskId: event.taskId,
        kind: event.kind ?? existingTask?.kind ?? "subagent",
        title: event.title || existingTask?.title || event.taskId,
        role: event.role ?? existingTask?.role,
        model: event.model ?? existingTask?.model,
        command: event.command ?? existingTask?.command,
        cwd: event.cwd ?? existingTask?.cwd,
        status: "running",
        liveActivity: event.liveActivity ?? existingTask?.liveActivity,
        output: existingTask?.output,
        steps: existingTask?.steps,
        startedAt: event.startedAt ?? existingTask?.startedAt ?? ts,
        ...taskSnapshotMetadata(existingTask),
        ...taskSnapshotMetadata(event.task),
      };

      const block: TaskBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "task",
        task,
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        taskBlockIdByTaskId: {
          ...prev.taskBlockIdByTaskId,
          [event.taskId]: id,
        },
      };
    }
    case "task_updated": {
      const id =
        event.blockId ??
        prev.taskBlockIdByTaskId[event.taskId] ??
        `task-${event.taskId}`;
      const existing = prev.blocksById[id];

      if (existing && existing.kind === "task") {
        let nextOutput = existing.task.output;
        if (event.output !== undefined) {
          nextOutput = event.output;
        } else if (event.outputDelta !== undefined) {
          nextOutput = (existing.task.output ?? "") + event.outputDelta;
        }

        const updatedTask: BackgroundTask = {
          ...existing.task,
          status: event.status ?? existing.task.status,
          title: event.title ?? existing.task.title,
          role: event.role ?? existing.task.role,
          model: event.model ?? existing.task.model,
          liveActivity:
            event.liveActivity !== undefined
              ? event.liveActivity
              : existing.task.liveActivity,
          output: nextOutput,
          steps: mergeTaskSteps(existing.task.steps, event.step, event.steps),
          ...taskSnapshotMetadata(event.task),
        };

        const updatedBlock: TaskBlock = {
          ...existing,
          task: updatedTask,
          updatedAt: ts,
        };

        return {
          ...prev,
          lastAppliedSeq: seq,
          blocksById: {
            ...prev.blocksById,
            [existing.id]: updatedBlock,
          },
        };
      }

      // Tolerate task_updated arriving before task_started
      const block: TaskBlock = {
        id,
        turnId: event.turnId,
        seq,
        kind: "task",
        task: {
          taskId: event.taskId,
          kind: "subagent",
          title: event.title ?? event.taskId,
          role: event.role,
          model: event.model,
          status: event.status ?? "running",
          liveActivity: event.liveActivity,
          output: event.output ?? event.outputDelta,
          steps: mergeTaskSteps(undefined, event.step, event.steps),
          startedAt: ts,
        },
        createdAt: ts,
        updatedAt: ts,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...prev.blocksById,
          [id]: block,
        },
        blockOrder: [...prev.blockOrder, id],
        taskBlockIdByTaskId: {
          ...prev.taskBlockIdByTaskId,
          [event.taskId]: id,
        },
      };
    }
    case "task_completed": {
      const id =
        event.blockId ??
        prev.taskBlockIdByTaskId[event.taskId] ??
        `task-${event.taskId}`;
      const existing = prev.blocksById[id];
      const completedAt = event.completedAt ?? ts;
      const nextStatus = event.status ?? (event.error ? "error" : "completed");

      if (existing && existing.kind === "task") {
        const updatedTask: BackgroundTask = {
          ...existing.task,
          status: nextStatus,
          liveActivity:
            event.liveActivity !== undefined
              ? event.liveActivity
              : existing.task.liveActivity,
          output:
            event.output !== undefined ? event.output : existing.task.output,
          error: event.error ?? existing.task.error,
          exitCode:
            event.exitCode !== undefined
              ? event.exitCode
              : existing.task.exitCode,
          completedAt,
          durationMs:
            event.durationMs ??
            existing.task.durationMs ??
            computeDurationMs(existing.task.startedAt, completedAt),
          ...taskSnapshotMetadata(event.task),
        };

        const updatedBlock: TaskBlock = {
          ...existing,
          task: updatedTask,
          updatedAt: ts,
        };

        return {
          ...prev,
          lastAppliedSeq: seq,
          blocksById: {
            ...prev.blocksById,
            [existing.id]: updatedBlock,
          },
        };
      }

      const block: TaskBlock = {
        id,
        turnId: event.turnId,
        seq,
        kind: "task",
        task: {
          taskId: event.taskId,
          kind: "subagent",
          title: event.taskId,
          status: nextStatus,
          liveActivity: event.liveActivity,
          output: event.output,
          error: event.error,
          exitCode: event.exitCode,
          startedAt: ts,
          completedAt,
          durationMs: event.durationMs,
        },
        createdAt: ts,
        updatedAt: ts,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...prev.blocksById,
          [id]: block,
        },
        blockOrder: [...prev.blockOrder, id],
        taskBlockIdByTaskId: {
          ...prev.taskBlockIdByTaskId,
          [event.taskId]: id,
        },
      };
    }
  }
}
