import * as React from "react";
import { queryKeys, useCaptains, useCore, useThreads, type AgreedDeletion, type CaptainCard, type Thread } from "@ton618/core";
import { SIDEBAR_ALL_THREADS_PARAMS } from "../shell/sidebar-params";
import { deletionFacts, type CaptainToDelete } from "./delete-captain-model";

/** Why a deletion is no longer what the person agreed to. gone: deleted meanwhile, or no longer theirs to see. */
export type AgreementEnd = "changed" | "gone";

export const CAPTAIN_CHANGED = "The captain was changed, so nothing was deleted. Ask again to see what goes with it now.";

/** What goes and what stays with a captain, to compare. */
export const deletionTerms = (captain: CaptainToDelete): string => JSON.stringify(deletionFacts(captain, undefined));

type Rows = readonly Thread[] | undefined;

/** The newest that these lists know of a captain: the socket keeps the thread list newer than the captains. */
export function newestOf(id: string, captains: Rows, threads: Rows): Thread | undefined {
  const known = [captains, threads].flatMap((rows) => rows?.find((t) => t.id === id) ?? []);
  return known.reduce<Thread | undefined>((a, b) => (a && Date.parse(a.updatedAt) > Date.parse(b.updatedAt) ? a : b), undefined);
}

export function agreementEnd(agreed: AgreedDeletion, now: Thread | undefined): AgreementEnd | null {
  if (!now) return agreed.listed ? "gone" : null;
  return deletionTerms(now) === agreed.terms ? null : "changed";
}

/** The captain as it is known now, for a click or an answer that comes later. */
export function captainInCache(client: ReturnType<typeof useCore>["queryClient"], id: string): Thread | undefined {
  return newestOf(id, client.getQueryData<CaptainCard[]>(queryKeys.captains.all), client.getQueryData<Thread[]>(queryKeys.threads.list(SIDEBAR_ALL_THREADS_PARAMS)));
}

/** The same, live. Both lists are read as long as `id` is given, also while the sidebar is closed. */
export function useCaptainNow(id: string | undefined): Thread | undefined {
  const captains = useCaptains({ enabled: id !== undefined }).data;
  const threads = useThreads(SIDEBAR_ALL_THREADS_PARAMS, { enabled: id !== undefined }).data;
  return id === undefined ? undefined : newestOf(id, captains, threads);
}

/** For an open question that follows the first one: the captain now. `onEnd` runs when the question must close. */
export function useAgreedCaptain(agreed: AgreedDeletion | undefined, onEnd: (why: AgreementEnd) => void): Thread | undefined {
  const now = useCaptainNow(agreed?.id);
  const why = agreed ? agreementEnd(agreed, now) : null;
  const end = React.useRef(onEnd);
  end.current = onEnd;
  React.useEffect(() => {
    if (why) end.current(why);
  }, [why]);
  return now;
}
