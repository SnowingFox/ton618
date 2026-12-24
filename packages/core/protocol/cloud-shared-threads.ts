import type { CloudThreadRef } from "./cloud";

/**
 * Threads that work in one sandbox (TON-430). Every field is left out when it was never shared. What a reader gets depends
 * on which threads they may open, so `cloud_sandbox.updated` never carries them.
 */
export interface CloudSharedThreads {
  /** The other threads that work there now and that the reader may open, in the order they joined. */
  sharedWith?: CloudThreadRef[];
  /** How many more work there now. */
  sharedHidden?: number;
  /** Nobody new may join, and the threads move out before their next turn. */
  sharedClosed?: boolean;
  /** They left, and their work is not proven saved. */
  leftUnsaved?: CloudThreadRef[];
  /** How many more of them, deleted threads too. */
  leftUnsavedHidden?: number;
  /** No thread uses it any more. It belongs only to its person. */
  noThread?: boolean;
}

export const SHARED_THREAD_FIELDS = ["sharedWith", "sharedHidden", "sharedClosed", "leftUnsaved", "leftUnsavedHidden", "noThread"] as const satisfies readonly (keyof CloudSharedThreads)[];

/** The threads of a sandbox as its record names them (`thread`), or as the memory list does (`threadId`, `threadTitle`). */
export type CloudSandboxThreads = CloudSharedThreads & { thread?: CloudThreadRef; threadId?: string; threadCode?: string; threadTitle?: string };

/** Other threads than the one it belongs to work there, or left work there. */
export function isSharedSandbox(sb: CloudSharedThreads): boolean {
  return Boolean(sb.sharedWith?.length || sb.sharedHidden || sb.leftUnsaved?.length || sb.leftUnsavedHidden);
}

/**
 * Whose work is in the sandbox too, for a person who is about to end it. `from`: the thread they look from, when that is
 * not the one the sandbox belongs to. "" when it was never shared.
 */
export function otherThreadsWork(sb: CloudSandboxThreads, from?: string): string {
  if (!isSharedSandbox(sb)) return "";
  const main = sb.thread ?? (sb.threadId ? { id: sb.threadId, code: sb.threadCode, title: sb.threadTitle } : undefined);
  const fromOther = Boolean(from) && from !== main?.id;
  const known = [...(fromOther && main ? [main] : []), ...(sb.sharedWith ?? []), ...(sb.leftUnsaved ?? [])].filter((t) => t.id !== from);
  const hidden = (sb.sharedHidden ?? 0) + (sb.leftUnsavedHidden ?? 0) + (fromOther && !main && !sb.noThread ? 1 : 0);
  const names = known.map((t) => (t.title ? `"${t.title}"` : t.code || "a thread without a name"));
  if (hidden > 0) names.push(`${hidden} ${names.length > 0 ? "more" : "other"} thread${hidden === 1 ? "" : "s"}`);
  if (names.length === 0) return "";
  const list = names.length === 1 ? names[0] : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
  return `It ${sb.noThread ? "holds" : "also holds"} work of ${list}.`;
}
