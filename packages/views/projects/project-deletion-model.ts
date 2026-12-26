import type { ProjectDeletion } from "@ton618/core";

const count = (n: number, one: string): string => `${n} ${one}${n === 1 ? "" : "s"}`;

/** What the question before a deletion says. Without an answer from the server it names everything that can be in a project. */
export function whatGoesWithProject(deletion: ProjectDeletion | undefined): string {
  if (!deletion?.allowed) {
    return "Its issues, automations and settings are deleted for everyone. Its threads stay, without a project, and their cloud sandboxes are paused and kept for some days. Files on computers stay.";
  }
  const { threads, issues, automations } = deletion;
  const gone = [issues && count(issues, "issue"), automations && count(automations, "automation")].filter(Boolean);
  const deleted = gone.length
    ? `Its settings${gone.length > 1 ? "," : " and"} ${gone.join(" and ")} are deleted for everyone.`
    : "Its settings are deleted for everyone. It has no issues or automations.";
  const kept = threads === 0 ? "" : threads === 1
    ? " Its thread stays, without a project, and a cloud sandbox of it is paused and kept for some days."
    : ` Its ${threads} threads stay, without a project, and their cloud sandboxes are paused and kept for some days.`;
  return `${deleted}${kept} Files on computers stay.`;
}
