import type { ProjectDeletion } from "@ton618/core";
import { formatRetention } from "../cloud/cloud-model";

const count = (n: number, one: string): string => `${n} ${one}${n === 1 ? "" : "s"}`;

/** The row in the settings. */
export const DELETE_PROJECT_HINT = "Its issues, automations and settings are deleted for everyone. Threads and files on computers stay.";

/**
 * What the question before a deletion says. It always names everything that goes: more can be added while it is open. `now`
 * is the answer to a read that began with the question, and only adds numbers. `keptSeconds`: how long a paused cloud
 * sandbox is kept after its last use, undefined without Cloud.
 */
export function whatGoesWithProject(now: ProjectDeletion | undefined, keptSeconds: number | undefined): string {
  const numbers = now?.allowed ? [now.issues && count(now.issues, "issue"), now.automations && count(now.automations, "automation")].filter(Boolean) : [];
  const kept = formatRetention(keptSeconds);
  return [
    "Its issues, automations and settings are deleted for everyone, and so are copies of its files and cloud work on the server.",
    numbers.length > 0 && `Right now that includes ${numbers.join(" and ")}.`,
    "Threads, issues of a workstream and files on computers stay.",
    kept && `Cloud sandboxes of its threads are paused and kept at least ${kept} after their last use.`,
  ].filter(Boolean).join(" ");
}
