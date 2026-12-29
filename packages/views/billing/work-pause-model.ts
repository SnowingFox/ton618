import type { WorkPause } from "@ton618/core";

const WHY: Record<WorkPause["code"], string> = {
  out_of_credits: "Paused, no credits",
  member_cap: "Paused, a personal spending cap is reached",
  organization_cap: "Paused, the workspace's spending cap is reached",
};

/** Why work waits, short. A code from a newer server falls back to its own sentence. */
export function pauseText(pause: WorkPause): string {
  return WHY[pause.code] ?? pause.message;
}

/** When it goes on, and who can change that. */
export function pauseHint(pause: WorkPause): string {
  const day = pause.resetsAt ? new Date(pause.resetsAt).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" }) : undefined;
  const change = pause.code === "out_of_credits" ? "a top-up" : "a higher cap";
  const names = (pause.raisedBy ?? []).map((p) => p.name).filter(Boolean);
  const who = names.length === 0 ? "" : ` ${listed(names)} can ${pause.code === "out_of_credits" ? "add credits" : "raise it"}.`;
  return `It goes on by itself after ${change}${day ? `, or on ${day}` : ""}.${who}`;
}

/** "Ada", "Ada or Bo", "Ada, Bo or Cy" */
export function listed(names: readonly string[]): string {
  return names.length < 2 ? (names[0] ?? "") : `${names.slice(0, -1).join(", ")} or ${names.at(-1)}`;
}
