import type { CheckoutFix, Project, ProjectFolderCheck } from "@ton618/core";
import { detectGitHostFromUrl } from "./new-project-model";

// A project only one person sees (TON-369): its Git remote is missing or their account can't reach it.

/** It runs only on its device, and none of its files leave it, until its Git address is saved. */
export function isDeviceOnlyProject(project: Pick<Project, "onlyUserId" | "repoUrl"> | null | undefined): boolean {
  return Boolean(project?.onlyUserId && !project.repoUrl?.trim());
}

export const DEVICE_ONLY_HINT = "Only on its device";

/** Who sees a new thread: in a project of one person always that person alone. */
export function newThreadVisibility(
  project: Pick<Project, "onlyUserId"> | null | undefined,
  workspace: { allowPrivateThreads?: boolean; defaultThreadVisibility?: string } | undefined,
  choice: "workspace" | "private" | null,
): "workspace" | "private" {
  if (project?.onlyUserId) return "private";
  if (workspace?.allowPrivateThreads === false) return "workspace";
  return choice ?? (workspace?.defaultThreadVisibility === "private" ? "private" : "workspace");
}

export interface FolderAccessView {
  /** Undefined while the first check runs. */
  access?: string;
  runsOn?: string;
  /** Why it is only the person's, or why it can't be added. */
  reason?: string;
  fix?: CheckoutFix;
  canRecheck: boolean;
  onlyYou: boolean;
  /** Creating waits for the answer: nobody finds out afterwards that only they see the project. */
  canCreate: boolean;
}

/** What the New project dialog says about a folder before it is added. */
export function folderAccessView(input: {
  check?: ProjectFolderCheck;
  failed?: boolean;
  workspaceName?: string;
  cloudEnabled: boolean;
}): FolderAccessView {
  const { check, failed, workspaceName, cloudEnabled } = input;
  if (!check) {
    // The server decides again when the project is created, and says what it did.
    return failed
      ? { access: "Unknown", runsOn: "This device", reason: "The folder's Git remote couldn't be checked.", canRecheck: true, onlyYou: false, canCreate: true }
      : { canRecheck: false, onlyYou: false, canCreate: false };
  }
  if (!check.onlyYou) {
    return {
      access: workspaceName ? `Everyone at ${workspaceName}` : "Everyone in the workspace",
      runsOn: cloudEnabled ? "Devices and the cloud" : "Devices",
      canRecheck: false,
      onlyYou: false,
      canCreate: true,
    };
  }
  const { status, message, fix } = check.check;
  // A silent host says nothing about the person's access, so this must not sound like it.
  const silent = status === "no_answer";
  const host = detectGitHostFromUrl(check.detected ?? "")?.host ?? "the Git host";
  return {
    access: "Only you",
    runsOn: "Only this device",
    // The button goes where the server's message points to.
    reason: silent && !check.refused ? `Couldn't reach ${host}, so only you can see it for now.` : `${check.refused ?? (fix ? message.replace(/: Settings → .*$/, "") : message)}.`,
    fix,
    canRecheck: true,
    onlyYou: true,
    canCreate: !check.refused,
  };
}
