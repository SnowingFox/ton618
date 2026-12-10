import * as React from "react";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, useShellStore } from "@ton618/core";
import { Toaster } from "@ton618/ui";
import {
  AppErrorBoundary,
  AppearanceSync,
  CommandPalette,
  RouteErrorBoundary,
  SectionErrorBoundary,
  SilentErrorBoundary,
  Ton618Routes,
  Ton618Shell,
} from "@ton618/views";
import type { DesktopShortcutAction } from "../../shared/ipc-types";
import { DesktopNavigationProvider } from "./platform/desktop-navigation";
import { createDesktopPlatformAdapter } from "./platform/desktop-platform";
import { DesktopTabStrip } from "./platform/desktop-tab-strip";
import { getActiveTab, useTabStore } from "./platform/tab-store";

export function App(): React.JSX.Element {
  const platform = React.useMemo(() => createDesktopPlatformAdapter(), []);
  const activeTab = useTabStore(getActiveTab);
  const activeNavigateRef = React.useRef<((to: string) => void) | null>(null);

  // Sync OS window title with active tab title
  React.useEffect(() => {
    if (typeof document !== "undefined") {
      document.title =
        activeTab.title && activeTab.title !== "TON 618"
          ? `${activeTab.title} — TON 618`
          : "TON 618";
    }
  }, [activeTab.title]);

  // Wire native Electron menu & keyboard shortcuts from preload
  React.useEffect(() => {
    const desktop = window.ton618Desktop;
    if (!desktop) return;

    const handleShortcut = (action: DesktopShortcutAction) => {
      const store = useTabStore.getState();

      if (action === "new-tab") {
        store.openTab("/new");
        return;
      }

      if (action === "close-tab") {
        if (store.tabs.length > 1) {
          store.closeTab(store.activeTabId);
        } else {
          desktop.closeWindow();
        }
        return;
      }

      if (action === "new-thread") {
        if (activeNavigateRef.current) {
          activeNavigateRef.current("/new");
        } else {
          store.updateActivePath("/new");
        }
        return;
      }

      if (action === "settings") {
        if (activeNavigateRef.current) {
          activeNavigateRef.current("/settings/general");
        } else {
          store.updateActivePath("/settings/general");
        }
        return;
      }

      if (action === "command-palette") {
        useShellStore.getState().toggleCommandMenu();
        return;
      }

      if (action.startsWith("switch-tab:")) {
        const index = Number(action.slice("switch-tab:".length));
        if (Number.isInteger(index) && index >= 1 && index <= 9) {
          store.selectTabByIndex(index);
        }
      }
    };

    return desktop.onShortcut(handleShortcut);
  }, []);

  return (
    <CoreProvider platform={platform}>
      {/* Outside the router: errors here must never blank the app */}
      <SilentErrorBoundary>
        <AppearanceSync />
      </SilentErrorBoundary>
      <SilentErrorBoundary>
        <DesktopTabStrip />
      </SilentErrorBoundary>
      <MemoryRouter
        key={activeTab.id}
        initialEntries={activeTab.history}
        initialIndex={activeTab.historyIndex}
      >
        <DesktopNavigationProvider
          tabId={activeTab.id}
          navigateRef={activeNavigateRef}
        >
          <AppErrorBoundary>
            <SectionErrorBoundary>
              <CommandPalette />
            </SectionErrorBoundary>
            <Ton618Shell>
              {/* Resets on route change; a crashing page never white-screens the app */}
              <RouteErrorBoundary>
                <Ton618Routes />
              </RouteErrorBoundary>
            </Ton618Shell>
          </AppErrorBoundary>
        </DesktopNavigationProvider>
      </MemoryRouter>
      <Toaster position="bottom-right" />
    </CoreProvider>
  );
}

export default App;
