import * as React from "react";
import { useProjectLocalWork, type Project } from "@ton618/core";
import { hasDeviceFolder, localWorkView, type LocalWorkView } from "./local-work-model";

export interface LocalWorkOffer {
  /** For the create call: empty unless the person switched it on for exactly this work, and it can come along. */
  input: { carryLocal?: true; localWorkSource?: string };
  /** Null: nothing to offer, or the device hasn't answered yet. */
  view: LocalWorkView | null;
  on: boolean;
  setOn: (on: boolean) => void;
}

/** What a new cloud thread or workstream could bring from the person's device (TON-372). Off until they switch it on. */
export function useLocalWorkOffer(project: Project | null | undefined, onCloud: boolean): LocalWorkOffer {
  const asked = onCloud && project && hasDeviceFolder(project) ? project : undefined;
  const query = useProjectLocalWork(asked);
  // The choice belongs to the work it was made for: another project, folder, device or Git address is another source.
  const [chosen, setChosen] = React.useState<string>();
  const view = asked && !query.isError ? localWorkView(query.data) : null;
  const source = view ? query.data?.source : undefined;
  // Any change ends it, also when the person comes back to the same work later: they choose again.
  if (chosen !== undefined && chosen !== source) setChosen(undefined);
  const on = Boolean(source && chosen === source);
  const input = React.useMemo(() => (on ? { carryLocal: true as const, localWorkSource: source } : {}), [on, source]);
  return { input, view, on, setOn: (next) => setChosen(next ? source : undefined) };
}
