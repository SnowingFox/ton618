import { useQuery } from "@tanstack/react-query";
import { useApi } from "../platform/context";

/**
 * What a captain sent one of its crew threads (TON-349), resolved by the server with the
 * caller's current access to that crew: the captain's own record holds ids only. `private` means
 * the caller can't read the crew. Kept briefly: the crew's sharing can change.
 */
export function useCrewReply(captainId: string | undefined, callId: string | undefined, enabled = true) {
  const api = useApi();
  return useQuery({
    queryKey: ["captains", captainId ?? "", "crew-replies", callId ?? ""] as const,
    queryFn: ({ signal }) => api.getCrewReply(captainId!, callId!, signal),
    enabled: Boolean(enabled && captainId && callId),
    staleTime: 30_000,
    gcTime: 2 * 60_000,
    retry: false,
  });
}
