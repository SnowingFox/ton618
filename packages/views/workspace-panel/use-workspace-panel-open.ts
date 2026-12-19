import * as React from "react";
import { resolveBotWorkspacePanelOpen, useShellStore } from "@ton618/core";
import type { ThreadLayout } from "../thread/use-thread-layout";

export interface WorkspacePanelOpenState {
  /** Effective open state at the current layout (stored when docked, local otherwise). */
  open: boolean;
  setOpen: (open: boolean) => void;
  toggle: () => void;
}

/**
 * Workspace panel open state for a thread page. Bots remember it per bot
 * (`workspacePanelOpenByBot`; absent = the bot-wide `workspacePanelOpenByKind.bot`, open by
 * default); ordinary threads share one flag.
 * Below docked width the panel is a local overlay/fullscreen sheet that resets on
 * thread switch and mirrors an external ⌘⇧B toggle of the stored value.
 */
export function useWorkspacePanelOpenState({
  isBot,
  threadId,
  layoutMode,
}: {
  isBot: boolean;
  threadId: string | undefined;
  layoutMode: ThreadLayout["mode"];
}): WorkspacePanelOpenState {
  const storedPanelOpen = useShellStore((s) =>
    isBot
      ? resolveBotWorkspacePanelOpen(
          s.workspacePanelOpenByBot,
          threadId,
          s.workspacePanelOpenByKind.bot,
        )
      : s.workspacePanelOpenByKind.thread,
  );
  const setWorkspacePanelOpen = useShellStore((s) => s.setWorkspacePanelOpen);
  const toggleWorkspacePanel = useShellStore((s) => s.toggleWorkspacePanel);
  const setBotWorkspacePanelOpen = useShellStore((s) => s.setBotWorkspacePanelOpen);
  const toggleBotWorkspacePanel = useShellStore((s) => s.toggleBotWorkspacePanel);

  const [narrowPanelOpen, setNarrowPanelOpen] = React.useState(false);

  // Reset narrow overlay/fullscreen sheet when switching to a different thread or growing to docked width
  const prevThreadForNarrowRef = React.useRef(threadId);
  React.useEffect(() => {
    if (prevThreadForNarrowRef.current !== threadId) {
      prevThreadForNarrowRef.current = threadId;
      setNarrowPanelOpen(false);
    }
  }, [threadId]);
  React.useEffect(() => {
    if (layoutMode === "docked") setNarrowPanelOpen(false);
  }, [layoutMode]);

  // Mirror external keyboard toggle (`⌘⇧B`) when viewport is in narrow overlay/fullscreen mode
  const prevStoredRef = React.useRef({ threadId, isBot, open: storedPanelOpen });
  React.useEffect(() => {
    const prev = prevStoredRef.current;
    prevStoredRef.current = { threadId, isBot, open: storedPanelOpen };
    // Navigating to another bot/thread changes the stored value without a toggle.
    if (prev.threadId !== threadId || prev.isBot !== isBot) return;
    if (prev.open !== storedPanelOpen && layoutMode !== "docked") {
      setNarrowPanelOpen((v) => !v);
    }
  }, [storedPanelOpen, threadId, isBot, layoutMode]);

  const setStoredOpen = React.useCallback(
    (open: boolean) => {
      if (isBot) {
        if (threadId) setBotWorkspacePanelOpen(threadId, open);
      } else {
        setWorkspacePanelOpen("thread", open);
      }
    },
    [isBot, threadId, setBotWorkspacePanelOpen, setWorkspacePanelOpen],
  );

  const setOpen = React.useCallback(
    (open: boolean) => {
      if (layoutMode === "docked") setStoredOpen(open);
      else setNarrowPanelOpen(open);
    },
    [layoutMode, setStoredOpen],
  );

  const toggle = React.useCallback(() => {
    if (layoutMode !== "docked") {
      setNarrowPanelOpen((v) => !v);
    } else if (isBot) {
      if (threadId) toggleBotWorkspacePanel(threadId);
    } else {
      toggleWorkspacePanel("thread");
    }
  }, [layoutMode, isBot, threadId, toggleBotWorkspacePanel, toggleWorkspacePanel]);

  return {
    open: layoutMode === "docked" ? storedPanelOpen : narrowPanelOpen,
    setOpen,
    toggle,
  };
}
