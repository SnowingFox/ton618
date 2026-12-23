import * as React from "react";
import type { HarnessId, ModelCatalogEntry } from "@ton618/core";
import { cloudModelInstead } from "../model-picker/model-compat";

interface Choice {
  modelKey: string;
  routeId: string;
}

/** settled: this visit to Cloud has been looked at. from/to: the change that was made, if any. */
export interface CloudVisit {
  settled: boolean;
  from?: Choice;
  to?: Choice;
}

/** One step: the visit as it is now, and the model to change to, if any. */
export function cloudModelStep(
  visit: CloudVisit,
  onCloud: boolean,
  models: readonly ModelCatalogEntry[],
  harness: HarnessId,
  now: Choice,
): { visit: CloudVisit; change?: Choice } {
  if (!onCloud) {
    const untouched = visit.to?.modelKey === now.modelKey && visit.to.routeId === now.routeId;
    return { visit: { settled: false }, change: untouched ? visit.from : undefined };
  }
  if (visit.settled || models.length === 0) return { visit };
  const next = cloudModelInstead(models, harness, now);
  if (!next) return { visit: { settled: true } };
  const to = { modelKey: next.key, routeId: next.routeId };
  return { visit: { settled: true, from: now, to }, change: to };
}

/**
 * A new Cloud thread begins with a model that runs there. It changes in the composer, before anything is sent, once each
 * time Cloud is chosen; whatever the person picks after that stays. Leaving Cloud brings the earlier model back.
 */
export function useCloudModel(input: {
  onCloud: boolean;
  models: readonly ModelCatalogEntry[];
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  setModel: (key: string, routeId: string) => void;
}): void {
  const { onCloud, models, harness, modelKey, routeId, setModel } = input;
  const visit = React.useRef<CloudVisit>({ settled: false });
  React.useEffect(() => {
    const step = cloudModelStep(visit.current, onCloud, models, harness, { modelKey, routeId });
    visit.current = step.visit;
    if (step.change) setModel(step.change.modelKey, step.change.routeId);
  }, [onCloud, models, harness, modelKey, routeId, setModel]);
}
