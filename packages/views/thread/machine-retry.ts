/**
 * Retrying a turn whose cloud sandbox failed (disconnected, unreachable, crashed): the turn is
 * replayed through the edit-turn API with its original message, attachments and settings.
 */
import type { EditTurnInput, TurnAttachment, TurnRecord } from "@ton618/core";

/** Machine failure codes the failure card offers "Retry" for. */
export const RETRYABLE_MACHINE_FAILURES: ReadonlySet<string> = new Set([
  "machine_disconnected",
  "machine_unavailable",
  "machine_error",
  "machine_crash_loop",
]);

const PLAN_PREFIX_RE = /^\s*\/plan\b\s*/i;

/**
 * Whether the failure card for `code` shows "Retry". Only the thread's latest turn can be
 * replayed (editing an older one would drop the turns after it), and not while another turn
 * runs. Credits and capacity failures have their own actions.
 */
export function canRetryMachineFailure(
  code: string | undefined,
  opts: { isLatestTurn: boolean; threadBusy: boolean },
): boolean {
  const normalized = code?.trim().toLowerCase();
  if (!normalized || !RETRYABLE_MACHINE_FAILURES.has(normalized)) return false;
  return opts.isLatestTurn && !opts.threadBusy;
}

/**
 * The edit-turn input that replays `turn` as it was sent: the same message (without the
 * `/plan` prefix plan turns store), its attachments (stored images and files by reference,
 * without re-uploading their data) and its harness, model, route and modes.
 */
export function buildMachineRetryInput(
  turn: Pick<
    TurnRecord,
    | "userMessage"
    | "attachments"
    | "harness"
    | "modelKey"
    | "routeId"
    | "effort"
    | "fastMode"
    | "planMode"
    | "permissionMode"
  >,
): EditTurnInput {
  const message = turn.planMode
    ? turn.userMessage.replace(PLAN_PREFIX_RE, "")
    : turn.userMessage;
  const attachments: TurnAttachment[] = (turn.attachments ?? []).map((att) =>
    att.kind === "image" || att.kind === "file"
      ? {
          id: att.id,
          kind: att.kind,
          name: att.name,
          mimeType: att.mimeType,
          size: att.size,
          path: att.path,
        }
      : att,
  );
  const input: EditTurnInput = {
    message,
    attachments,
    harness: turn.harness,
    modelKey: turn.modelKey,
    routeId: turn.routeId,
  };
  if (turn.effort) input.effort = turn.effort;
  if (turn.fastMode !== undefined) input.fastMode = turn.fastMode;
  if (turn.planMode !== undefined) input.planMode = turn.planMode;
  if (turn.permissionMode) input.permissionMode = turn.permissionMode;
  return input;
}
