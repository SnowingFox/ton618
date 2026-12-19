import type { AdminStorageStatus, StorageHealthSummary } from "@ton618/core";

/** Human-readable provider label for Settings Diagnostics and Admin views. */
export function formatStorageProvider(provider?: string, driver?: string): string {
  const p = (provider ?? "").trim().toLowerCase();
  const d = (driver ?? "").trim().toLowerCase();
  switch (p) {
    case "r2":
      return "Cloudflare R2";
    case "s3":
      return "AWS S3";
    case "s3-compatible":
      return "S3-compatible";
    case "local":
      return "Local filesystem";
  }
  if (d === "s3") return "S3-compatible";
  if (d === "local") return "Local filesystem";
  return p || d || "Local filesystem";
}

/** Concise target description for admins (bucket/prefix + region for S3/R2, root path for local). */
export function formatStorageTarget(status?: AdminStorageStatus | null): string {
  if (!status || !status.configured) return "";
  if (status.driver === "s3") {
    const parts: string[] = [];
    if (status.bucket) {
      parts.push(status.prefix ? `${status.bucket}/${status.prefix}` : status.bucket);
    }
    if (status.region) {
      parts.push(status.region);
    }
    return parts.join(" · ");
  }
  return status.root ?? "";
}

/** Picks the richest storage snapshot available (admin detail when permitted, else /api/health summary). */
export function resolveStorageDisplay(
  adminStatus?: AdminStorageStatus | null,
  healthStorage?: StorageHealthSummary | null,
): {
  known: boolean;
  ok: boolean;
  providerLabel: string;
  driver: string;
  target: string;
  latencyMs?: number;
  error?: string;
} {
  if (adminStatus && adminStatus.configured) {
    return {
      known: true,
      ok: adminStatus.ok,
      providerLabel: formatStorageProvider(adminStatus.provider, adminStatus.driver),
      driver: adminStatus.driver,
      target: formatStorageTarget(adminStatus),
      latencyMs: adminStatus.latencyMs,
      error: adminStatus.error,
    };
  }
  if (healthStorage) {
    return {
      known: true,
      ok: healthStorage.ok,
      providerLabel: formatStorageProvider(healthStorage.provider, healthStorage.driver),
      driver: healthStorage.driver,
      target: "",
      latencyMs: healthStorage.latencyMs,
      error: healthStorage.error,
    };
  }
  return {
    known: false,
    ok: false,
    providerLabel: "Not configured",
    driver: "",
    target: "",
  };
}
