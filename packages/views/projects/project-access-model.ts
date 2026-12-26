import {
  projectPlaceProblem,
  type CheckoutFix,
  type FixButton,
  type ExecutionTarget,
  type Project,
  type ProjectFolderCheck,
  type ProjectScope,
} from "@ton618/core";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { basenameOfPath, detectGitHostFromUrl } from "./new-project-model";
import { gitCheckReason } from "./project-git-address-model";

// A project only one person sees (TON-369): its Git remote is missing or their account can't reach it.

/** In a menu, next to a place the project can't run on. The full reason is `projectPlaceProblem`. */
export const DEVICE_ONLY_HINT = "Only on its device";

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

export const DEVICES_UNKNOWN = "Your devices couldn't be loaded. Try again";

/** A project of a folder on one computer: it runs there and nowhere else (TON-533). */
export function staysOnComputer(project: Pick<Project, "runsOn"> | null | undefined): boolean {
  return Boolean(project?.runsOn && !project.runsOn.anyDevice && !project.runsOn.cloud);
}

export interface StartPlace {
  /** What the place depends on isn't there yet. It isn't guessed, and nothing starts. */
  loading?: boolean;
  onCloud: boolean;
  target?: ExecutionTarget;
  /** A device was chosen, not only a default taken. */
  chosen: boolean;
  /** The project can't run there. A choice is shown as not valid and kept until the person changes it. */
  problem?: string;
}

/**
 * Where a new thread or workstream starts: the person's choice (a device id, or the cloud), else the
 * cloud when the server has it, the project's own device, the default one. A default always fits the
 * project; when nothing does, `problem` says why. `devices` and `cloudEnabled` are undefined until the
 * server said them, and only awaited when the answer depends on them. A project that stays on its computer
 * has no choice: what the person last picked for another project doesn't count.
 */
export function startPlace(input: {
  project: Project | null | undefined;
  /** False while the project is loading or gone: then nothing starts in the cloud. */
  projectKnown?: boolean;
  choice?: string | null;
  devices: readonly ExecutionTarget[] | undefined;
  cloudEnabled: boolean | undefined;
}): StartPlace {
  const { project, projectKnown = true, devices, cloudEnabled } = input;
  const choice = staysOnComputer(project) ? null : input.choice;
  const loading: StartPlace = { loading: true, onCloud: false, chosen: false };
  if (choice && choice !== CLOUD_AUTO_TARGET_ID) {
    if (!devices) return loading;
    const picked = devices.find((t) => t.id === choice);
    if (picked) return { onCloud: false, target: picked, chosen: true, problem: projectPlaceProblem(project, picked) };
  }
  const cloudProblem = projectPlaceProblem(project, "cloud");
  if (projectKnown && (!cloudProblem || choice === CLOUD_AUTO_TARGET_ID)) {
    if (cloudEnabled === undefined) return loading;
    if (cloudEnabled) return { onCloud: true, chosen: false, problem: cloudProblem };
  }
  if (!devices) return loading;
  const fits = devices.filter((t) => !projectPlaceProblem(project, t));
  const target = fits.find((t) => t.id === project?.targetId) ?? fits.find((t) => t.isDefault) ?? fits[0];
  return { onCloud: false, target, chosen: false, problem: target ? undefined : projectPlaceProblem(project, {}) };
}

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
  /** Undefined while the first check runs, or the cloud setting is loading. */
  runsOn?: string;
  /** Why it stays on its device, and why it can't be a workspace project. */
  reason?: string;
  fix?: CheckoutFix;
  fixButton?: FixButton;
  canRecheck: boolean;
  /** Why it can only be personal. */
  workspaceOff?: string;
  /** The check failed. Not known is never shared, so it is personal and the server does the same. */
  notChecked?: boolean;
  /** The one of several folders that is the reason. */
  leaveOut?: string;
  /** Creating waits for the answer: nobody finds out afterwards what the project became. */
  canCreate: boolean;
}

const ONLY_PERSONAL = "This folder can only be a personal project for now";

/** What the New project dialog says about a folder before it is added. */
export function folderAccessView(input: {
  scope: ProjectScope;
  /** They chose Workspace, and the dialog went back to Personal by itself: that is explained. */
  fellBack?: boolean;
  check?: ProjectFolderCheck;
  failed?: boolean;
  /** Undefined until the server said it. */
  cloudEnabled: boolean | undefined;
}): FolderAccessView {
  const { scope, check, failed, cloudEnabled } = input;
  const wantedWorkspace = scope === "workspace" || input.fellBack;
  if (!check) {
    if (!failed) return { canRecheck: false, canCreate: false };
    return {
      runsOn: "Only this device",
      reason: `The folder's Git remote couldn't be checked, so ${wantedWorkspace ? "it can only be personal" : "it stays on this device"} for now.`,
      canRecheck: true,
      workspaceOff: ONLY_PERSONAL,
      notChecked: true,
      canCreate: true,
    };
  }
  if (check.check.ok) {
    const runsOn = cloudEnabled === undefined ? undefined : cloudEnabled ? "Devices and the cloud" : "Devices";
    return { runsOn, canRecheck: false, canCreate: true };
  }
  const { status, fix, fixButton } = check.check;
  // A silent host says nothing about the person's access, so this must not sound like it.
  const silent = status === "no_answer" && !check.refused;
  const host = detectGitHostFromUrl(check.detected ?? "")?.host ?? "the Git host";
  const about = check.folder ? `${basenameOfPath(check.folder)}: ` : "";
  const why = silent ? `${about}Couldn't reach ${host}` : (check.refused ?? gitCheckReason(check.check));
  const instead = wantedWorkspace && check.onlyYou && !check.refused ? " It can only be personal for now." : "";
  return {
    runsOn: scope === "workspace" && !check.onlyYou ? "This shared device" : "Only this device",
    reason: `${why}.${instead}`,
    fix,
    ...(fixButton ? { fixButton } : {}),
    canRecheck: true,
    canCreate: !check.refused,
    ...(check.onlyYou ? { workspaceOff: ONLY_PERSONAL } : {}),
    ...(check.folder ? { leaveOut: check.folder } : {}),
  };
}
