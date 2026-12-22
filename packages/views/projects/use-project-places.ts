import { projectPlaceProblem, useProject, useProjects, type Project, type ProjectPlace } from "@ton618/core";
import type { PickedProject } from "./project-access-model";

/**
 * The project something belongs to, also an archived one that the list leaves out, and where it may
 * run. While it isn't known nothing is allowed: it may be one that stays on its device (TON-369).
 */
export function useProjectPlaces(id: string | null | undefined): PickedProject & {
  problemAt: (place: ProjectPlace) => string | undefined;
} {
  const list = useProjects({ enabled: Boolean(id) });
  const listed = id ? list.data?.find((p) => p.id === id) : undefined;
  const single = useProject(id ?? undefined, { enabled: Boolean(id) && !listed && !list.isPending });
  const project: Project | null = listed ?? (id && single.data?.id === id ? single.data : null);
  const state = !id ? "none" : project ? "ready" : list.isPending || single.isFetching ? "loading" : "gone";
  return {
    project,
    state,
    problemAt: (place) =>
      state === "loading" ? "Loading the project" : state === "gone" ? "Its project isn't available" : projectPlaceProblem(project, place),
  };
}
