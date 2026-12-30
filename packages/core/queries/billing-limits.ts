import * as React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import { getCoreStorageAdapter } from "../platform/storage";
import type { BillingCaps, EnterpriseContactInput, UpdateBillingCapsInput } from "../protocol/billing-limits";
import type { BillingMode } from "../protocol/providers";
import { queryKeys } from "./keys";
import { useBootstrap } from "./providers";

/** What the plan allows and what is in use. `billing.updated` refreshes it. */
export function usePlanLimits(options?: { enabled?: boolean }) {
  const api = useApi();
  return useQuery({ ...options, queryKey: queryKeys.billing.limits(), queryFn: ({ signal }) => api.getPlanLimits(signal) });
}

const LAST_MODE = "ton618.billingMode";

function lastBillingMode(): BillingMode | undefined {
  const mode = getCoreStorageAdapter().getItem(LAST_MODE);
  return mode === "limits" || mode === "use" || mode === "none" ? mode : undefined;
}

/** What the server says that Billing is; undefined until it has said it. */
export function useKnownBillingMode(): BillingMode | undefined {
  const before = useBootstrap().data?.billing;
  // Where no limit holds, the first use brings the page: only there it is asked again.
  const { data } = usePlanLimits({ enabled: before === "use" || before === "none" });
  // A server from before the field: its pages stay as they were, whatever another page has read.
  const mode = !before || !data ? before : data.enforced ? "limits" : data.nothing ? "none" : "use";
  React.useEffect(() => {
    if (mode) getCoreStorageAdapter().setItem(LAST_MODE, mode);
  }, [mode]);
  return mode;
}

/** The same, and the last answer in this browser until the server has said it: a page that loads doesn't show plans for a moment. */
export function useBillingMode(): BillingMode | undefined {
  const known = useKnownBillingMode();
  const [last] = React.useState(lastBillingMode);
  // An older server that has answered without the field is not the one that the browser remembers.
  const answered = Boolean(useBootstrap().data);
  return known ?? (answered ? undefined : last);
}

/** False on a server where no plan or credit limits anything: nothing can run out there. */
export function useLimitsHold(): boolean {
  const mode = useBillingMode();
  return mode === undefined || mode === "limits";
}

/** True while it isn't known yet whether limits hold: the first visit in this browser, until the server has answered. */
export function useLimitsUnknown(): boolean {
  const mode = useBillingMode();
  const start = useBootstrap();
  // Once it has failed the page comes: each new reader asks again, and would bring the placeholder back.
  return !mode && start.isLoading && start.errorUpdateCount === 0;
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
