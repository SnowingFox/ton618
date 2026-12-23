import { projectPlaceProblem, useProject, useProjects, type Project, type ProjectPlace } from "@ton618/core";
import type { PickedProject } from "./project-access-model";

/**
 * The project something belongs to, also an archived one that the list leaves out, and where it may
 * run. While it isn't known nothing is allowed: it may be one that stays on its device (TON-369).
 */
export function useProjectPlaces(id: string | null | undefined): PickedProject & {
  /** Why it can't run there. Also set while the project is loading, or when it can't be found. */
  problemAt: (place: ProjectPlace) => string | undefined;
  /** `problemAt` for a choice that is shown: nothing is wrong with it while the project is loading. */
  choiceProblem: (place: ProjectPlace | undefined) => string | undefined;
} {
  const list = useProjects({ enabled: Boolean(id) });
  const listed = id ? list.data?.find((p) => p.id === id) : undefined;
  const single = useProject(id ?? undefined, { enabled: Boolean(id) && !listed && !list.isPending });
  const project: Project | null = listed ?? (id && single.data?.id === id ? single.data : null);
  const state = !id ? "none" : project ? "ready" : list.isPending || single.isFetching ? "loading" : "gone";
  const problemAt = (place: ProjectPlace) =>
    state === "loading" ? "Loading the project" : state === "gone" ? "Its project isn't available" : projectPlaceProblem(project, place);
  return { project, state, problemAt, choiceProblem: (place) => (place && state !== "loading" ? problemAt(place) : undefined) };
}
