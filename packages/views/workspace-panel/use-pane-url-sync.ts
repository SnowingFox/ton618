import * as React from "react";
import type { SetURLSearchParams } from "react-router-dom";
import type { SideSheetPresentation } from "@ton618/ui";
import {
  PANE_SEARCH_PARAM,
  parsePaneParam,
  serializePaneParam,
  type PaneUrlTabId,
} from "./pane-url";
import {
  getWorkspacePanelStore,
  isSideTabId,
  isThreadTabId,
  parseSideTabId,
  parseThreadTabId,
  type WorkspacePanelDefaults,
  type WorkspacePanelTabId,
} from "./workspace-panel-store";

export interface UsePaneUrlSyncParams {
  threadId: string | undefined;
  /** When true (non-bot threads, or narrow overlay/fullscreen sheets), navigating Back past `?pane=` closes the panel. */
  closeOnBack: boolean;
  /** Current panel presentation (`docked` | `overlay` | `fullscreen`) so resizes never strip `?pane=`. */
  layoutMode?: SideSheetPresentation;
  panelDefaults: WorkspacePanelDefaults;
  panelOpen: boolean;
  activeTab: WorkspacePanelTabId;
  openPanel: () => void;
  closePanel: () => void;
  searchParams: URLSearchParams;
  setSearchParams: SetURLSearchParams;
}

/**
 * Bidirectional sync between the right workspace pane's active thread/side-thread tab
 * and the `?pane=thread:<id>` (or `?pane=side:<id>`) URL search parameter so reload,
 * deep links, resizes, and browser Back/Forward work cleanly without history loops.
 */
