import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { MemoryRouter, useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import type { SideSheetPresentation } from "@ton618/ui";
import {
  handleMiddleAuxClick,
  handleModifiedLinkClick,
  isModifiedLinkClick,
  ThreadNavigationProvider,
  useThreadNavigation,
} from "../entities";
import type { NavigationAdapter } from "../navigation";
import { parsePaneParam, serializePaneParam } from "./pane-url";
import { usePaneUrlSync } from "./use-pane-url-sync";
import {
  getWorkspacePanelStore,
  useThreadWorkspacePanelState,
} from "./workspace-panel-store";

useHeadlessReactRoot();

/** Lets React flush passive `useEffect` hooks and any state updates they enqueue. */
async function flushEffects(): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, 10));
  await new Promise((resolve) => setTimeout(resolve, 10));
}

describe("pane-url pure helpers", () => {
  test("parses thread and side pane params and rejects empty, malformed, and self-referencing values", () => {
    expect(parsePaneParam("thread:th-2", "th-1")).toBe("thread:th-2");
    expect(parsePaneParam("  thread:th-2  ", "th-1")).toBe("thread:th-2");
    expect(parsePaneParam("side:side-9", "th-1")).toBe("side:side-9");
    expect(parsePaneParam("side-thread:side-9", "th-1")).toBe("side:side-9");

    // Self-open guard
    expect(parsePaneParam("thread:th-1", "th-1")).toBeNull();
    expect(parsePaneParam("side:th-1", "th-1")).toBeNull();

    // Malformed / unknown
    expect(parsePaneParam(null, "th-1")).toBeNull();
    expect(parsePaneParam("", "th-1")).toBeNull();
    expect(parsePaneParam("thread:", "th-1")).toBeNull();
    expect(parsePaneParam("overview", "th-1")).toBeNull();
    expect(parsePaneParam("thread:th 2", "th-1")).toBeNull();
  });

  test("serializes active thread/side tabs only while panel is open and not self-referencing", () => {
    expect(serializePaneParam("thread:th-2", true, "th-1")).toBe("thread:th-2");
    expect(serializePaneParam("side:side-9", true, "th-1")).toBe("side:side-9");
    expect(serializePaneParam("thread:th-2", false, "th-1")).toBeNull();
    expect(serializePaneParam("overview", true, "th-1")).toBeNull();
    expect(serializePaneParam("issue:TON-1", true, "th-1")).toBeNull();
    expect(serializePaneParam("thread:th-1", true, "th-1")).toBeNull();
  });

  test("isModifiedLinkClick, handleModifiedLinkClick, and handleMiddleAuxClick route Cmd/Ctrl/middle-click to nav.openInNewTab", () => {
    const plain = { metaKey: false, ctrlKey: false, shiftKey: false, altKey: false, button: 0 };
    expect(isModifiedLinkClick(plain)).toBe(false);
    expect(isModifiedLinkClick({ ...plain, metaKey: true })).toBe(true);
    expect(isModifiedLinkClick({ ...plain, ctrlKey: true })).toBe(true);
    expect(isModifiedLinkClick({ ...plain, shiftKey: true })).toBe(true);
    expect(isModifiedLinkClick({ ...plain, altKey: true })).toBe(true);
    expect(isModifiedLinkClick({ ...plain, button: 1 })).toBe(true);

    const openedTabs: string[] = [];
    const nav: NavigationAdapter = {
      pathname: "/bots/cap-1",
      searchParams: new URLSearchParams(),
      hash: "",
      push: () => undefined,
      replace: () => undefined,
      back: () => undefined,
      forward: () => undefined,
      openInNewTab: (to) => openedTabs.push(to),
    };
    let prevented = false;
    const makeEvt = (overrides: Partial<React.MouseEvent>) =>
      ({
        ...plain,
        preventDefault: () => {
          prevented = true;
        },
        stopPropagation: () => undefined,
        ...overrides,
      }) as React.MouseEvent;

    expect(handleModifiedLinkClick(makeEvt({}), "/threads/th-2", nav)).toBe(false);
    expect(openedTabs).toEqual([]);

    expect(handleModifiedLinkClick(makeEvt({ metaKey: true }), "/threads/th-2", nav)).toBe(true);
    expect(prevented).toBe(true);
    expect(openedTabs).toEqual(["/threads/th-2"]);

    handleMiddleAuxClick(makeEvt({ button: 1 }), "/bots/cap-2", nav);
    expect(openedTabs).toEqual(["/threads/th-2", "/bots/cap-2"]);
  });

  test("ThreadNavigationProvider exposes opener inside a thread and null outside (sidebar / Threads page)", () => {
    const captured: Array<ReturnType<typeof useThreadNavigation>> = [];
    function Reader() {
      captured.push(useThreadNavigation());
      return null;
    }
    const opener = () => undefined;
    const inside = mountHeadless(
      <ThreadNavigationProvider onOpenThread={opener}>
        <Reader />
      </ThreadNavigationProvider>,
    );
    const outside = mountHeadless(<Reader />);
    try {
      expect(captured[0]).toBe(opener);
      expect(captured[1]).toBeNull();
    } finally {
      inside.unmount();
      outside.unmount();
    }
  });
});

