import * as React from "react";
import { useCrewSteerLabel } from "./crew-steer-labels";
import { CrewLabel } from "./crew-update-row";

/** Needs captain / Answered beside a crew steer row in a full (not folded) turn (TON-349 L3). */
export function CrewSteerLabel({ steerBlockId }: { steerBlockId: string }): React.JSX.Element | null {
  const label = useCrewSteerLabel(steerBlockId);
  return label ? <CrewLabel label={label} /> : null;
}
