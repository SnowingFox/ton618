import type { Project, ProjectLocalWork } from "@ton618/core";

// Home, New thread and New workstream offer the same thing in the same words (TON-372).

/** What the machine menu and its tooltip say. */
export interface LocalWorkView {
  /** Unpushed commits and changed files. Undefined: the device didn't count them, or it is a whole folder. */
  count?: number;
  device: string;
  comes: string;
  stays: string;
}

/** A project that has a folder on a device. Only for those is the device asked. */
export function hasDeviceFolder(project: Pick<Project, "cwd" | "targetId"> | null | undefined): boolean {
  return Boolean(project?.cwd?.trim() && project.targetId?.trim());
}

const count = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;

/** Null: nothing can come along, whatever the reason, and then nothing is shown (TON-533, the owner). */
export function localWorkView(work: ProjectLocalWork | undefined): LocalWorkView | null {
  if (!work?.deviceId || !work.online || work.needsUpdate || work.refused) return null;
  const device = work.deviceName?.trim() || "your device";
  // Secret files are known by their names, so nothing is promised about what is written in the others.
  if (work.mode === "folder") return { device, comes: "The whole folder", stays: "Ignored files, files with secret names, very large files" };
  if (work.empty) return null;
  if (!work.changes) return { device, comes: "Changes that couldn't be counted", stays: "Ignored files" };
  const { commits = 0, files, secrets = 0, skipped = [] } = work.changes;
  return {
    count: commits + files,
    device,
    comes: [work.branch, commits > 0 && count(commits, "unpushed commit"), files > 0 && count(files, "changed file")].filter(Boolean).join(" · "),
    stays: ["Ignored files", secrets > 0 && count(secrets, "secret file"), skipped.length > 0 && count(skipped.length, "large file")].filter(Boolean).join(", "),
  };
}
