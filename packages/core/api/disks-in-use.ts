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

/** `?disks=<ref>:<use>,…` of a confirmed deletion. */
export function disksQuery(disks: readonly CloudDiskUse[] | undefined): { disks: string } | undefined {
  return disks?.length ? { disks: disks.map((d) => `${d.ref}:${d.use}`).join(",") } : undefined;
}
