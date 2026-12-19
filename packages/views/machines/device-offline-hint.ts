import type { PairedDevice } from "@galaxia/core";
import { formatRelativeTimeAgo } from "../common/format";

/** A device must be offline this long before the row suggests how to bring it back. */
export const OFFLINE_HINT_AFTER_MS = 5 * 60 * 1000;

export interface DeviceOfflineHint {
  /** "2h ago" (empty when the server never saw it). */
  lastSeen: string;
  /** How to bring it back: "Open Galaxia" for a computer the desktop app runs, else the CLI. */
  fix: "Open Galaxia" | "galaxia-daemon start";
  /** After the state label: "last seen 2h ago · Open Galaxia on it". */
  detail: string;
  /** One quiet line: "Offline · last seen 2h ago · Open Galaxia on it". */
  text: string;
}

/**
 * TON-143: what an offline device row says once it has been offline for a while. Null while it
 * is online, revoked, or only just went offline (a restart or a network blip). Pool hosts are
 * always run by the CLI.
 */
export function deviceOfflineHint(
  device: Pick<PairedDevice, "online" | "lastSeenAt" | "runsAs" | "revokedAt" | "kind">,
  now: number = Date.now(),
): DeviceOfflineHint | null {
  if (device.online || device.revokedAt) return null;
  const seen = device.lastSeenAt ? Date.parse(device.lastSeenAt) : Number.NaN;
  if (!Number.isNaN(seen) && now - seen < OFFLINE_HINT_AFTER_MS) return null;
  const fix = device.runsAs === "desktop" && device.kind !== "pool" ? "Open Galaxia" : "galaxia-daemon start";
  const lastSeen = Number.isNaN(seen) ? "" : formatRelativeTimeAgo(device.lastSeenAt);
  const parts: string[] = [];
  if (lastSeen) parts.push(`last seen ${lastSeen}`);
  parts.push(fix === "Open Galaxia" ? "Open Galaxia on it" : "run galaxia-daemon start on it");
  const detail = parts.join(" · ");
  return { lastSeen, fix, detail, text: `Offline · ${detail}` };
}
