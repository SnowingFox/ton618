/** Saving and restoring a sandbox's files (TON-362): timeline rows and wording. */

export interface CloudFilesRow {
  label: string;
  detail?: string;
  tone: "default" | "muted" | "error";
}

const str = (d: Record<string, unknown> | undefined, key: string): string | undefined => {
  const v = d?.[key];
  return typeof v === "string" && v.trim() ? v.trim() : undefined;
};
const num = (d: Record<string, unknown> | undefined, key: string): number | undefined => {
  const v = d?.[key];
  return typeof v === "number" && v > 0 ? v : undefined;
};
const join = (...parts: (string | undefined)[]) => parts.filter(Boolean).join(" · ") || undefined;
const count = (n: number | undefined, noun: string) => (n ? `${n} ${noun}${n === 1 ? "" : "s"}` : undefined);

/** The timeline row of a files event, or null for any other event. */
export function cloudFilesRow(
  type: string,
  data: Record<string, unknown> | undefined,
  byYou: string | undefined,
): CloudFilesRow | null {
  const secrets = count(num(data, "secrets"), "secret file");
  const leftOut = secrets && `${secrets} left out`;
  switch (type) {
    case "wip_pushed":
    case "work_saved": {
      const branch = str(data, "branch");
      const commit = str(data, "commit");
      return {
        label: "Saved work",
        detail: join(
          branch && commit ? `${branch} @ ${commit.slice(0, 7)}` : branch || commit,
          count(num(data, "files"), "file"),
          leftOut,
        ),
        tone: "default",
      };
    }
    case "nothing_to_save":
      return { label: "Nothing to save", detail: leftOut, tone: "muted" };
    case "wip_failed":
      return { label: "Couldn't save work", detail: join(str(data, "branch"), str(data, "error")), tone: "error" };
    case "work_discarded":
      return { label: "Deleted without saving", detail: byYou, tone: "default" };
    case "files_restored":
      return { label: "Files restored", detail: str(data, "detail"), tone: "default" };
    case "restore_failed":
      return { label: "Couldn't restore files", detail: str(data, "error"), tone: "error" };
  }
  return null;
}

/** "Dec 29, 14:02": until when a paused sandbox is kept. */
export function formatKeptUntil(iso: string | undefined): string {
  const ms = iso ? Date.parse(iso) : NaN;
  if (!Number.isFinite(ms)) return "";
  const d = new Date(ms);
  return `${d.toLocaleDateString("en-US", { month: "short", day: "numeric" })}, ${d.toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit", hour12: false })}`;
}

/** Files that are only in the sandbox stopped what was asked: the server's own reason. */
export function notSavedError(err: unknown): string | null {
  const e = err as { code?: string; message?: string } | null;
  return e?.code === "cloud_work_not_saved" ? e.message || "Couldn't save the sandbox's files." : null;
}
