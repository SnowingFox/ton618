import * as React from "react";
import { useBillingAccount, useModels } from "@ton618/core";
import { hasNoOfficialModel, withRefusal, type CreditsAccount, type LastTurnError } from "./credits-model";

const LastErrorContext = React.createContext<LastTurnError | undefined>(undefined);

/** Around a thread: its last turn, when that failed. */
export const LastErrorProvider = LastErrorContext.Provider;

export const useLastError = (): LastTurnError | undefined => React.useContext(LastErrorContext);

/**
 * The account for every question about paying (TON-490): what the server said last, plus what the thread's last turn has
 * learnt since, plus whether there is any Official model for this person (TON-502). The line above the composer, the check before a send and the funding sheet all ask here, so none of them
 * offers a payment that another one knows is useless. Only the thread page itself, above the provider, passes its error.
 */
export function useCreditsAccount({ enabled, lastError }: { enabled?: boolean; lastError?: LastTurnError } = {}) {
  const around = useLastError();
  const error = lastError ?? around;
  const query = useBillingAccount({ enabled });
  const models = useModels({ enabled });
  const noOfficialModel = hasNoOfficialModel(models.data);
  const account = React.useMemo((): CreditsAccount | undefined => {
    const known = withRefusal(query.data, query.dataUpdatedAt, error);
    return known && noOfficialModel ? { ...known, noOfficialModel } : known;
  }, [query.data, query.dataUpdatedAt, error, noOfficialModel]);
  return { account, isLoading: query.isLoading, modelsLoading: models.isLoading };
}
