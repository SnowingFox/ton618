import type { ThreadCloudChanges } from "@ton618/core";

// What a thread says about local work that it brought into the cloud (TON-372).

/** One line under the sandbox: saved, or why not. Null for a thread that brought nothing. */
export function carriedWorkLine(changes: ThreadCloudChanges | undefined, ago: (iso: string) => string): string | null {
  if (!changes?.carried) return null;
  if (changes.notSaved) return `Newest work not saved: ${changes.notSaved}`;
  return changes.savedAt ? `Work saved ${ago(changes.savedAt)}` : null;
}

/** What "Continue on a device" does with the work, said before the person picks one. */
export function moveToDeviceText(changes: ThreadCloudChanges | undefined, isFolderProject: boolean): string {
  if (isFolderProject) {
    return "The next message runs on the device. Cloud changes apply back to your folder (conflicts are saved as .cloud files), then the sandbox ends.";
  }
  if (!changes?.carried) return "The next message runs on the device. Uncommitted work is saved before the sandbox ends.";
  const from = changes.sourceDeviceName?.trim() || "your device";
  return `The next message runs on the device. The work goes back into the folder it left on ${from}, or into a new worktree when that has changed since. Nothing there is overwritten.`;
}