describe("usePaneUrlSync integration (reload / back / forward / close)", () => {
  beforeEach(() => {
    getWorkspacePanelStore().resetAll();
  });

  afterEach(() => {
    getWorkspacePanelStore().resetAll();
  });

  interface HarnessApi {
    openThread: (id: string) => void;
    closeThread: (id: string) => void;
    closePanel: () => void;
    setLayoutMode: (mode: SideSheetPresentation) => void;
    goBack: () => void;
    goForward: () => void;
    getState: () => { search: string; panelOpen: boolean; activeTab: string; openTabs: string[] };
  }

  function mountSync(initialEntry: string, threadId: string, isBot: boolean) {
    let api!: HarnessApi;
    function Probe() {
      const defaults = React.useMemo(() => ({ isBot, hasProject: isBot }), [isBot]);
      const [layoutMode, setLayoutModeState] = React.useState<SideSheetPresentation>("docked");
      const [dockedOpen, setDockedOpen] = React.useState(isBot);
      const [narrowOpen, setNarrowOpen] = React.useState(false);
      const panelOpen = layoutMode === "docked" ? dockedOpen : narrowOpen;
      const panelState = useThreadWorkspacePanelState(threadId, defaults);
      const [searchParams, setSearchParams] = useSearchParams();
      const location = useLocation();
      const navigate = useNavigate();

      const openPanel = React.useCallback(() => {
        if (layoutMode === "docked") setDockedOpen(true);
        else setNarrowOpen(true);
      }, [layoutMode]);
      const closePanel = React.useCallback(() => {
        if (layoutMode === "docked") setDockedOpen(false);
        else setNarrowOpen(false);
      }, [layoutMode]);

      usePaneUrlSync({
        threadId,
        closeOnBack: !isBot || layoutMode !== "docked",
        layoutMode,
        panelDefaults: defaults,
        panelOpen,
        activeTab: panelState.activeTab,
        openPanel,
        closePanel,
        searchParams,
        setSearchParams,
      });

      api = {
        openThread: (targetId: string) => {
          flushSync(() => {
            getWorkspacePanelStore().openThreadTab(threadId, targetId, defaults);
            openPanel();
          });
        },
        closeThread: (targetId: string) => {
          flushSync(() => {
            getWorkspacePanelStore().closeThreadTab(threadId, targetId, defaults);
          });
        },
        closePanel: () => {
          flushSync(() => closePanel());
        },
        setLayoutMode: (mode: SideSheetPresentation) => {
          flushSync(() => {
            setLayoutModeState(mode);
            if (mode === "docked") setNarrowOpen(false);
          });
        },
        goBack: () => {
          flushSync(() => navigate(-1));
        },
        goForward: () => {
          flushSync(() => navigate(1));
        },
        getState: () => ({
          search: location.search,
          panelOpen,
          activeTab: panelState.activeTab,
          openTabs: panelState.openTabs,
        }),
      };

      return null;
    }

    const root = mountHeadless(
      <MemoryRouter initialEntries={[initialEntry]}>
        <Probe />
      </MemoryRouter>,
    );
    return {
      get api() {
        return api;
      },
      unmount: () => root.unmount(),
    };
  }

  test("cold reload with ?pane=thread:<id> opens the right pane and activates that thread tab", async () => {
    const h = mountSync("/threads/th-main?pane=thread:th-crew-1", "th-main", false);
    try {
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(true);
      expect(h.api.getState().activeTab).toBe("thread:th-crew-1");
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:th-crew-1");
    } finally {
      h.unmount();
    }
  });

  test("opening multiple thread tabs pushes URL history and Back/Forward steps cleanly", async () => {
    const h = mountSync("/bots/cap-1", "cap-1", true);
    try {
      await flushEffects();
      expect(h.api.getState().search).toBe("");
      expect(h.api.getState().activeTab).toBe("overview");

      h.api.openThread("crew-1");
      await flushEffects();
      expect(h.api.getState().activeTab).toBe("thread:crew-1");
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:crew-1");

      h.api.openThread("crew-2");
      await flushEffects();
      expect(h.api.getState().activeTab).toBe("thread:crew-2");
      expect(h.api.getState().openTabs).toEqual(["overview", "issues", "thread:crew-1", "thread:crew-2"]);
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:crew-2");

      // Browser Back steps to crew-1, then back to overview (clean URL).
      h.api.goBack();
      await flushEffects();
      expect(h.api.getState().activeTab).toBe("thread:crew-1");
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:crew-1");

      h.api.goBack();
      await flushEffects();
      expect(h.api.getState().activeTab).toBe("overview");
      expect(h.api.getState().panelOpen).toBe(true);
      expect(h.api.getState().search).toBe("");

      // Browser Forward re-activates crew-1 and crew-2.
      h.api.goForward();
      await flushEffects();
      expect(h.api.getState().activeTab).toBe("thread:crew-1");

      h.api.goForward();
      await flushEffects();
      expect(h.api.getState().activeTab).toBe("thread:crew-2");

      // Closing the active thread tab moves to crew-1 and updates URL.
      h.api.closeThread("crew-2");
      await flushEffects();
      expect(h.api.getState().activeTab).toBe("thread:crew-1");
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:crew-1");

      // Hiding the panel pushes a clean base URL so Back reopens crew-1 without dead duplicate entries.
      h.api.closePanel();
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(false);
      expect(h.api.getState().search).toBe("");

      h.api.goBack();
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(true);
      expect(h.api.getState().activeTab).toBe("thread:crew-1");
    } finally {
      h.unmount();
    }
  });

  test("resizing across docked/overlay layout modes preserves the open right-pane thread and ?pane= URL", async () => {
    const h = mountSync("/threads/th-main?pane=thread:th-ref", "th-main", false);
    try {
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(true);
      expect(h.api.getState().activeTab).toBe("thread:th-ref");
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:th-ref");

      // Shrink window from docked → overlay: keeps right-pane thread open and preserves ?pane=.
      h.api.setLayoutMode("overlay");
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(true);
      expect(h.api.getState().activeTab).toBe("thread:th-ref");
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:th-ref");

      // Grow window back to docked: still open and URL intact.
      h.api.setLayoutMode("docked");
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(true);
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:th-ref");
    } finally {
      h.unmount();
    }
  });

  test("self-referencing ?pane=thread:<self> is ignored and stripped from the URL", async () => {
    const h = mountSync("/threads/th-self?pane=thread:th-self", "th-self", false);
    try {
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(false);
      expect(h.api.getState().activeTab).toBe("overview");
      expect(h.api.getState().openTabs).not.toContain("thread:th-self");
      expect(h.api.getState().search).toBe("");
    } finally {
      h.unmount();
    }
  });

  test("on a non-bot thread, navigating Back past ?pane closes the panel", async () => {
    const h = mountSync("/threads/th-main", "th-main", false);
    try {
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(false);

      h.api.openThread("th-ref");
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(true);
      expect(h.api.getState().activeTab).toBe("thread:th-ref");
      expect(new URLSearchParams(h.api.getState().search).get("pane")).toBe("thread:th-ref");

      h.api.goBack();
      await flushEffects();
      expect(h.api.getState().panelOpen).toBe(false);
      expect(h.api.getState().search).toBe("");
    } finally {
      h.unmount();
    }
  });
});
