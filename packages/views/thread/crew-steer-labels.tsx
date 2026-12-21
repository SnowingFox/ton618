import * as React from "react";
import type { CrewUpdateLabel } from "./crew-update-model";

/** Needs captain / Answered per crew steer block id, for the turn being drawn (TON-349 L3). */
export const CrewSteerLabelsContext = React.createContext<ReadonlyMap<string, Exclude<CrewUpdateLabel, null>> | null>(null);

/** The label for one steer block, or null when it is not an asking crew steer. */
export function useCrewSteerLabel(steerBlockId: string): Exclude<CrewUpdateLabel, null> | null {
  return React.useContext(CrewSteerLabelsContext)?.get(steerBlockId) ?? null;
}
