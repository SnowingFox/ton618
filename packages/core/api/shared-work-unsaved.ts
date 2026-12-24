import { Ton618ApiError } from "./client-transport";

/**
 * Work that is only in a sandbox which several threads share. The server's answer also names the threads that the person could
 * open then. They are left out here: this can be shown later, when the person may no longer read one of them.
 */
export interface SharedWorkUnsaved {
  sandboxId: string;
  /** How many threads have such work. */
  threads: number;
  /** The ids of those that the person could open. */
  threadIds: string[];
}

/** What a refused deletion says about unsaved work in a shared sandbox (`shared_sandbox_unsaved`), or null for any other error. */
export function sharedWorkUnsaved(error: unknown): SharedWorkUnsaved | null {
  if (!(error instanceof Ton618ApiError) || error.code !== "shared_sandbox_unsaved") return null;
  const about = (error.details as { details?: { sandbox?: string; threads?: { id: string }[]; hidden?: number } } | undefined)?.details;
  if (!about?.sandbox) return null;
  const threadIds = (about.threads ?? []).map((t) => t.id);
  return { sandboxId: about.sandbox, threads: Math.max(1, threadIds.length + (about.hidden ?? 0)), threadIds };
}
