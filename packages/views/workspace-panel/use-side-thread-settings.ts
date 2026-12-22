import * as React from "react";
import { useUpdateThread, type EffortLevel, type ModelCatalogEntry, type Thread } from "@ton618/core";
import { toast } from "@ton618/ui";

/**
 * The model and effort of a thread in the right pane: its own, seeded once from the thread and saved
 * on it, so picking one never changes the page's composer (TON-163).
 */
export function useSideThreadSettings(thread: Thread | undefined, readOnly: boolean) {
  const updateThread = useUpdateThread();
  const [modelKey, setModelKey] = React.useState(thread?.modelKey ?? "");
  const [routeId, setRouteId] = React.useState(thread?.routeId ?? "");
  const [effort, setEffort] = React.useState<EffortLevel>(thread?.effort ?? "high");
  const [fastMode, setFastMode] = React.useState(Boolean(thread?.fastMode));
  const seededRef = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (!thread || seededRef.current === thread.id) return;
    seededRef.current = thread.id;
    setModelKey(thread.modelKey);
    setRouteId(thread.routeId);
    setEffort(thread.effort);
    setFastMode(Boolean(thread.fastMode));
  }, [thread]);

  const save = (patch: Parameters<typeof updateThread.mutate>[0]["patch"]) => {
    if (!thread || readOnly) return;
    updateThread.mutate({ id: thread.id, patch }, { onError: (err) => toast.error(err.message) });
  };

  return {
    settings: { modelKey, routeId, effort, fastMode },
    selectModel: (entry: ModelCatalogEntry) => {
      setModelKey(entry.key);
      setRouteId(entry.routeId);
      save({ modelKey: entry.key, routeId: entry.routeId });
    },
    selectEffort: (next: EffortLevel) => {
      setEffort(next);
      save({ effort: next });
    },
    selectFastMode: (next: boolean) => {
      setFastMode(next);
      save({ fastMode: next });
    },
  };
}
