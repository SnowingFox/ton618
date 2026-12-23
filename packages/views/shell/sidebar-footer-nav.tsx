import * as React from "react";
import { CalendarClock, CircleDashed, FolderKanban, List } from "lucide-react";
import { useIssues } from "@ton618/core";
import { SlideIndicator, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";

/** Count kinds a footer item can show; each is computed once inside SidebarFooterNav. */
export type SidebarFooterBadgeKind = "issues";

export interface SidebarFooterItem {
  to: string;
  label: string;
  icon: React.ComponentType<{ className?: string }>;
  match: (pathname: string) => boolean;
  /** Optional count shown as a tiny number on the icon. */
  badge?: SidebarFooterBadgeKind;
}

/**
 * Pages reached from the sidebar's bottom row (TON-160 / TON-161), as small icon buttons between
 * the account block and Settings: Threads, Issues, Projects, Automations. The top nav keeps Devices and Fleet.
 */
export const SIDEBAR_FOOTER_ITEMS: readonly SidebarFooterItem[] = [
  {
    // The whole workspace's threads (TON-161); /threads/:id is a thread, not this page.
    to: "/threads",
    label: "Threads",
    icon: List,
    match: (p) => p === "/threads" || p === "/threads/",
  },
  {
    to: "/issues",
    label: "Issues",
    icon: CircleDashed,
    match: (p) => p.startsWith("/issues"),
    badge: "issues",
  },
  {
    to: "/projects",
    label: "Projects",
    icon: FolderKanban,
    match: (p) => p.startsWith("/projects"),
  },
  {
    // Scheduled runs (TON-168); also a tab on the Captains page.
    to: "/automations",
    label: "Automations",
    icon: CalendarClock,
    match: (p) => p.startsWith("/automations") || p.startsWith("/captains/automations"),
  },
];

/** Issues waiting on the owner (needs_you); 0 while loading. */
function useIssuesNeedingYou(enabled: boolean): number {
  const query = useIssues({ status: "needs_you", limit: 50 }, { enabled });
  return query.data?.length ?? 0;
}

export function SidebarFooterNav({
  items = SIDEBAR_FOOTER_ITEMS,
  onNavigate,
}: {
  items?: readonly SidebarFooterItem[];
  onNavigate?: () => void;
}): React.JSX.Element | null {
  const nav = useNavigation();
  const issuesCount = useIssuesNeedingYou(items.some((i) => i.badge === "issues"));
  if (items.length === 0) return null;
  const counts: Record<SidebarFooterBadgeKind, number> = { issues: issuesCount };
  const activeKey = items.find((i) => i.match(nav.pathname))?.to ?? null;

  return (
    <nav
      aria-label="More"
      data-slot="sidebar-footer-nav"
      className="relative flex min-w-0 flex-1 items-center justify-evenly gap-0.5"
    >
      {/* One plate slides to the active page instead of each button lighting up on its own. */}
      <SlideIndicator
        activeKey={activeKey}
        className="top-0 h-7 rounded-md bg-row-active"
      />
      {items.map((item) => {
        const Icon = item.icon;
        const active = item.match(nav.pathname);
        const count = item.badge ? counts[item.badge] : 0;
        return (
          <Tooltip key={item.to}>
            <TooltipTrigger
              render={
                <AppLink
                  to={item.to}
                  onClick={onNavigate}
                  aria-label={count > 0 ? `${item.label}, ${count} need you` : item.label}
                  aria-current={active ? "page" : undefined}
                  data-indicator-key={item.to}
                  className={cn(
                    "relative inline-flex size-7 shrink-0 focus-visible:ring-1 focus-visible:ring-ring/40 items-center justify-center rounded-md transition-colors",
                    active
                      ? "text-foreground"
                      : "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground",
                  )}
                />
              }
            >
              <Icon className="size-4" />
              {count > 0 && (
                <span
                  data-slot="sidebar-footer-badge"
                  aria-hidden="true"
                  className="absolute -top-px -right-px inline-flex h-3.5 min-w-3.5 items-center justify-center rounded-full bg-foreground px-[3px] text-[9px] leading-none font-medium text-background tabular-nums ring-2 ring-chrome"
                >
                  {count > 9 ? "9+" : count}
                </span>
              )}
            </TooltipTrigger>
            <TooltipContent side="top">{item.label}</TooltipContent>
          </Tooltip>
        );
      })}
    </nav>
  );
}