export function usePaneUrlSync({
  threadId,
  closeOnBack,
  layoutMode,
  panelDefaults,
  panelOpen,
  activeTab,
  openPanel,
  closePanel,
  searchParams,
  setSearchParams,
}: UsePaneUrlSyncParams): void {
  const rawPane = searchParams.get(PANE_SEARCH_PARAM);
  const urlPane = parsePaneParam(rawPane, threadId);
  const uiPane = serializePaneParam(activeTab, panelOpen, threadId);

  const prevThreadIdRef = React.useRef<string | undefined>(undefined);
  const prevLayoutModeRef = React.useRef<SideSheetPresentation | undefined>(layoutMode);
  const prevUrlPaneRef = React.useRef<PaneUrlTabId | null>(null);
  const prevUiPaneRef = React.useRef<PaneUrlTabId | null>(null);
  const pendingUrlPaneRef = React.useRef<PaneUrlTabId | null>(null);
  const pendingClearRef = React.useRef(false);
  /** In-flight `setSearchParams` write waiting for React Router to commit `searchParams`. */
  const pendingWrittenUrlRef = React.useRef<{ value: PaneUrlTabId | null } | null>(null);

  React.useEffect(() => {
    if (!threadId) {
      prevThreadIdRef.current = undefined;
      prevLayoutModeRef.current = layoutMode;
      prevUrlPaneRef.current = null;
      prevUiPaneRef.current = null;
      pendingUrlPaneRef.current = null;
      pendingClearRef.current = false;
      pendingWrittenUrlRef.current = null;
      return;
    }

    const applyUrlPaneToStore = (pane: PaneUrlTabId) => {
      const store = getWorkspacePanelStore();
      if (isThreadTabId(pane)) {
        const targetId = parseThreadTabId(pane);
        if (targetId) store.openThreadTab(threadId, targetId, panelDefaults);
      } else if (isSideTabId(pane)) {
        const sideId = parseSideTabId(pane);
        if (sideId) store.openSideTab(threadId, sideId, panelDefaults);
      }
      openPanel();
    };

    const stripInvalidParam = () => {
      pendingWrittenUrlRef.current = { value: null };
      setSearchParams(
        (prev) => {
          if (!prev.has(PANE_SEARCH_PARAM)) return prev;
          const next = new URLSearchParams(prev);
          next.delete(PANE_SEARCH_PARAM);
          return next;
        },
        { replace: true },
      );
    };

    // 1. First mount or navigated to a different main thread.
    if (prevThreadIdRef.current !== threadId) {
      prevThreadIdRef.current = threadId;
      prevLayoutModeRef.current = layoutMode;
      pendingClearRef.current = false;
      pendingWrittenUrlRef.current = null;
      if (urlPane) {
        prevUrlPaneRef.current = urlPane;
        prevUiPaneRef.current = urlPane;
        // Always apply on mount/thread switch so narrow-layout thread-switch resets never
        // win against an explicit `?pane=` deep link.
        if (uiPane !== urlPane || (layoutMode && layoutMode !== "docked")) {
          pendingUrlPaneRef.current = urlPane;
        } else {
          pendingUrlPaneRef.current = null;
        }
        applyUrlPaneToStore(urlPane);
        return;
      }
      pendingUrlPaneRef.current = null;
      prevUrlPaneRef.current = null;
      prevUiPaneRef.current = uiPane;
      if (rawPane !== null) stripInvalidParam();
      return;
    }

    // 1b. Viewport crossed docked/overlay/fullscreen threshold: preserve the open/closed state
    // across layout mode changes without stripping or re-pushing `?pane=`.
    if (prevLayoutModeRef.current !== layoutMode) {
      const prevMode = prevLayoutModeRef.current;
      prevLayoutModeRef.current = layoutMode;
      const activePane =
        pendingWrittenUrlRef.current !== null ? pendingWrittenUrlRef.current.value : urlPane;
      if (activePane && !panelOpen) {
        pendingUrlPaneRef.current = activePane;
        prevUiPaneRef.current = activePane;
        openPanel();
        return;
      }
      if (!activePane && prevMode && prevMode !== "docked" && layoutMode === "docked" && uiPane !== null) {
        // User closed the sheet while narrow (clearing `?pane=`); widening back to docked
        // must not reopen the closed thread or push `?pane=` back into history.
        pendingClearRef.current = true;
        prevUiPaneRef.current = null;
        if (closeOnBack) {
          closePanel();
        } else {
          getWorkspacePanelStore().setActiveTab(threadId, "overview", panelDefaults);
        }
        return;
      }
    }

    // 2. Reconcile any in-flight `setSearchParams` write before checking external URL changes.
    if (pendingWrittenUrlRef.current !== null) {
      if (urlPane === pendingWrittenUrlRef.current.value) {
        prevUrlPaneRef.current = urlPane;
        pendingWrittenUrlRef.current = null;
      } else if (urlPane !== prevUrlPaneRef.current) {
        // An unrelated external navigation superseded our write; clear and handle below.
        pendingWrittenUrlRef.current = null;
      }
    }

    // 3. External URL change on the same thread (Back / Forward / deep link).
    if (pendingWrittenUrlRef.current === null && urlPane !== prevUrlPaneRef.current) {
      prevUrlPaneRef.current = urlPane;
      if (urlPane) {
        pendingClearRef.current = false;
        prevUiPaneRef.current = urlPane;
        if (uiPane !== urlPane) {
          pendingUrlPaneRef.current = urlPane;
          applyUrlPaneToStore(urlPane);
        } else {
          pendingUrlPaneRef.current = null;
        }
        return;
      }
      pendingUrlPaneRef.current = null;
      prevUiPaneRef.current = null;
      if (uiPane !== null) {
        pendingClearRef.current = true;
        if (closeOnBack) {
          closePanel();
        } else {
          getWorkspacePanelStore().setActiveTab(threadId, "overview", panelDefaults);
        }
      } else {
        pendingClearRef.current = false;
      }
      return;
    }

    if (pendingWrittenUrlRef.current === null && urlPane === null && rawPane !== null) {
      stripInvalidParam();
      return;
    }

    // 4. Wait until store/panel commits applied from URL settle before mirroring UI → URL.
    if (pendingUrlPaneRef.current !== null) {
      if (uiPane === pendingUrlPaneRef.current) {
        pendingUrlPaneRef.current = null;
        prevUiPaneRef.current = uiPane;
      }
      return;
    }
    if (pendingClearRef.current) {
      if (uiPane === null) {
        pendingClearRef.current = false;
        prevUiPaneRef.current = null;
      }
      return;
    }

    // 5. Local UI change (tab clicked / opened / closed / panel hidden) → push URL entry.
    if (uiPane !== prevUiPaneRef.current) {
      prevUiPaneRef.current = uiPane;
      if (uiPane !== null) {
        if (urlPane !== uiPane) {
          pendingWrittenUrlRef.current = { value: uiPane };
          setSearchParams(
            (prev) => {
              if (prev.get(PANE_SEARCH_PARAM) === uiPane) return prev;
              const next = new URLSearchParams(prev);
              next.set(PANE_SEARCH_PARAM, uiPane);
              return next;
            },
            { replace: false },
          );
        }
      } else if (
        rawPane !== null ||
        (pendingWrittenUrlRef.current !== null && pendingWrittenUrlRef.current.value !== null)
      ) {
        pendingWrittenUrlRef.current = { value: null };
        setSearchParams(
          (prev) => {
            if (!prev.has(PANE_SEARCH_PARAM)) return prev;
            const next = new URLSearchParams(prev);
            next.delete(PANE_SEARCH_PARAM);
            return next;
          },
          { replace: false },
        );
      }
    }
  }, [
    threadId,
    closeOnBack,
    layoutMode,
    panelDefaults,
    panelOpen,
    urlPane,
    rawPane,
    uiPane,
    openPanel,
    closePanel,
    setSearchParams,
  ]);
}
