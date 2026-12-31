import { keptInPulls, type CloudSandboxEvent } from "@ton618/core";

/** The timeline line for work saved before a sandbox ended. Secret files are never saved: it names them. */
export function savedWorkLine(e: Pick<CloudSandboxEvent, "type" | "data">): { label: string; detail?: string; tone: "default" | "error" } {
  const text = (key: string) => {
    const v = e.data?.[key];
    return typeof v === "string" ? v.trim() : "";
  };
  const line = (...parts: string[]) => parts.filter(Boolean).join(" · ") || undefined;
  const branch = text("branch");
  const commit = text("commit");
  const saved = branch && commit ? `${branch} @ ${commit.slice(0, 7)}` : branch || commit;
  if (e.type === "wip_failed") {
    return { label: commit ? "Not everything is saved" : "Couldn't save work", detail: line(saved, text("error")), tone: "error" };
  }
  return { label: "Saved work", detail: line(saved, keptInPulls(e.data?.pulls), notSaved(e.data)), tone: "default" };
}

/** "not saved: .env, config/id_rsa and 3 more", or "" when everything was saved. */
function notSaved(data: Record<string, unknown> | undefined): string {
  const names = Array.isArray(data?.not_saved) ? data.not_saved.filter((n): n is string => typeof n === "string") : [];
  if (names.length === 0) return "";
  const count = typeof data?.not_saved_count === "number" ? data.not_saved_count : names.length;
  const shown = names.slice(0, 3);
  const more = count - shown.length;
  return `not saved: ${shown.join(", ")}${more > 0 ? ` and ${more} more` : ""}`;
}
