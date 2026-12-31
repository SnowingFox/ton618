import * as React from "react";
import { useComposerStore, type EffortLevel, type HarnessId, type PermissionMode, type Thread } from "@ton618/core";

/** What a turn runs with. */
export interface ThreadRunSettings {
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  planMode: boolean;
  permissionMode: PermissionMode | undefined;
}

export interface ThreadRunSettingsSource {
  /** Read at the moment of use, so no row subscribes to the composer. */
  read: () => ThreadRunSettings;
  /** A plan was approved: the composer of that thread leaves plan mode. */
  planApproved: (mode: PermissionMode) => void;
}

/** The page's thread: its settings are the composer's. */
const PAGE_SOURCE: ThreadRunSettingsSource = {
  read: () => {
    const { harness, modelKey, routeId, effort, fastMode, planMode, permissionMode } = useComposerStore.getState();
    return { harness, modelKey, routeId, effort, fastMode, planMode, permissionMode };
  },
  planApproved: (mode) => {
    const composer = useComposerStore.getState();
    composer.setPlanMode(false);
    composer.setPermissionMode(mode);
  },
};

const ThreadRunSettingsContext = React.createContext<ThreadRunSettingsSource>(PAGE_SOURCE);

/**
 * The settings Retry, Edit and plan approval use for the thread they sit in (TON-219). The composer
 * store holds the page thread's; a thread shown beside it brings its own with
 * `ThreadRunSettingsProvider`, and never changes the page's.
 */
export function useThreadRunSettings(): ThreadRunSettingsSource {
  return React.useContext(ThreadRunSettingsContext);
}

/** The model that the thread's composer has now. */
export interface ThreadModel {
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  /** A read-only side thread in the pane: its conversation can't be compacted. */
  sideThread: boolean;
}

const PaneModelContext = React.createContext<ThreadModel | null>(null);

/** Unlike `useThreadRunSettings` it renders on every change of the model: only for the last turn. */
export function useThreadModel(): ThreadModel {
  const pane = React.useContext(PaneModelContext);
  const harness = useComposerStore((s) => s.harness);
  const modelKey = useComposerStore((s) => s.modelKey);
  const routeId = useComposerStore((s) => s.routeId);
  return pane ?? { harness, modelKey, routeId, sideThread: false };
}

export function ThreadRunSettingsProvider({ thread, modelKey, routeId, effort, fastMode, children }: {
  thread: Pick<Thread, "harness" | "planMode" | "permissionMode" | "parentThreadId"> | undefined;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  children: React.ReactNode;
}): React.JSX.Element {
  const settings = React.useRef<ThreadRunSettings>(null as never);
  settings.current = {
    harness: thread?.harness ?? "claude-code", modelKey, routeId, effort, fastMode,
    planMode: Boolean(thread?.planMode), permissionMode: thread?.permissionMode,
  };
  const source = React.useMemo<ThreadRunSettingsSource>(
    // The server stores what the approval changes on the thread itself.
    () => ({ read: () => settings.current, planApproved: () => undefined }),
    [],
  );
  const { harness } = settings.current;
  const sideThread = Boolean(thread?.parentThreadId);
  const model = React.useMemo(() => ({ harness, modelKey, routeId, sideThread }), [harness, modelKey, routeId, sideThread]);
  return (
    <ThreadRunSettingsContext.Provider value={source}>
      <PaneModelContext.Provider value={model}>{children}</PaneModelContext.Provider>
    </ThreadRunSettingsContext.Provider>
  );
}
