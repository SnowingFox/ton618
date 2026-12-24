import type { CloudDiskUse } from "../protocol/cloud";
import { Ton618ApiError } from "./client-transport";

/**
 * The used disks that a refused deletion would take along (`sandbox_has_work`), or null for any other error. Sending
 * exactly these back is the person's decision about them.
 */
export function disksInUse(error: unknown): CloudDiskUse[] | null {
  if (!(error instanceof Ton618ApiError) || error.code !== "sandbox_has_work") return null;
  const body = error.details as { details?: { disks?: CloudDiskUse[] } } | undefined;
  return body?.details?.disks ?? [];
}

/** What the person decided about the cloud sandboxes of what they delete. */
export interface DeletionChoice {
  /** The used sandboxes that go with it: exactly those that the refusal named. */
  disks?: CloudDiskUse[];
  /** Work in a sandbox that several threads share is saved first, for this deletion (TON-430). */
  save?: boolean;
}

/** `?disks=<sandbox id>:<use>:<failure>,…&save=1` of a confirmed deletion. */
export function deletionQuery({ disks, save }: DeletionChoice = {}): Record<string, string> | undefined {
  const query = {
    ...(disks?.length ? { disks: disks.map((d) => `${d.id}:${d.use}:${d.failure ?? 0}`).join(",") } : {}),
    ...(save ? { save: "1" } : {}),
  };
  return Object.keys(query).length > 0 ? query : undefined;
}
