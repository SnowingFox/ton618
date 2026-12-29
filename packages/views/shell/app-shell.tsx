import * as React from "react";
import {
  clampSidebarWidth,
  useShellStore,
  useWorkspaceStore,
} from "@ton618/core";
import { Sheet, SheetContent, TooltipProvider, cn } from "@ton618/ui";
import { CaptainDialogHost } from "../captains/captain-dialog";
import { DeleteCaptainDialogHost } from "../captains/delete-captain-question";
import { SharedWorkDialogHost } from "../cloud/shared-work-dialog";
import { DeleteSandboxDialogHost } from "../thread/delete-with-sandbox";
import { NewWorkstreamDialogHost } from "../workstreams/new-workstream-dialog";
import { CaptainSettingsHost } from "../captains/captain-settings";
import { GrainOverlay } from "../common/grain-overlay";
import { FloatingJobsIndicator } from "../jobs/jobs-indicator";
import { botIdFromPathname, useNavigation } from "../navigation";
import { SettingsNavigation } from "../settings/settings-navigation";
import { UpdateNotification } from "../updates/update-notification";
import { LinkedAccountNoticesHost } from "../settings/connectors/linked-account-notices-host";
import { AddThisComputerPromptHost } from "../machines/add-this-computer-prompt";
import { ShellMobileContext } from "./mobile-context";
import { SectionErrorBoundary } from "./route-error-boundary";
import { MainSidebar } from "./sidebar";
import { NewThreadPalette } from "../threads/new-thread-palette";
import { MagpieGuideHost } from "../setup/magpie-guide";

export { botIdFromPathname };

export interface Ton618ShellProps {
  children: React.ReactNode;
  className?: string;
}

