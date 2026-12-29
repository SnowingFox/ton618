import * as React from "react";
import { useWorkspaceStore } from "@ton618/core";

/** For whom the wizard is open: one person in one workspace. */
export interface OnboardingReader {
  /** Tells one reader from the next. */
  readonly id: number;
  userId: string | null;
  workspaceId: string | null;
  scope: number;
}

/** The reader, a new one as soon as another person or workspace is open. */
export function useOnboardingReader(): OnboardingReader {
  const scope = useWorkspaceStore((s) => s.scopeRevision);
  const reader = React.useRef<OnboardingReader | null>(null);
  if (reader.current?.scope !== scope) {
    const { lastUserId, activeWorkspaceId } = useWorkspaceStore.getState();
    reader.current = { id: scope, userId: lastUserId, workspaceId: activeWorkspaceId, scope };
  }
  return reader.current!;
}

/** Finishing may open another workspace. Called right before that, it keeps the reader, and so the wizard, as they are. */
export function readerMovesTo(reader: OnboardingReader, workspaceId: string): void {
  reader.workspaceId = workspaceId;
  reader.scope += 1;
}

/** Read when it is called: a request or a step may come back after somebody else has signed in. */
export function isStillReading(reader: OnboardingReader): boolean {
  return useWorkspaceStore.getState().scopeRevision === reader.scope;
}
