import { CancelledError, useMutation, type UseMutationOptions } from "@tanstack/react-query";
import { useWorkspaceStore } from "../stores/workspace-store";

type WorkspaceMutationOptions<TData, TError, TVars, TContext> = Pick<
  UseMutationOptions<TData, TError, TVars, TContext>,
  "onSuccess" | "onError" | "onSettled"
> & {
  mutationFn: (variables: TVars, assertCurrent: () => void) => Promise<TData>;
  onMutate?: (variables: TVars, assertCurrent: () => void) => TContext | Promise<TContext>;
};

/**
 * Query cancellation doesn't stop mutations. Pin both the observer and its callbacks
 * to the originating session, even if the user switches away and back before completion.
 * Async callbacks that write before onSuccess must check again after their last await.
 */
export function useWorkspaceMutation<TData, TError, TVars, TContext = unknown>(
  options: WorkspaceMutationOptions<TData, TError, TVars, TContext>,
) {
  const { onMutate } = options;
  const revision = useWorkspaceStore((s) => s.scopeRevision);
  const current = () => useWorkspaceStore.getState().scopeRevision === revision;
  const assertCurrent = () => {
    if (!current()) throw new CancelledError({ silent: true });
  };
  return useMutation<TData, TError, TVars, TContext>({
    // A changed key detaches a still-mounted observer instead of replacing a
    // pending mutation's callbacks with those from the new workspace.
    mutationKey: ["workspace", revision],
    onMutate: onMutate && ((variables) => {
      assertCurrent();
      return onMutate(variables, assertCurrent);
    }),
    mutationFn: (variables) => {
      assertCurrent();
      return options.mutationFn(variables, assertCurrent);
    },
    onSuccess: (...args) => {
      assertCurrent();
      return options.onSuccess?.(...args);
    },
    onSettled: (...args) => {
      if (current()) return options.onSettled?.(...args);
    },
    onError: (...args) => {
      if (current()) return options.onError?.(...args);
    },
  });
}
