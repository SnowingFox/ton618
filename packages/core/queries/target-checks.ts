import { useQueries, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { ExecutionTarget } from "../protocol/targets";
import { queryKeys } from "./keys";
import { noteTarget, readTargetsAgain } from "./target-status";

/** How old a check may be before the computer is asked again. */
export const TARGET_CHECK_AGE_MS = 3 * 60_000;

/**
 * Asks computers without a live state (an SSH host, the server's own) whether they answer, as long as they are passed: at
 * once when the last check is too old, then every few minutes while the page is in view. Two places that pass the same
 * computer ask once. The answer goes into the list of computers.
 */
export function useTargetChecks(targets: readonly ExecutionTarget[]): void {
  const api = useApi();
  const client = useQueryClient();
  useQueries({
    queries: targets.map((target) => ({
      queryKey: queryKeys.targetCheck(target.id),
      queryFn: async () => {
        const checked = await api.probeTarget(target.id);
        noteTarget(client, target.id, (known) => ({ ...known, ...checked }));
        readTargetsAgain(client);
        if (checked.status === "online" && target.status !== "online") {
          // Its agents and their sign-ins count again.
          void client.invalidateQueries({ queryKey: queryKeys.models.all });
          void client.invalidateQueries({ queryKey: queryKeys.quotas.all });
        }
        return checked;
      },
      initialData: target,
      // The server's clock may be ahead of this one.
      initialDataUpdatedAt: () => Math.min(Date.parse(target.lastProbedAt ?? "") || 0, Date.now()),
      staleTime: TARGET_CHECK_AGE_MS,
      refetchInterval: TARGET_CHECK_AGE_MS,
      retry: false,
    })),
  });
}
