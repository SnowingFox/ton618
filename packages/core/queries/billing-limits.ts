import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { BillingCaps, EnterpriseContactInput, UpdateBillingCapsInput } from "../protocol/billing-limits";
import { queryKeys } from "./keys";

/** What the plan allows and what is in use. `billing.updated` refreshes it. */
export function usePlanLimits(options?: { enabled?: boolean }) {
  const api = useApi();
  return useQuery({ ...options, queryKey: queryKeys.billing.limits(), queryFn: ({ signal }) => api.getPlanLimits(signal) });
}

export function useBillingCaps(options?: { enabled?: boolean }) {
  const api = useApi();
  return useQuery({ ...options, queryKey: queryKeys.billing.caps(), queryFn: ({ signal }) => api.getBillingCaps(signal) });
}

function useCapsMutation<TInput>(run: (api: ReturnType<typeof useApi>, input: TInput) => Promise<BillingCaps>) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<BillingCaps, Error, TInput>({
    mutationFn: (input) => run(api, input),
    onSuccess: (caps) => {
      queryClient.setQueryData(queryKeys.billing.caps(), caps);
      void queryClient.invalidateQueries({ queryKey: queryKeys.billing.limits() });
    },
  });
}

export function useUpdateBillingCaps() {
  return useCapsMutation<UpdateBillingCapsInput>((api, input) => api.updateBillingCaps(input));
}

/** capMicros: a number, null for no cap, or "default" to go back to the cap that everybody has. */
export function useSetMemberCap() {
  return useCapsMutation<{ userId: string; capMicros: number | null | "default" }>((api, { userId, capMicros }) =>
    capMicros === "default" ? api.clearMemberCap(userId) : api.setMemberCap(userId, { capMicros }),
  );
}

export function useContactEnterprise() {
  const api = useApi();
  return useMutation({ mutationFn: (input: EnterpriseContactInput) => api.contactEnterprise(input) });
}

/** Server operator only. */
export function useEnterpriseRequests(options?: { enabled?: boolean }) {
  const api = useApi();
  return useQuery({ ...options, queryKey: queryKeys.admin.enterpriseRequests(), queryFn: ({ signal }) => api.listEnterpriseRequests(signal) });
}
