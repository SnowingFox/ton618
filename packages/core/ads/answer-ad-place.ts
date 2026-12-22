import type { AuthMe } from "../protocol/auth";
import type { TurnRecord } from "../protocol/targets";
import type { ThreadDetail } from "../protocol/thread-detail";

export interface AnswerAdPlace {
  /** The signed-in person, undefined while loading. */
  viewer: Pick<AuthMe, "kind" | "userId"> | undefined;
  /** The thread as the server sent it, undefined while loading. */
  detail: Pick<ThreadDetail, "thread" | "onlyViewer"> | undefined;
  /** The thread's newest turn. */
  turn: Pick<TurnRecord, "id" | "status" | "source"> | undefined;
  /** Some turn in the thread is running. */
  busy: boolean;
}

/**
 * Whether an ad may stand under the newest answer. Only for a person alone with their own work: a
 * thread they created that nobody else can see now (the server decides that), under a finished
 * answer to a message they sent from this tab. Anything unknown is a no; who may write in the
 * thread plays no part.
 */
export function mayShowAnswerAd({ viewer, detail, turn, busy }: AnswerAdPlace, isOwnTurn: (turnId: string, userId: string) => boolean): boolean {
  if (busy || !viewer?.userId || !detail?.onlyViewer || !turn) return false;
  if (viewer.kind !== "user" && viewer.kind !== "local_owner") return false;
  const { thread } = detail;
  // The answer may be a moment old: what the thread itself says about sharing still counts.
  if (thread.createdByUserId !== viewer.userId || (thread.editorUserIds?.length ?? 0) > 0) return false;
  // Captains and workstreams, their crew, chat integrations and side threads
  if (thread.isCaptain || thread.captainId || thread.integrationBotId || thread.originThreadId || thread.parentThreadId) return false;
  return turn.status === "completed" && !turn.source && isOwnTurn(turn.id, viewer.userId);
}
