import { useQuery, type QueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { Project } from "../protocol/targets";
import { queryKeys } from "./keys";

/** What a new cloud thread could bring along from the viewer's device (TON-372). The device looks each time it is asked. */
export function useProjectLocalWork(project: Pick<Project, "id" | "targetId" | "cwd" | "repoUrl"> | undefined) {
  const api = useApi();
  return useQuery({
    queryKey: queryKeys.projectLocalWork(project?.id ?? "", project?.targetId ?? "", project?.cwd ?? "", project?.repoUrl ?? ""),
    queryFn: ({ signal }) => api.getProjectLocalWork(project!.id, signal),
    enabled: Boolean(project),
    staleTime: 15_000,
    retry: false,
  });
}

/** After a create that was refused because of the local work: the form reads the project and asks the device again. */
export function refreshLocalWork(queryClient: QueryClient, err: unknown): void {
  if (!["local_work_changed", "local_work_unavailable"].includes((err as { code?: string } | null)?.code ?? "")) return;
  void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
  void queryClient.invalidateQueries({ queryKey: ["projectLocalWork"] });
}
