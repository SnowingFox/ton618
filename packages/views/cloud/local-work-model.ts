import type { Project, ProjectLocalWork } from "@ton618/core";

// Home, New thread and New workstream offer the same thing in the same words (TON-372).

export interface LocalWorkView {
  /** What the switch brings, or why there is nothing to switch. */
  title: string;
  detail?: string;
  canBring: boolean;
}

/** A project that has a folder on a device. Only for those is the device asked. */
export function hasDeviceFolder(project: Pick<Project, "cwd" | "targetId"> | null | undefined): boolean {
  return Boolean(project?.cwd?.trim() && project.targetId?.trim());
}

const count = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;

/** Null: there is no folder this person may read, so nothing is offered. */
export function localWorkView(work: ProjectLocalWork | undefined, failed = false): LocalWorkView | null {
  if (!work) return failed ? { title: "Couldn't check for local work", canBring: false } : null;
  if (!work.deviceId) return null;
  const device = work.deviceName?.trim() || "your device";
  if (!work.online) return { title: `${device} is offline`, detail: "Its local work stays there", canBring: false };
  if (work.mode === "folder") {
    return { title: `Copy the folder from ${device}`, detail: "Ignored and secret files stay there", canBring: true };
  }
  if (work.refused) return { title: `Local work on ${device} can't come along`, detail: work.refused, canBring: false };
  const secrets = work.changes?.secrets ?? 0;
  const large = work.changes?.skipped?.length ?? 0;
  const left = [
    secrets > 0 ? count(secrets, "secret file") : "",
    large > 0 ? count(large, "large file") : "",
  ].filter(Boolean);
  if (work.empty) {
    return {
      title: `No unpushed work on ${device}`,
      ...(left.length ? { detail: `${left.join(" and ")} would stay there` } : {}),
      canBring: false,
    };
  }
  const title = `Bring local work from ${device}`;
  if (!work.changes) return { title, detail: "The changes couldn't be counted", canBring: true };
  const { commits = 0, files } = work.changes;
  const what = [
    work.branch ?? "",
    commits > 0 ? count(commits, "unpushed commit") : "",
    files > 0 ? count(files, "changed file") : "",
  ].filter(Boolean);
  const stays = ["ignored", ...left].join(", ").replace(/^ignored$/, "ignored files").replace(/^ignored, /, "ignored files, ");
  return { title, detail: `${what.join(" · ")}. Stays there: ${stays}`, canBring: true };
}
