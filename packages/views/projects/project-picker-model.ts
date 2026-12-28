import {
  isLocalFolder,
  projectPlaceProblem,
  type ExecutionTarget,
  type Project,
} from "@ton618/core";
import { compactPath } from "../common/format";

export type ProjectScope = "personal" | "workspace";

/**
 * Who can see and open this project: personal (only its creator, `onlyUserId` set) or
 * workspace-wide. Legacy shared local folders (migration 131) have `localFolder: true`
 * without `onlyUserId` and must still read as Workspace (TON-594).
 */
export function projectScope(
  project: Pick<Project, "onlyUserId">,
): ProjectScope {
  return project.onlyUserId ? "personal" : "workspace";
}

export function projectScopeLabel(scope: ProjectScope): string {
  return scope === "personal" ? "Personal" : "Workspace";
}

/** True for repository-backed projects; false for local folders and empty projects. */
export function isRepoProject(
  project: Pick<Project, "repoUrl" | "runsOn" | "onlyUserId" | "localFolder">,
): boolean {
  return Boolean(project.repoUrl?.trim()) && !isLocalFolder(project);
}

/** Extracts `owner/repo` from an HTTPS or SSH Git URL, or undefined if unrecognized. */
export function parseRepoSlug(repoUrl?: string): string | undefined {
  const raw = repoUrl?.trim();
  if (!raw) return undefined;
  const cleaned = raw.replace(/\/+$/, "").replace(/\.git$/i, "");
  // SSH: git@host:owner/repo
  const ssh = /^[^@\s]+@[^:\s]+:([^/\s]+\/[^/\s]+)$/.exec(cleaned);
  if (ssh?.[1]) return ssh[1];
  // HTTPS / HTTP: https://host/owner/repo
  try {
    const u = new URL(cleaned);
    const parts = u.pathname.split("/").filter(Boolean);
    if (parts.length >= 2) return `${parts[0]}/${parts[1]}`;
  } catch {
    // Plain owner/repo fallback
    if (/^[^/\s]+\/[^/\s]+$/.test(cleaned)) return cleaned;
  }
  return undefined;
}

/**
 * Quiet secondary label so duplicate project names (e.g. two `story` projects) are
 * distinguishable at a glance: `owner/repo` for repositories, machine name or compact path
 * for folder projects.
 */
export function projectSecondaryContext(
  project: Pick<
    Project,
    "name" | "repoUrl" | "targetId" | "cwd" | "locations" | "runsOn" | "onlyUserId" | "localFolder"
  >,
  targetsById?: ReadonlyMap<string, Pick<ExecutionTarget, "id" | "name">>,
): string | undefined {
  if (isRepoProject(project)) {
    const slug = parseRepoSlug(project.repoUrl);
    if (slug) return slug;
  }
  const targetName =
    (project.targetId ? targetsById?.get(project.targetId)?.name : undefined) ??
    project.locations
      ?.map((loc) => targetsById?.get(loc.targetId)?.name)
      .find(Boolean);
  if (targetName) return targetName;
  if (project.cwd?.trim()) {
    const compact = compactPath(project.cwd);
    if (compact && compact !== project.name) return compact;
  }
  return undefined;
}

export interface ProjectAvailabilityContext {
  /** Available devices/targets in this picker's context; undefined while still loading. */
  targets?: readonly ExecutionTarget[];
  /** Whether Cloud sandboxes can run threads in this picker's context. */
  cloudEnabled?: boolean;
  /** Available legacy cloud machines in this picker's context. */
  machines?: readonly { id: string }[];
  /** True when the picker chooses a project for a new shared cloud machine (must allow `runsOn.machines`). */
  requireCloudMachine?: boolean;
}

/**
 * Returns the human-readable reason when a project cannot run anywhere in this context
 * (for example, a folder project whose computer was removed), or undefined when usable.
 */
export function projectUnavailableReason(
  project: Pick<Project, "runsOn" | "onlyUserId" | "needsComputer"> | null | undefined,
  ctx: ProjectAvailabilityContext = {},
): string | undefined {
  if (!project) return undefined;
  const fallback = "This project can't run on any available computer";
  if (ctx.requireCloudMachine) {
    const machineProblem = projectPlaceProblem(project, { machineId: "new" });
    if (machineProblem) return machineProblem;
  }
  const { runsOn } = project;
  if (!runsOn) {
    if (project.needsComputer) {
      return "This project has no folder on a computer any more, so nothing can run in it";
    }
    return undefined;
  }
  // Explicitly runnable nowhere (e.g. local folder whose device was removed).
  const hasAnyAllowedPlace =
    runsOn.anyDevice ||
    runsOn.cloud ||
    runsOn.machines ||
    (runsOn.devices?.length ?? 0) > 0;
  if (!hasAnyAllowedPlace) {
    return runsOn.why || fallback;
  }
  // Once targets are loaded, check if at least one place in this context fits.
  if (ctx.targets !== undefined) {
    const canRunInCloud = Boolean(ctx.cloudEnabled) && !projectPlaceProblem(project, "cloud");
    const canRunOnTarget = ctx.targets.some((t) => !projectPlaceProblem(project, t));
    const canRunOnMachine = (ctx.machines ?? []).some(
      (m) => !projectPlaceProblem(project, { machineId: m.id }),
    );
    const hasContextPlaces =
      ctx.targets.length > 0 || Boolean(ctx.cloudEnabled) || (ctx.machines?.length ?? 0) > 0;
    if (!canRunInCloud && !canRunOnTarget && !canRunOnMachine && (hasContextPlaces || !runsOn.anyDevice)) {
      return projectPlaceProblem(project, {}) || runsOn.why || fallback;
    }
  }
  return undefined;
}

export function formatUnavailableReason(reason: string): string {
  const trimmed = reason.trim();
  if (!trimmed) return "";
  return /[.!?。]$/.test(trimmed) ? trimmed : `${trimmed}.`;
}
