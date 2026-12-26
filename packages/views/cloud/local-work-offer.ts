import * as React from "react";
import { useProjectLocalWork, type Project } from "@ton618/core";
import { hasDeviceFolder, localWorkView, type LocalWorkView } from "./local-work-model";

export interface LocalWorkOffer {
  /** For the create call: empty unless the person switched it on for exactly this work, and it can come along. */
  input: { carryLocal?: true; localWorkSource?: string };
  /** Null: nothing to offer, or the device hasn't answered yet. */
  view: LocalWorkView | null;
  on: boolean;
  /** It was chosen, and its computer went away. Nothing starts until it is back or the person takes the branch instead. */
  away: boolean;
  setOn: (on: boolean) => void;
}

/** What a new cloud thread or workstream could bring from the person's device (TON-372). Off until they switch it on. */
export function useLocalWorkOffer(project: Project | null | undefined, onCloud: boolean): LocalWorkOffer {
  const asked = onCloud && project && hasDeviceFolder(project) ? project : undefined;
  const query = useProjectLocalWork(asked);
  const work = asked && !query.isError ? query.data : undefined;
  // The choice belongs to the work it was made for: another project, folder, device or Git address is another source.
  const [chosen, setChosen] = React.useState<{ source: string; view: LocalWorkView }>();
  const now = localWorkView(work);
  const source = work?.source;
  const away = Boolean(chosen && work && !work.online && source === chosen.source);
  // Any other change ends it, also when the person comes back to the same work later: they choose again.
  if (chosen && !away && !(now && source === chosen.source)) setChosen(undefined);
  const view = now ?? (away && chosen ? chosen.view : null);
  const on = Boolean(chosen && view && source === chosen.source);
  const input = React.useMemo(() => (on ? { carryLocal: true as const, localWorkSource: source } : {}), [on, source]);
  return { input, view, on, away, setOn: (next) => setChosen(next && now && source ? { source, view: now } : undefined) };
}
