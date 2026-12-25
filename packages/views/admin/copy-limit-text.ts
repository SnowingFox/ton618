import type { CloudCopyLimit } from "@ton618/core";
import { formatDuration } from "@ton618/ui";

/** What an operator reads about a limit for copies of files that is reached (TON-362). People never read about it. */
export function copyLimitText(limit: CloudCopyLimit): string {
  const { serviceName: service } = limit;
  switch (limit.reason) {
    case "balance":
      return `${service} makes no copies of files, because its balance is low.`;
    case "service_day": {
      const all = limit.limitSeconds ? ` (${formatDuration(limit.limitSeconds * 1000)})` : "";
      return `${service} has used up its time for copies of files in the last 24 hours${all}.`;
    }
    case "sandbox_day":
      return limit.sandboxes === 1
        ? `1 sandbox on ${service} gets no more copies of its files today.`
        : `${limit.sandboxes ?? "Some"} sandboxes on ${service} get no more copies of their files today.`;
    default:
      return `${service} makes no copies of files now.`;
  }
}
