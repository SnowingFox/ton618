import { ApiError } from "./http";
import type { Env } from "./types";

export interface SnapshotDeletion {
  snapshotId: string;
  /** True once Cloudflare reports the data gone (200, or 404 for an already deleted snapshot). */
  deleted: boolean;
  /** True when Cloudflare accepted the deletion and is finishing it in the background (202). */
  pending: boolean;
  bytesReclaimed?: number;
}

export function snapshotDeletionConfigured(env: Env): boolean {
  return Boolean(env.CF_API_TOKEN && env.CF_ACCOUNT_ID);
}

/**
 * Deletes a container snapshot through the Cloudflare REST API. The Worker runtime API has no
 * delete method, so this needs CF_API_TOKEN (Containers Write) and CF_ACCOUNT_ID.
 */
export async function deleteSnapshot(env: Env, snapshotId: string, fetchImpl: typeof fetch = fetch): Promise<SnapshotDeletion> {
  if (!snapshotDeletionConfigured(env)) {
    throw new ApiError(
      501,
      "snapshot_deletion_unavailable",
      "snapshot deletion needs the CF_API_TOKEN secret (Containers Write) and the CF_ACCOUNT_ID variable on the machines worker; without them snapshots expire 30 days after their last restore",
    );
  }
  const url = new URL(
    `https://api.cloudflare.com/client/v4/accounts/${encodeURIComponent(env.CF_ACCOUNT_ID ?? "")}/containers/snapshots/${encodeURIComponent(snapshotId)}`,
  );
  if (env.CF_SNAPSHOT_JURISDICTION) url.searchParams.set("jurisdiction", env.CF_SNAPSHOT_JURISDICTION);
  const res = await fetchImpl(url.toString(), {
    method: "DELETE",
    headers: { authorization: `Bearer ${env.CF_API_TOKEN}` },
  });
  const body = (await res.json().catch(() => null)) as CloudflareEnvelope | null;
  if (res.status === 200 || res.status === 202) {
    const out: SnapshotDeletion = { snapshotId, deleted: res.status === 200, pending: res.status === 202 };
    const reclaimed = body?.result?.bytes_reclaimed;
    if (typeof reclaimed === "number") out.bytesReclaimed = reclaimed;
    return out;
  }
  if (res.status === 404) {
    return { snapshotId, deleted: true, pending: false };
  }
  const first = body?.errors?.[0];
  const detail = first?.message ?? `HTTP ${res.status}`;
  if (res.status === 409) {
    const code = typeof first?.code === "string" ? first.code.toLowerCase() : "snapshot_conflict";
    throw new ApiError(409, code, `Cloudflare refused to delete snapshot ${snapshotId}: ${detail}`);
  }
  if (res.status === 401 || res.status === 403) {
    throw new ApiError(502, "cloudflare_auth", `Cloudflare rejected CF_API_TOKEN (needs Containers Write): ${detail}`);
  }
  if (res.status === 429) {
    throw new ApiError(429, "rate_limited", `Cloudflare rate-limited snapshot deletion: ${detail}`);
  }
  throw new ApiError(502, "cloudflare_error", `Cloudflare snapshot deletion failed: ${detail}`);
}

interface CloudflareEnvelope {
  success?: boolean;
  errors?: { code?: number | string; message?: string }[];
  result?: { id?: string; bytes_reclaimed?: number };
}
