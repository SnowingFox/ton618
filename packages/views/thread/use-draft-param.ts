import * as React from "react";
import { useComposerStore } from "@galaxia/core";

type SetSearchParams = (
  next: (prev: URLSearchParams) => URLSearchParams,
  options?: { replace?: boolean },
) => void;

/**
 * Seeds a thread's composer from `?draft=<text>` (an outcome's "Edit in chat"), once: the text
 * goes in with restoreDraft (whatever the user already typed is kept) and the param is dropped
 * with a replace, so a reload or Back never pastes it again.
 */
export function applyDraftParam(threadId: string | undefined, params: URLSearchParams, setParams: SetSearchParams): boolean {
  const draft = params.get("draft");
  if (!threadId || draft === null) return false;
  if (draft.trim()) useComposerStore.getState().restoreDraft(threadId, draft);
  setParams(
    (prev) => {
      const next = new URLSearchParams(prev);
      next.delete("draft");
      return next;
    },
    { replace: true },
  );
  return true;
}

export function useDraftParam(threadId: string | undefined, params: URLSearchParams, setParams: SetSearchParams): void {
  const draft = params.get("draft");
  React.useEffect(() => {
    if (draft === null) return;
    applyDraftParam(threadId, params, setParams);
    // Only the draft value and the thread decide; params identity changes on every navigation.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [threadId, draft]);
}
