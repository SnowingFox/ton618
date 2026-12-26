import type { ThreadCloudChanges } from "@ton618/core";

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
  return `The next message runs on the device you pick. The work goes into a new worktree there. Your folder on ${from} stays as it is.`;
}

/** A thread that was started without its project's code never works in the project's folder. */
export const staysInCloud = (changes: ThreadCloudChanges | undefined): boolean => changes?.mode === "empty";
