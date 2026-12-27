import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo } from "react";
import { useApi } from "../platform/context";
import type { CloudSandboxDetail, CloudSandboxEvent } from "../protocol/cloud";
import { queryKeys } from "./keys";
import { readAboutSandboxes } from "./sandbox-access-loss";

/** Events without a gap, the oldest first, and the cursor for those before them. */
type EventRun = Pick<CloudSandboxDetail, "events" | "older">;

/** `run` with the newest events on its end. Undefined when some between them are missing. */
export function continueEvents(run: EventRun | undefined, newest: EventRun): EventRun | undefined {
  const first = newest.events[0];
  if (!run || !first || (newest.older && !run.events.some((e) => e.id === first.id))) return undefined;
  const fresh = new Set(newest.events.map((e) => e.id));
  return { events: [...run.events.filter((e) => !fresh.has(e.id)), ...newest.events], older: run.older };
}

export interface CloudSandboxEvents extends EventRun {
  readOlder: () => void;
  reading: boolean;
  error: Error | null;
}

/**
 * The events for the page of a sandbox: the newest come with `detail`, older ones when the person asks. What they read stays
 * while new events arrive. It lies in the query cache alone, so it goes with a lost access or another reader.
 */
export function useCloudSandboxEvents(detail: CloudSandboxDetail): CloudSandboxEvents {
  const api = useApi();
  const queryClient = useQueryClient();
  const { id } = detail.sandbox;
  const queryKey = queryKeys.cloud.events(id);
  const query = useQuery<EventRun>({
    queryKey,
    enabled: false, // refetch() reads the next page of older ones
    gcTime: 0, // a page that opens later would continue a run with a gap
    retry: false,
    queryFn: async ({ signal }) => {
      const before = queryClient.getQueryData<EventRun>(queryKey)?.older;
      const page = before ? await readAboutSandboxes(queryClient, queryKey, signal, () => api.listOlderCloudSandboxEvents(id, before, signal)) : { events: [] };
      const now = queryClient.getQueryData<EventRun>(queryKey); // new events can have come meanwhile
      return { events: [...page.events, ...(now?.events ?? [])], older: page.older };
    },
  });
  const newest = useMemo<EventRun>(() => ({ events: detail.events, older: detail.older }), [detail.events, detail.older]);
  const run = useMemo(() => continueEvents(query.data, newest), [query.data, newest]);
  useEffect(() => {
    const key = queryKeys.cloud.events(id);
    // An answer without events is that of somebody who sees only the state: what they read before goes, also from memory.
    if (newest.events.length === 0) void queryClient.resetQueries({ queryKey: key, exact: true });
    else queryClient.setQueryData<EventRun>(key, (prev) => continueEvents(prev, newest) ?? prev);
  }, [queryClient, id, newest]);

  return {
    ...(run ?? newest),
    readOlder: () => {
      if (!run) queryClient.setQueryData<EventRun>(queryKey, newest);
      void query.refetch();
    },
    reading: query.isFetching,
    error: query.error,
  };
}
