import * as React from "react";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  resetClientStateForAuthChange,
  useCore,
  useShellStore,
} from "@ton618/core";
import { Toaster } from "@ton618/ui";
import {
  AppErrorBoundary,
  AppearanceSync,
  AuthGate,
  CommandPalette,
  DevTool,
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

function DesktopAuthSync({
  activeNavigateRef,
}: {
  activeNavigateRef: React.RefObject<((to: string) => void) | null>;
}): null {
  const { platform, queryClient, workspaceWs } = useCore();

  React.useEffect(() => {
    const desktop = window.ton618Desktop;
    if (!desktop?.desktopAuth?.onAuthChanged) return;

    return desktop.desktopAuth.onAuthChanged((payload) => {
      if (
        payload.apiBaseUrl !== platform.apiBaseUrl ||
        payload.wsBaseUrl !== platform.wsBaseUrl
      ) {
        window.location.reload();
        return;
      }

      if (!payload.connection.signedIn && payload.connection.mode === "remote") {
        resetClientStateForAuthChange({ queryClient, workspaceWs, signedOut: true });
      } else {
        void queryClient.invalidateQueries();
        const wsStatus = workspaceWs.getStatus();
        if (wsStatus !== "idle" && wsStatus !== "closed") {
          workspaceWs.reconnect();
        }
      }

      if (payload.connection.signedIn) {
        const currentTab = getActiveTab(useTabStore.getState());
        const currentPath =
          currentTab.history[currentTab.historyIndex] ?? "/";
        if (currentPath.startsWith("/signin")) {
          activeNavigateRef.current?.("/");
        }
      }
    });
  }, [
    activeNavigateRef,
    platform.apiBaseUrl,
    platform.wsBaseUrl,
    queryClient,
    workspaceWs,
  ]);

  return null;
}

export function App(): React.JSX.Element {
  const platform = React.useMemo(() => createDesktopPlatformAdapter(), []);
  const activeTab = useTabStore(getActiveTab);
  const activeNavigateRef = React.useRef<((to: string) => void) | null>(null);

  // Sync OS window title with active tab title (the build profile's app name, TON-190)
  React.useEffect(() => {
    if (typeof document !== "undefined") {
      const appName = window.ton618Desktop?.runtimeConfig.productName || "TON 618";
      document.title =
        activeTab.title && activeTab.title !== "TON 618" && activeTab.title !== appName
          ? `${activeTab.title} — ${appName}`
          : appName;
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
        <DesktopAuthSync activeNavigateRef={activeNavigateRef} />
      </SilentErrorBoundary>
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
            {/* Inert in local mode; gates remote servers until signed in */}
            <AuthGate>
              <SectionErrorBoundary>
                <CommandPalette />
              </SectionErrorBoundary>
              <Ton618Shell>
                {/* Resets on route change; a crashing page never white-screens the app */}
                <RouteErrorBoundary>
                  <Ton618Routes />
                </RouteErrorBoundary>
              </Ton618Shell>
            </AuthGate>
          </AppErrorBoundary>
          {/* Developer devtool: Vite dev builds and dev-auth servers only; outside AuthGate */}
          <SilentErrorBoundary>
            <DevTool
              kind="desktop"
              viteDev={window.ton618Desktop?.runtimeConfig?.isPackaged === false}
              build={platform.appVersion}
              apiBaseUrl={platform.apiBaseUrl}
            />
          </SilentErrorBoundary>
        </DesktopNavigationProvider>
      </MemoryRouter>
      <Toaster position="bottom-right" />
    </CoreProvider>
  );
}

export default App;
