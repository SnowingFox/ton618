import * as React from "react";
import { useBillingAccount, useModels } from "@ton618/core";
import { hasNoOfficialModel, withRefusal, type CreditsAccount, type LastTurnError } from "./credits-model";

const LastErrorContext = React.createContext<LastTurnError | undefined>(undefined);

/** Around a thread: its last turn, when that failed. */
export const LastErrorProvider = LastErrorContext.Provider;

export const useLastError = (): LastTurnError | undefined => React.useContext(LastErrorContext);

/**
 * The account for every question about paying (TON-490): what the server said last, what the thread's last turn has learnt
 * since, and whether there are Official models for this person (TON-502). The line above the composer, the check before a
 * send, the funding sheet and Usage all ask here, so none of them offers a payment that another one knows is useless. Only
 * the thread page itself, above the provider, passes its error.
 */
export function useCreditsAccount({ enabled, lastError }: { enabled?: boolean; lastError?: LastTurnError } = {}) {
  const around = useLastError();
  const error = lastError ?? around;
  const query = useBillingAccount({ enabled });
  const models = useModels({ enabled });
  const officialModels = !models.data ? "unknown" : hasNoOfficialModel(models.data) ? "none" : "some";
  const account = React.useMemo((): CreditsAccount | undefined => {
    const known = withRefusal(query.data, query.dataUpdatedAt, error);
    return known && { ...known, officialModels };
  }, [query.data, query.dataUpdatedAt, error, officialModels]);
  return { account, isLoading: query.isLoading, modelsLoading: models.isLoading, reloadModels: models.refetch };
}
