import * as React from "react";
import { LastErrorProvider } from "../billing/credits-account";
import type { LastTurnError } from "../billing/credits-model";
import { ThreadReadOnlyContext } from "./thread-read-only";

/** What every part of an open thread may ask about it: whether it is read-only, and how its last turn failed. */
export function ThreadContexts({ readOnly, lastError, children }: {
  readOnly: React.ContextType<typeof ThreadReadOnlyContext>;
  lastError: LastTurnError | undefined;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <ThreadReadOnlyContext.Provider value={readOnly}>
      <LastErrorProvider value={lastError}>{children}</LastErrorProvider>
    </ThreadReadOnlyContext.Provider>
  );
}
