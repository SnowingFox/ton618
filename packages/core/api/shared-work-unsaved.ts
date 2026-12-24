import type { CloudThreadRef } from "../protocol/cloud";
import { Ton618ApiError } from "./client-transport";

/** Work that is only in a sandbox which several threads share. */
export interface SharedWorkUnsaved {
  sandboxId: string;
  /** The threads with such work that the reader may open. */
  threads: CloudThreadRef[];
  /** How many more. */
  hidden: number;
  /** The server's sentence about it. */
  message: string;
}

/** What a refused deletion says about unsaved work in a shared sandbox (`shared_sandbox_unsaved`), or null for any other error. */
export function sharedWorkUnsaved(error: unknown): SharedWorkUnsaved | null {
  if (!(error instanceof Ton618ApiError) || error.code !== "shared_sandbox_unsaved") return null;
  const about = (error.details as { details?: { sandbox?: string; threads?: CloudThreadRef[]; hidden?: number } } | undefined)?.details;
  if (!about?.sandbox) return null;
  return { sandboxId: about.sandbox, threads: about.threads ?? [], hidden: about.hidden ?? 0, message: error.message };
}
