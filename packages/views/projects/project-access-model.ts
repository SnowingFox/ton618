import type { CheckoutFix, Project, ProjectFolderCheck } from "@ton618/core";
import { basenameOfPath, detectGitHostFromUrl } from "./new-project-model";
import { gitCheckReason } from "./project-git-address-model";

// A project only one person sees (TON-369): its Git remote is missing or their account can't reach it.

/** It runs only on its device, and none of its files leave it, until its Git address is saved. */
export function isDeviceOnlyProject(project: Pick<Project, "onlyUserId" | "repoUrl"> | null | undefined): boolean {
  return Boolean(project?.onlyUserId && !project.repoUrl?.trim());
}

export const DEVICE_ONLY_HINT = "Only on its device";

/** Whether a project may run on a machine, or in the cloud. The server refuses the same
 * (`Project.PlaceProblem`): one that is only yours stays on its device until its address works, and
 * never goes to a cloud machine that everybody sees. */
export function projectRunsOn(
  project: Pick<Project, "onlyUserId" | "repoUrl" | "targetId"> | null | undefined,
  place: "cloud" | { id: string; machineId?: string },
): boolean {
  if (!project?.onlyUserId) return true;
  if (isDeviceOnlyProject(project)) return place !== "cloud" && place.id === project.targetId;
  return place === "cloud" || !place.machineId;
}

export interface PickedProject {
  project: Project | null;
  /** "loading" and "gone" are not "No project": nothing starts until the person's project is known. */
  state: "none" | "ready" | "loading" | "gone";
}

/** The project a composer was opened with or remembers, from the list as it is now. */
export function pickedProject(
  id: string | null | undefined,
  list: { data?: readonly Project[]; isFetching: boolean },
): PickedProject {
  if (!id) return { project: null, state: "none" };
  const project = list.data?.find((p) => p.id === id && !p.archived) ?? null;
  if (project) return { project, state: "ready" };
  return { project: null, state: list.isFetching ? "loading" : "gone" };
}

export const PROJECT_GONE = "The project you picked isn't available. Pick another one, or No project";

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
  /** The check failed. Not known is never shared, so it says "Only you" and the server does the same. */
  notChecked?: boolean;
  /** The one of several folders that is the reason. */
  leaveOut?: string;
  /** Creating waits for the answer: nobody finds out afterwards that only they see the project. */
  canCreate: boolean;
}

/** What the New project dialog says about a folder before it is added. */
export function folderAccessView(input: {
  check?: ProjectFolderCheck;
  failed?: boolean;
  workspaceName?: string;
  /** Undefined until the server said it. */
  cloudEnabled: boolean | undefined;
}): FolderAccessView {
  const { check, failed, workspaceName, cloudEnabled } = input;
  if (!check) {
    if (!failed) return { canRecheck: false, onlyYou: false, canCreate: false };
    return {
      access: "Only you",
      runsOn: "Only this device",
      reason: "The folder's Git remote couldn't be checked, so only you can see it for now.",
      canRecheck: true,
      onlyYou: true,
      notChecked: true,
      canCreate: true,
    };
  }
  if (!check.onlyYou) {
    return {
      access: workspaceName ? `Everyone at ${workspaceName}` : "Everyone in the workspace",
      runsOn: cloudEnabled === undefined ? undefined : cloudEnabled ? "Devices and the cloud" : "Devices",
      canRecheck: false,
      onlyYou: false,
      canCreate: true,
    };
  }
  const { status, fix } = check.check;
  // A silent host says nothing about the person's access, so this must not sound like it.
  const silent = status === "no_answer";
  const host = detectGitHostFromUrl(check.detected ?? "")?.host ?? "the Git host";
  const about = check.folder ? `${basenameOfPath(check.folder)}: ` : "";
  return {
    access: "Only you",
    runsOn: "Only this device",
    reason: silent && !check.refused ? `${about}Couldn't reach ${host}, so only you can see it for now.` : `${check.refused ?? gitCheckReason(check.check)}.`,
    fix,
    canRecheck: true,
    onlyYou: true,
    canCreate: !check.refused,
    ...(check.folder ? { leaveOut: check.folder } : {}),
  };
}
