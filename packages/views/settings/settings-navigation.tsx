import * as React from "react";
import { ArrowLeft, Search, X } from "lucide-react";
import { useBillingMode, usePlatform, useUpdaterStore } from "@ton618/core";
import { Button, Input, cn } from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { SidebarScrollArea } from "../shell/sidebar-scroll-area";
import { useShownIntegrations } from "./integrations/settings-integrations";
import { SettingsAccountRow } from "./settings-account-row";
import { settingsPageIcon } from "./settings-page-icons";
import { activeSettingsPage, settingsNavigation } from "./settings-registry";
import { settingsRole, useSettingsWorkspace } from "./settings-workspace";

/**
 * The list of Settings (TON-622). From `md` up it stands where the app's sidebar is, with the same
 * width; on a phone it is a page of its own (`touch`), with taller rows.
 */
export function SettingsNavigation({
  backTo = "/new", touch = false, className,
}: {
  /** Where the arrow leads. */
  backTo?: string;
  touch?: boolean;
  className?: string;
}): React.JSX.Element {
  const nav = useNavigation();
  const platform = usePlatform();
  const { answerAds } = platform;
  const updateState = useUpdaterStore((s) => s.status.state);
  const hasPendingUpdate = updateState === "downloaded" || updateState === "available";
  const integrations = useShownIntegrations();
  const billing = useBillingMode();
  const [search, setSearch] = React.useState("");
  const clearSearch = () => setSearch("");
  const searchRef = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    if (touch) return;
    const focusSearch = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.defaultPrevented || event.isComposing ||
          event.ctrlKey || event.metaKey || event.altKey) return;
      const target = event.target;
      if (target instanceof HTMLElement && (target.isContentEditable ||
          target.closest('input, textarea, select, [role="textbox"], [role="combobox"]'))) return;
      if (document.querySelector('[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]')) return;
      event.preventDefault();
      searchRef.current?.focus();
    };
    window.addEventListener("keydown", focusSearch);
    return () => window.removeEventListener("keydown", focusSearch);
  }, [touch]);

  const { groups, rows, destination } = settingsNavigation(search, {
    ads: Boolean(answerAds?.live || answerAds?.sample),
    admin: settingsRole(useSettingsWorkspace()).canAdmin,
    billing,
    integrations,
  });
  const activePath = touch ? undefined : activeSettingsPage(nav.pathname, integrations)?.path;
  const rowClass = cn(
    "flex shrink-0 items-center gap-2 rounded-[6px] px-2 font-medium outline-none transition-colors duration-100 select-none focus-visible:ring-2 focus-visible:ring-ring/25 focus-visible:ring-inset motion-reduce:transition-none",
    touch ? "h-11 text-body active:bg-row-active" : "h-7 text-label",
  );
  const idle = "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground";

  return (
    <nav
      aria-label="Settings"
      data-slot="settings-navigation"
      className={cn("flex min-h-0 flex-col text-sidebar-foreground", touch ? "flex-1" : "h-full bg-chrome", className)}
    >
      <div
        className={cn(
          "desktop-drag-region flex h-11 shrink-0 items-center px-2",
          platform.isDesktop && platform.os === "macos" && "pl-[74px]",
        )}
      >
        <AppLink to={backTo} aria-label="Leave Settings" className={cn(rowClass, idle, "desktop-no-drag min-w-0 flex-1")}>
          <ArrowLeft className="size-3.5 shrink-0" strokeWidth={1.75} />
          <span className="truncate">Settings</span>
        </AppLink>
      </div>
      <div className="relative flex shrink-0 items-center px-2 pb-1">
        <Search className="pointer-events-none absolute left-4 size-3.5 text-muted-foreground-2" strokeWidth={1.75} />
        <Input
          ref={searchRef}
          type="search"
          aria-keyshortcuts={touch ? undefined : "/"}
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) return;
            if (e.key === "Escape") clearSearch();
            if (e.key === "Enter" && search.trim() && destination) {
              nav.push(destination);
              clearSearch();
            }
          }}
          aria-label="Search settings"
          placeholder="Search settings"
          className={cn(
            "bg-card px-7.5 [&::-webkit-search-cancel-button]:hidden",
            touch ? "h-10 text-[16px]" : "h-7",
          )}
        />
        {search && (
          <Button size="icon-xs" variant="ghost" aria-label="Clear search" className="absolute right-3 text-muted-foreground-2" onClick={clearSearch}>
            <X className="size-3.5" />
          </Button>
        )}
      </div>
      <SidebarScrollArea contentClassName="flex flex-col gap-4 px-2 pt-1 pb-3">
        {!groups.length && <div className="px-2 py-1.5 text-label text-muted-foreground-2">No matching settings</div>}
        {groups.map((group) => (
          <div key={group.id} className="flex flex-col gap-px">
            {group.label && <GroupLabel>{group.label}</GroupLabel>}
            {group.pages.map((page) => {
              const Icon = settingsPageIcon(page.slug);
              const active = activePath === page.path;
              return (
                <AppLink
                  key={page.slug}
                  to={page.path}
                  onClick={clearSearch}
                  aria-current={active ? "page" : undefined}
                  className={cn(rowClass, active ? "bg-row-active text-foreground" : idle)}
                >
                  <Icon className={cn("shrink-0", touch ? "size-4" : "size-3.5")} strokeWidth={1.75} />
                  <span className="min-w-0 flex-1 truncate">{page.title}</span>
                  {page.slug === "updates" && hasPendingUpdate && (
                    <span aria-label="Update available" className="size-1.5 shrink-0 rounded-full bg-success" />
                  )}
                </AppLink>
              );
            })}
          </div>
        ))}
        {rows.length > 0 && (
          <div className="flex flex-col gap-px">
            <GroupLabel>On the pages</GroupLabel>
            {rows.map((hit) => (
              <AppLink key={`${hit.page.slug}-${hit.title}`} to={hit.path} onClick={clearSearch} className={cn(rowClass, idle)}>
                <span className="min-w-0 truncate">{hit.title}</span>
                <span className="ml-auto shrink-0 text-caption font-normal text-muted-foreground-2">{hit.page.heading ?? hit.page.title}</span>
              </AppLink>
            ))}
          </div>
        )}
      </SidebarScrollArea>
      <SettingsAccountRow touch={touch} />
    </nav>
  );
}

function GroupLabel({ children }: { children: React.ReactNode }): React.JSX.Element {
  return <div className="flex h-7 items-center px-2 text-caption font-medium text-muted-foreground-2 select-none">{children}</div>;
}
