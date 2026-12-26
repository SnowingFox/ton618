import type { Project } from "./targets";

/** Where a project may run, as the server says it on every read (`protocol.ProjectPlaces`, TON-369). */
export interface ProjectPlaces {
  /** Every device and SSH host of the person; otherwise only `devices`, by their target ids. */
  anyDevice: boolean;
  devices?: string[];
  cloud: boolean;
  /** The legacy cloud machines, which everybody in the workspace sees. */
  machines: boolean;
  /** The reason when it isn't everywhere, for the person. */
  why?: string;
}

/** The cloud, or a target (`ExecutionTarget` fits). `{}` is any computer beside the allowed ones. */
export type ProjectPlace = "cloud" | { id?: string; kind?: string; machineId?: string };

/**
 * Why a project can't run somewhere, undefined when it can. Every place that offers a computer or the
 * cloud asks this, and the server refuses the same. A server from before `runsOn` has no project that
 * is only one person's, so nothing there is refused.
 */
export function projectPlaceProblem(
  project: Pick<Project, "runsOn" | "onlyUserId"> | null | undefined,
  place: ProjectPlace,
): string | undefined {
  if (!project) return undefined;
  const { runsOn } = project;
  const fallback = "The project can't run there";
  if (!runsOn) return project.onlyUserId ? fallback : undefined;
  const allowed =
    place === "cloud" || (!place.machineId && place.kind === "cloud")
      ? runsOn.cloud
      : place.machineId
        ? runsOn.machines
        : runsOn.anyDevice || (runsOn.devices ?? []).includes(place.id ?? "");
  return allowed ? undefined : (runsOn.why ?? fallback);
}

/** A folder on one computer: it runs only there, and only its person sees it. A server from before `localFolder` says it with `runsOn`. */
export function isLocalFolder(project: Pick<Project, "runsOn" | "onlyUserId" | "localFolder">): boolean {
  return project.localFolder ?? Boolean(project.onlyUserId && project.runsOn && !project.runsOn.anyDevice && !project.runsOn.cloud);
}