export function Ton618Shell({
  children,
  className,
}: Ton618ShellProps): React.JSX.Element {
  const nav = useNavigation();
  const sidebarOpen = useShellStore((s) => s.sidebarOpen);
  const toggleSidebar = useShellStore((s) => s.toggleSidebar);
  const toggleWorkspacePanel = useShellStore((s) => s.toggleWorkspacePanel);
  const toggleBotWorkspacePanel = useShellStore((s) => s.toggleBotWorkspacePanel);
  const sidebarWidth = useShellStore((s) => s.sidebarWidth);
  const setSidebarWidth = useShellStore((s) => s.setSidebarWidth);
  const toggleCommandMenu = useShellStore((s) => s.toggleCommandMenu);

  // These dialogs keep their text while they close, and it can name a private captain: another reader gets new ones.
  const reader = useWorkspaceStore((s) => s.scopeRevision);

  const [isResizing, setIsResizing] = React.useState(false);
  const [mobileOpen, setMobileOpen] = React.useState(false);

  // Sync `--sidebar-width` CSS custom property
  React.useEffect(() => {
    if (typeof document !== "undefined") {
      document.documentElement.style.setProperty(
        "--sidebar-width",
        `${sidebarWidth}px`,
      );
    }
  }, [sidebarWidth]);

  // Global keyboard shortcuts
  React.useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey)) return;
      const key = event.key.toLowerCase();

      if (key === "k") {
        event.preventDefault();
        toggleCommandMenu();
      } else if (key === "n" && !event.shiftKey) {
        event.preventDefault();
        nav.push("/new");
      } else if (key === ",") {
        event.preventDefault();
        nav.push("/settings/general");
      } else if (key === "b" && event.shiftKey) {
        const botId = botIdFromPathname(nav.pathname);
        if (botId) {
          event.preventDefault();
          toggleBotWorkspacePanel(botId);
        } else if (nav.pathname.startsWith("/threads/")) {
          event.preventDefault();
          toggleWorkspacePanel("thread");
        }
      } else if (key === "b") {
        event.preventDefault();
        toggleSidebar();
      }
    };

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [nav, toggleCommandMenu, toggleSidebar, toggleWorkspacePanel, toggleBotWorkspacePanel]);

  // Pointer-captured resize handle
  const handleResizePointerDown = (
    event: React.PointerEvent<HTMLDivElement>,
  ) => {
    event.preventDefault();
    const target = event.currentTarget;
    target.setPointerCapture(event.pointerId);
    setIsResizing(true);

    const startX = event.clientX;
    const startWidth = sidebarWidth;

    const onMove = (moveEvent: PointerEvent) => {
      const next = clampSidebarWidth(startWidth + (moveEvent.clientX - startX));
      setSidebarWidth(next);
    };

    const onUp = () => {
      setIsResizing(false);
      target.removeEventListener("pointermove", onMove);
      target.removeEventListener("pointerup", onUp);
      target.removeEventListener("pointercancel", onUp);
    };

    target.addEventListener("pointermove", onMove);
    target.addEventListener("pointerup", onUp);
    target.addEventListener("pointercancel", onUp);
  };

  const mobileCtx = React.useMemo(
    () => ({ openMobileSidebar: () => setMobileOpen(true) }),
    [],
  );

  // In Settings the list of settings stands where the sidebar is, also when that is collapsed (TON-622).
  // Admin has its own left nav.
  const inSettings = /^\/settings(\/|$)/i.test(nav.pathname);
  const showDesktopSidebar = inSettings || (sidebarOpen && !nav.pathname.startsWith("/admin"));

  // The arrow in Settings leads back to where the person was.
  const [beforeSettings, setBeforeSettings] = React.useState("/new");
  const search = nav.searchParams.toString();
  const here = `${nav.pathname}${search ? `?${search}` : ""}${nav.hash}`;
  if (!inSettings && beforeSettings !== here) setBeforeSettings(here);

  return (
    <TooltipProvider>
      <ShellMobileContext.Provider value={mobileCtx}>
        <div
          data-slot="ton618-shell"
          className={cn(
            "flex h-dvh w-full overflow-hidden bg-chrome pt-[var(--shell-top,0px)]",
            isResizing && "cursor-col-resize select-none",
            className,
          )}
        >
        {/* Desktop Collapsible Resizable Main Sidebar */}
        {showDesktopSidebar && (
          <div
            className="relative hidden h-full shrink-0 md:flex"
            style={{ width: `${sidebarWidth}px` }}
          >
            <SectionErrorBoundary>
              {inSettings ? (
                <SettingsNavigation backTo={beforeSettings} className="w-full" />
              ) : (
                <MainSidebar className="w-full" />
              )}
            </SectionErrorBoundary>

            {/* Resize handle */}
            <div
              role="separator"
              aria-orientation="vertical"
              aria-label="Resize sidebar"
              onPointerDown={handleResizePointerDown}
              onDoubleClick={() => setSidebarWidth(240)}
              className="absolute top-0 right-0 z-20 h-full w-1.5 cursor-col-resize pointer-coarse:hidden"
            />
          </div>
        )}

        {/* Mobile Drawer Sidebar (full height, clears the notch / home indicator) */}
        <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
          <SheetContent
            side="left"
            showCloseButton={false}
            className="gap-0 bg-chrome p-0 pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)] data-[side=left]:h-dvh data-[side=left]:w-[min(86vw,320px)] data-[side=left]:sm:max-w-[320px] md:hidden"
          >
            <MainSidebar
              className="w-full"
              onCloseMobile={() => setMobileOpen(false)}
            />
          </SheetContent>
        </Sheet>

        {/* Floating bg-panel Card */}
        <main
          data-slot="ton618-panel"
          className={cn(
            "relative isolate flex min-w-0 flex-1 flex-col overflow-hidden bg-panel md:my-2 md:mr-2 md:rounded-[var(--radius-panel)] md:border-[0.5px] md:border-[var(--card-hairline)] md:shadow-[var(--sh-card)]",
            // Phones / small tablets: edge-to-edge panel; content clears the notch,
            // home indicator and landscape side insets.
            "max-md:pt-[env(safe-area-inset-top)] max-md:pr-[env(safe-area-inset-right)] max-md:pb-[env(safe-area-inset-bottom)] max-md:pl-[env(safe-area-inset-left)]",
            !showDesktopSidebar && "md:ml-2",
          )}
        >
          <GrainOverlay />
          <div className="relative z-10 flex min-h-0 flex-1 flex-col overflow-hidden">
            {children}
          </div>
        </main>

        {/* Background jobs as a floating pill: always below md (the sidebar is a
            drawer there), and on desktop while the sidebar is collapsed. */}
        <SectionErrorBoundary>
          <FloatingJobsIndicator desktop={!showDesktopSidebar} />
        </SectionErrorBoundary>
        <SectionErrorBoundary>
          <CaptainDialogHost />
          <DeleteCaptainDialogHost key={`DeleteCaptainDialogHost-${reader}`} />
          <DeleteSandboxDialogHost key={`DeleteSandboxDialogHost-${reader}`} />
          <SharedWorkDialogHost />
          <NewWorkstreamDialogHost />
        </SectionErrorBoundary>
        <SectionErrorBoundary>
          <CaptainSettingsHost />
        </SectionErrorBoundary>
        <SectionErrorBoundary>
          <UpdateNotification />
        </SectionErrorBoundary>
        <SectionErrorBoundary>
          <LinkedAccountNoticesHost />
        </SectionErrorBoundary>
        <SectionErrorBoundary>
          <AddThisComputerPromptHost />
        </SectionErrorBoundary>
        <SectionErrorBoundary>
          <NewThreadPalette />
          <MagpieGuideHost />
        </SectionErrorBoundary>
        </div>
      </ShellMobileContext.Provider>
    </TooltipProvider>
  );
}

export type { MainSidebarProps } from "./sidebar";
export { MainSidebar } from "./sidebar";
export { TopBar, TopBarTrailing, type TopBarProps } from "./topbar";
export { CommandPalette } from "./command-palette";
export {
  AppErrorBoundary,
  CalmErrorFallback,
  RouteErrorBoundary,
  SectionErrorBoundary,
  SilentErrorBoundary,
  type RouteErrorBoundaryProps,
} from "./route-error-boundary";
