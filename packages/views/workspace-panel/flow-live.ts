import * as React from "react";
import { useThreadLiveStatuses, type Flow, type FlowStep, type ThreadStatus } from "@galaxia/core";
import { isStepWorking, stepCrew } from "./flow-model";

type FlowSteps = Pick<Flow, "captainId" | "steps">;

/** Crew threads whose live status decides whether a step works: in-progress steps only. */
function crewIdsOf(flows: readonly FlowSteps[]): string[] {
  const ids = new Set<string>();
  for (const flow of flows) {
    for (const step of flow.steps) {
      if (step.status !== "in_progress") continue;
      const id = stepCrew(step, flow.captainId)?.id;
      if (id) ids.add(id);
    }
  }
  return [...ids].sort();
}

/** The flow's steps that work right now given their crew threads' live statuses (by thread id). */
export function workingStepKeys(flow: FlowSteps, live: ReadonlyMap<string, ThreadStatus | string>): Set<string> {
  const out = new Set<string>();
  for (const step of flow.steps) {
    if (isStepWorking(step, liveCrewStatus(step, flow.captainId, live), flow.captainId)) out.add(step.key);
  }
  return out;
}

function liveCrewStatus(step: FlowStep, captainId: string, live: ReadonlyMap<string, ThreadStatus | string>) {
  const crew = stepCrew(step, captainId);
  return crew ? live.get(crew.id) : undefined;
}

/**
 * Keys of a flow's steps being worked on right now (TON-151): in progress, with their crew
 * thread working by its live status (the TON-138 query caches), so a job starts and stops its
 * loader with the thread instead of waiting for the flow to refetch.
 */
export function useWorkingSteps(flow: FlowSteps): ReadonlySet<string> {
  const ids = React.useMemo(() => crewIdsOf([flow]), [flow]);
  const live = useThreadLiveStatuses(ids);
  return React.useMemo(() => workingStepKeys(flow, live), [flow, live]);
}

/** How many steps of these flows are being worked on right now (the Flows header). */
export function useWorkingStepCount(flows: readonly FlowSteps[]): number {
  const ids = React.useMemo(() => crewIdsOf(flows), [flows]);
  const live = useThreadLiveStatuses(ids);
  return React.useMemo(() => flows.reduce((n, flow) => n + workingStepKeys(flow, live).size, 0), [flows, live]);
}
