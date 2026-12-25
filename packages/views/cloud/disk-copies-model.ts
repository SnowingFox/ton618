import type { CloudDiskCopy, CloudSandboxEvent } from "@ton618/core";
import { formatBytes } from "./byte-size";

function moment(iso: string | undefined): string {
  const at = new Date(iso ?? "");
  if (Number.isNaN(at.getTime())) return "";
  const day = at.toLocaleDateString("en-US", { month: "short", day: "numeric" });
  return `${day}, ${at.toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })}`;
}

/** "a, b, c and 4 more" */
function some(names: readonly string[], count = names.length): string {
  const shown = names.slice(0, 3);
  const more = count - shown.length;
  return `${shown.join(", ")}${more > 0 ? ` and ${more} more` : ""}`;
}

/** What a person reads about one copy. It says "kept until", never "backup": there is only this one. */
export function copyLines(copy: CloudDiskCopy): { title: string; state?: string; notes: string[] } {
  const notes: string[] = [];
  const missing = copy.notSaved ?? [];
  const emptied = copy.emptied ?? [];
  const doubts = copy.doubts ?? [];
  if (missing.length > 0) notes.push(`Not in it: ${some(missing, copy.notSavedCount)}`);
  if (emptied.length > 0) notes.push(`Every commit is in it, but not the content of ${some(emptied, copy.emptiedCount)}`);
  if (doubts.length > 0) notes.push(`Maybe not complete: ${some(doubts)}`);
  if (copy.threads.length > 1) notes.push(`Work of ${some(copy.threads.map((t) => t.code || t.title || "a thread"))}`);
  if (copy.keptUntil) notes.push(`Kept until ${moment(copy.keptUntil)}`);
  const state = missing.length + emptied.length > 0 ? "not complete" : copy.complete ? undefined : "maybe not complete";
  return { title: `/workspace as of ${moment(copy.at)}`, state, notes };
}

/** The timeline line for a copy of the files, or for one that could not be made. */
export function copyEventLine(e: Pick<CloudSandboxEvent, "type" | "data">): { label: string; detail?: string; tone: "default" | "muted" } {
  const d = e.data ?? {};
  if (e.type === "copy_failed") {
    return { label: "Couldn't copy its files", detail: typeof d.error === "string" ? d.error : undefined, tone: "muted" };
  }
  const list = (names: unknown, count: unknown) => {
    const said = Array.isArray(names) ? names.filter((n): n is string => typeof n === "string") : [];
    return said.length > 0 ? some(said, typeof count === "number" ? count : said.length) : "";
  };
  const missing = list(d.not_saved, d.not_saved_count);
  const emptied = list(d.emptied, d.emptied_count);
  const parts = [
    typeof d.bytes === "number" ? formatBytes(d.bytes) : "",
    missing || emptied ? "not complete" : d.complete === false ? "maybe not complete" : "",
    missing && `not in it: ${missing}`,
    emptied && `commits without the content of ${emptied}`,
  ];
  return { label: "Files copied", detail: parts.filter(Boolean).join(" · ") || undefined, tone: "default" };
}
