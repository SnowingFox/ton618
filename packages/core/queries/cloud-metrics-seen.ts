import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { CloudSandboxMetric } from "../protocol/cloud";
import { queryKeys } from "./query-key-factory";

const MAX_BUFFERED_POINTS = 60;
const METRICS_WINDOW_MS = 15 * 60_000;

/**
 * Merge buffered metrics with an incoming poll, sorted ascending by timestamp, deduplicated
 * per second (latest sample wins), pruned to the newest `windowMs` window (default 15m),
 * and capped to `maxPoints` (default 60).
 */
export function mergeCloudMetrics(
  prev: readonly CloudSandboxMetric[],
  incoming: readonly CloudSandboxMetric[] | undefined,
  maxPoints = MAX_BUFFERED_POINTS,
  windowMs = METRICS_WINDOW_MS,
): CloudSandboxMetric[] {
  const combined: { ms: number; sample: CloudSandboxMetric }[] = [];
  for (const list of [prev, incoming]) {
    if (!list) continue;
    for (const sample of list) {
      if (!sample?.at) continue;
      const ms = Date.parse(sample.at);
      if (Number.isFinite(ms)) combined.push({ ms, sample });
    }
  }
  if (combined.length === 0) return [];
  combined.sort((a, b) => a.ms - b.ms);
  const newestMs = combined[combined.length - 1]!.ms;
  const cutoff = newestMs - windowMs;
  const deduped: CloudSandboxMetric[] = [];
  let lastSec = Number.NaN;
  for (const { ms, sample } of combined) {
    if (ms < cutoff) continue;
    const sec = Math.floor(ms / 1000);
    if (sec === lastSec) {
      deduped[deduped.length - 1] = sample;
    } else {
      deduped.push(sample);
      lastSec = sec;
    }
  }
  return deduped.length > maxPoints ? deduped.slice(-maxPoints) : deduped;
}

/**
 * The samples of the last 15 minutes. Some providers return one per poll: the earlier ones stay for a smooth line, also while
 * the popover is closed. They lie beside the answers in the query cache, so they go with a lost access and with the person.
 */
export function useSeenCloudMetrics(sandboxId: string, incoming: readonly CloudSandboxMetric[] | undefined): CloudSandboxMetric[] {
  const client = useQueryClient();
  const queryKey = React.useMemo(() => queryKeys.cloud.metrics(sandboxId, "seen"), [sandboxId]);
  const { data, dataUpdatedAt } = useQuery<CloudSandboxMetric[]>({
    queryKey,
    queryFn: () => Promise.reject(new Error("only written")),
    enabled: false,
    retry: false,
    gcTime: METRICS_WINDOW_MS,
  });
  const fresh = data && Date.now() - dataUpdatedAt <= METRICS_WINDOW_MS ? data : undefined;
  React.useEffect(() => {
    if (!incoming || incoming.length === 0) return;
    const seen = client.getQueryState<CloudSandboxMetric[]>(queryKey);
    const prev = seen?.data && Date.now() - seen.dataUpdatedAt <= METRICS_WINDOW_MS ? seen.data : [];
    client.setQueryData(queryKey, mergeCloudMetrics(prev, incoming));
  }, [client, queryKey, incoming]);
  return React.useMemo(() => mergeCloudMetrics(fresh ?? [], incoming), [fresh, incoming]);
}
