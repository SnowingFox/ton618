import type { CloudSandbox } from "@ton618/core";

/** How long before its date a sandbox says what is only in it. The server only counts a look at files that are never saved from then on. */
const WARN_BEFORE_MS = 72 * 3_600_000;

type Saved = Pick<CloudSandbox, "state" | "stateReason" | "keepUntil" | "pushed" | "files" | "filesCount" | "saveReason" | "error" | "unavailable">;

/** Work that is only in a sandbox, as the one line about it says it (TON-639). */
export interface WorkLine {
  text: string;
  /** Why, and until when it is safe there. */
  hint: string;
  /** What its person can press. Left out when nothing they press can save it. */
  action?: "Save" | "Try again";
}

/**
 * The one line about work that is only in this sandbox, null when there is none. Everything pushed says nothing until its date.
 * A person has to see this line, and 72 hours have to pass, before the server deletes such work (useReportSeen).
 * asked: they pressed Save and it failed. That moved the date, but the question is still open.
 */
export function workLine(sandbox: Saved | null | undefined, now = Date.now(), asked = false): WorkLine | null {
  if (!sandbox || !["running", "pausing", "paused", "resuming"].includes(sandbox.state)) return null;
  const { stateReason, pushed, files = [], keepUntil } = sandbox;
  const waits = stateReason === "waits_for_person";
  if (!waits && stateReason !== "not_pushed" && stateReason !== "left_out") return null;
  const near = Date.parse(keepUntil ?? "") - now <= WARN_BEFORE_MS;
  const until = keptUntil(keepUntil);
  const past = Date.parse(keepUntil ?? "") <= now;
  const line = (text: string, reason: string, action?: WorkLine["action"]): WorkLine => ({
    text: near ? `${text} ${past || !until ? "It can be deleted soon." : `It can be deleted from ${until}.`}` : text,
    hint: [reason && sentence(reason), !near && until && `The sandbox is kept at least until ${until}.`, "A message in this thread keeps it longer."].filter(Boolean).join(" "),
    action: sandbox.unavailable ? undefined : action, // nothing can be pushed while its service is away
  });
  if (stateReason === "left_out" || (waits && pushed === "all")) {
    // Nobody has asked the remote since, so before such a sandbox ends its person sees a line all the same, but only once its date is over.
    if (waits && files.length === 0) return past || asked ? line("Can't tell if everything is still pushed.", sandbox.saveReason ?? "", "Save") : null;
    if (!near) return null;
    // A sandbox from before the update has the names in its error. Readers other than its person have none.
    const names = files.length > 0 ? fileNames(files, sandbox.filesCount) : stateReason === "left_out" ? namesIn(sandbox.error) : "";
    return line(names ? `Only here: ${names}.` : "Some files are only here.", "ton618 never pushes files like these.");
  }
  if (!waits) return line("Couldn't push the work in this sandbox.", sandbox.saveReason || sandbox.error || "", "Try again"); // a push from before the update has only the error
  return line(pushed === "not" ? "Work in this sandbox isn't pushed." : "Can't tell if everything is pushed.", sandbox.saveReason ?? "", "Save");
}

/** What Cloud history says about the work of a sandbox that has ended, null when nothing was left in it. */
export function endedWorkLine(sandbox: Pick<CloudSandbox, "stateReason" | "pushed" | "files" | "filesCount" | "saveReason" | "error">): Omit<WorkLine, "action"> | null {
  const { stateReason, pushed, files = [], filesCount, error, saveReason } = sandbox;
  if (stateReason === "left_out" || (stateReason === "waits_for_person" && pushed === "all")) {
    const names = files.length > 0 ? fileNames(files, filesCount) : stateReason === "left_out" ? namesIn(error) : "";
    if (!names && stateReason !== "left_out") return null;
    return { text: names ? `It ended with files that are never pushed: ${names}.` : "It ended with files that are never pushed.", hint: "" };
  }
  if (stateReason !== "not_pushed" && stateReason !== "waits_for_person") return null;
  const why = saveReason || error || "";
  return { text: stateReason === "waits_for_person" && pushed !== "not" ? "It ended, and nobody could tell if everything was pushed." : "It ended with work that wasn't pushed.", hint: why && sentence(why) };
}

/** The names in the error of a sandbox from before the update: "Not saved: .env and 2 more". */
function namesIn(error = ""): string {
  return error.replace(/^Not saved: /, "");
}

function fileNames(files: readonly string[], count = files.length): string {
  const more = count - Math.min(files.length, 3);
  return `${files.slice(0, 3).join(", ")}${more > 0 ? ` and ${more} more` : ""}`;
}

/** Why the copy that goes back to a device isn't up to date, and what helps. A message doesn't make a folder smaller. */
export function copyHint(reason = ""): string {
  return `${sentence(reason)} ${/^Folder (has|is) /.test(reason) ? "It is saved again once the folder is smaller." : "A message in this thread saves it again."}`;
}

function sentence(line: string): string {
  const text = line.trim();
  const first = text.startsWith("ton618") ? "t" : text.charAt(0).toUpperCase();
  return `${first}${text.slice(1)}${/[.!?…]$/.test(text) ? "" : "."}`;
}

/** "Dec 29, 14:02" in the reader's time zone. */
export function keptUntil(iso: string | undefined): string {
  const at = new Date(iso ?? "");
  if (Number.isNaN(at.getTime())) return "";
  const day = at.toLocaleDateString("en-US", { month: "short", day: "numeric" });
  return `${day}, ${at.toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })}`;
}
