import * as React from "react";
import { PanelLeft } from "lucide-react";
import { usePlatform, useShellStore } from "@ton618/core";
import {
  Button, PageTopBar, Tooltip, TooltipContent, TooltipTrigger, cn, type PageCrumb } from "@ton618/ui";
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
  /** Breadcrumb trail (muted parent › current); takes precedence over `title`. */
  crumbs?: readonly PageCrumb[];
  leading?: React.ReactNode;
  actions?: React.ReactNode;
  transparent?: boolean;
  bordered?: boolean;
  className?: string;
  children?: React.ReactNode;
}

/**
 * The app's page top bar (TON-171, owner: 「site 的 header」). It renders `PageTopBar` from
 * `@ton618/ui` (sticky, 44px, panel background, 0.5px bottom hairline, 13px medium title or
 * breadcrumb, small ghost actions on the right) and adds what only the shell knows: the
 * mobile menu button, the sidebar toggle while the sidebar is collapsed, the macOS traffic
 * light inset, and trailing controls a wrapping route injects through `TopBarTrailing`.
 */
export function TopBar({
  title,
  crumbs,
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

  const shellLeading = (
    <>
      {mobile && (
        <HeaderIconButton
          label="Open menu"
          onClick={mobile.openMobileSidebar}
          className="md:hidden"
        >
          <PanelLeft />
        </HeaderIconButton>
      )}
      {!sidebarOpen && (
        <HeaderIconButton
          label="Open sidebar"
          tooltip="Toggle sidebar"
          shortcut="⌘B"
          onClick={toggleSidebar}
          className="hidden md:inline-flex"
        >
          <PanelLeft />
        </HeaderIconButton>
      )}
      {leading}
    </>
  );

  return (
    <PageTopBar
      leading={shellLeading}
      title={title}
      crumbs={crumbs}
      actions={
        actions || trailing ? (
          <>
            {actions}
            {trailing}
          </>
        ) : undefined
      }
      className={cn(
        transparent && "bg-transparent",
        !bordered && "border-b-transparent",
        needsTrafficLightPad && "pl-[78px]",
        className,
      )}
    >
      {children}
    </PageTopBar>
  );
}

/**
 * A small flat icon action for a page header (TON-161, TON-171): 28px ghost, 4px radius like the
 * button family, icon-sm muted glyph, no fill or border, tooltip below.
 * Page headers use these instead of filled buttons or search strips: search, +, filter, view.
 * Renders a link when `to` is set, else a button; `pressed` marks a toggle that is on.
 */
export function HeaderIconButton({
  label,
  tooltip,
  shortcut,
  pressed,
  onClick,
  children,
  className,
  "data-slot": dataSlot,
}: {
  label: string;
  /** Tooltip text when it should differ from the accessible label. */
  tooltip?: string;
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
          <Button variant="ghost"
            type="button"
            aria-label={label}
            aria-pressed={pressed}
            data-slot={dataSlot}
            onClick={onClick}
            className={cn(
              "inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-[4px] transition-colors duration-100 outline-none focus-visible:ring-2 focus-visible:ring-ring/25 active:brightness-97 [&_svg]:size-(--icon-sm)",
              pressed
                ? "bg-secondary text-foreground"
                : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
              className,
            )}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent side="bottom">
        {tooltip ?? label}
        {shortcut ? <span className="ml-1.5 text-muted-foreground-3">{shortcut}</span> : null}
      </TooltipContent>
    </Tooltip>
  );
}
