import * as React from "react";
import { PanelLeft } from "lucide-react";
import { usePlatform, useShellStore } from "@ton618/core";
import { Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { useShellMobile } from "./mobile-context";

/**
 * Lets a route that wraps another page's TopBar append its own trailing
 * controls (e.g. the Captain page adds a "Crew" button to the thread TopBar
 * below `lg`) without that page knowing about it.
 */
const TopBarTrailingContext = React.createContext<React.ReactNode>(null);

export function TopBarTrailing({
  value,
  children,
}: {
  value: React.ReactNode;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <TopBarTrailingContext.Provider value={value}>
      {children}
    </TopBarTrailingContext.Provider>
  );
}

export interface TopBarProps {
  title?: React.ReactNode;
  leading?: React.ReactNode;
  actions?: React.ReactNode;
  transparent?: boolean;
  bordered?: boolean;
  className?: string;
  children?: React.ReactNode;
}

export function TopBar({
  title,
  leading,
  actions,
  transparent = false,
  bordered = true,
  className,
  children,
}: TopBarProps): React.JSX.Element {
  const platform = usePlatform();
  const sidebarOpen = useShellStore((s) => s.sidebarOpen);
  const toggleSidebar = useShellStore((s) => s.toggleSidebar);
  const mobile = useShellMobile();
  const trailing = React.useContext(TopBarTrailingContext);

  // When sidebar is collapsed on macOS desktop, leave breathing room for traffic lights
  const needsTrafficLightPad =
    !sidebarOpen && platform.isDesktop && platform.os === "macos";

  return (
    <header
      data-slot="topbar"
      className={cn(
        "desktop-drag-region sticky top-0 z-10 flex h-11 shrink-0 items-center justify-between gap-2 px-3 select-none",
        !transparent && "bg-panel/90 backdrop-blur-xs",
        bordered && "border-b-[0.5px] border-border-1",
        needsTrafficLightPad && "pl-[78px]",
        className,
      )}
    >
      <div className="desktop-no-drag flex min-w-0 flex-1 items-center gap-2">
        {mobile && (
          <button
            type="button"
            onClick={mobile.openMobileSidebar}
            aria-label="Open menu"
            className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground md:hidden"
          >
            <PanelLeft className="size-4" />
          </button>
        )}

        {!sidebarOpen && (
          <Tooltip>
            <TooltipTrigger
              render={
                <button
                  type="button"
                  onClick={toggleSidebar}
                  aria-label="Open sidebar"
                  className="hidden size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground md:inline-flex"
                />
              }
            >
              <PanelLeft className="size-4" />
            </TooltipTrigger>
            <TooltipContent side="bottom">Toggle sidebar (⌘B)</TooltipContent>
          </Tooltip>
        )}

        {leading}

        {title && (
          <div className="flex min-w-0 items-center gap-2 text-label font-medium text-foreground">
            {title}
          </div>
        )}

        {children}
      </div>

      {(actions || trailing) && (
        <div className="desktop-no-drag flex shrink-0 items-center gap-1.5">
          {actions}
          {trailing}
        </div>
      )}
    </header>
  );
}

/**
 * A small flat icon action for a page header (TON-161): 28px, no fill, no border, tooltip below.
 * Page headers use these instead of filled buttons or search strips: search, +, filter, view.
 * Renders a link when `to` is set, else a button; `pressed` marks a toggle that is on.
 */
export function HeaderIconButton({
  label,
  shortcut,
  pressed,
  onClick,
  children,
  className,
  "data-slot": dataSlot,
}: {
  label: string;
  shortcut?: string;
  pressed?: boolean;
  onClick?: () => void;
  children: React.ReactNode;
  className?: string;
  "data-slot"?: string;
}): React.JSX.Element {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <button
            type="button"
            aria-label={label}
            aria-pressed={pressed}
            data-slot={dataSlot}
            onClick={onClick}
            className={cn(
              "inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/25 [&_svg]:size-3.5",
              pressed
                ? "bg-row-active text-foreground"
                : "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground",
              className,
            )}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent side="bottom">
        {label}
        {shortcut ? <span className="ml-1.5 text-muted-foreground-3">{shortcut}</span> : null}
      </TooltipContent>
    </Tooltip>
  );
}
