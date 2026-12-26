import type { Project, ThreadCloudChanges } from "@ton618/core";

// What a thread says about local work that it brought into the cloud (TON-372).

/** One line under the sandbox: saved, or why not. Null for a thread that brought nothing. */
export function carriedWorkLine(changes: ThreadCloudChanges | undefined, ago: (iso: string) => string): string | null {
  if (changes?.notSaved) return `Newest work not saved: ${changes.notSaved}`;
  if (!changes?.carried) return null;
  return changes.savedAt ? `Work saved ${ago(changes.savedAt)}` : null;
}

/** What "Continue on a device" does with the work, said before the person picks one. */
export function moveToDeviceText(changes: ThreadCloudChanges | undefined, isFolderProject: boolean): string {
  if (changes?.mode === "empty") {
    return "This thread was started without the code of its project, so it stays in the cloud. Start a new thread to work in the project's folder.";
  }
  if (changes?.notSaved) {
    return `The last save failed: ${changes.notSaved}. It is tried again now. If it still can't be saved, nothing goes to the device you pick, and the sandbox is kept.`;
  }
  if (isFolderProject) {
    return "The next message runs on the device. Cloud changes apply back to your folder (conflicts are saved as .cloud files), then the sandbox ends.";
  }
  if (!changes?.carried) return "The next message runs on the device. Uncommitted work is saved before the sandbox ends.";
  const from = changes.sourceDeviceName?.trim() || "your device";
  return `The next message runs on the device you pick. If nothing changed in your folder on ${from} and everything was saved, the work goes back into it. Otherwise it goes into a new worktree, and your folder stays as it is.`;
}

/** How the work goes back: a thread keeps its own way when its project gets or loses a Git address later (TON-368). */
export function returnsAsFolder(changes: ThreadCloudChanges | undefined, project: Pick<Project, "repoUrl"> | null | undefined): boolean {
  return changes?.mode ? changes.mode === "folder" : Boolean(project && !project.repoUrl?.trim());
}

/** Whether a thread can leave the cloud for a device. "stays": a person started it without its project's code. */
export type LeavingCloud = "allowed" | "pending" | "unknown" | "stays";

export function leavingCloud(onCloud: boolean, changes: ThreadCloudChanges | undefined, failed: boolean): LeavingCloud {
  if (!onCloud) return "allowed";
  if (changes) return changes.mode === "empty" ? "stays" : "allowed";
  return failed ? "unknown" : "pending";
}
