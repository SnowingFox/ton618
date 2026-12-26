import * as React from "react";
import {
  Activity, ArrowDownCircle, BarChart3, Blocks, ChevronRight, CircleUser, Cpu,
  CreditCard, GitBranch, KeyRound, Keyboard, Palette, Plug, Search, Server,
  SlidersHorizontal, Sparkles, Users, X,
} from "lucide-react";
import { usePlatform, useUpdaterStore } from "@ton618/core";
import { Button, Input, Kbd, cn } from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { useShownIntegrations } from "./integrations/settings-integrations";
import { settingsNavigation, type SettingsScope } from "./settings-registry";

const PAGE_ICONS: Record<string, React.ComponentType<{ className?: string }>> = {
  general: SlidersHorizontal,
  account: CircleUser,
  workspace: Users,
  integrations: Blocks,
  "account-integrations": Blocks,
  appearance: Palette,
  shortcuts: Keyboard,
  models: Sparkles,
  harnesses: Cpu,
  mcp: Plug,
  machines: Server,
  git: GitBranch,
  "api-keys": KeyRound,
  usage: BarChart3,
  billing: CreditCard,
  diagnostics: Activity,
  updates: ArrowDownCircle,
};

export function SettingsNavigation({
  scope, activePath, compact,
}: {
  scope: SettingsScope;
  activePath?: string;
  compact: boolean;
}): React.JSX.Element {
  const nav = useNavigation();
  const { answerAds } = usePlatform();
  const updateState = useUpdaterStore((s) => s.status.state);
  const hasPendingUpdate = updateState === "downloaded" || updateState === "available";
  const [search, setSearch] = React.useState("");
  const clearSearch = () => setSearch("");
  const searchRef = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    if (compact) return;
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
  }, [compact]);

  const { groups, rows, destination } = settingsNavigation(
    scope,
    search,
    Boolean(answerAds?.live || answerAds?.sample),
    useShownIntegrations(),
  );

  return (
    <nav
      aria-label="Settings"
      className={cn(
        "flex min-h-0 flex-col gap-3 pt-4 select-none",
        compact ? "flex-1 px-4" : "w-[240px] shrink-0 border-r-[0.5px] border-border-1 px-3",
      )}
    >
      <div className="relative flex shrink-0 items-center">
        <Search className="pointer-events-none absolute left-2.5 size-3.5 text-muted-foreground-2" />
        <Input
          ref={searchRef}
          type="search"
          aria-keyshortcuts={compact ? undefined : "/"}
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
          aria-label="Search all settings"
          placeholder="Search all settings"
          className={cn(
            "peer h-8 rounded-[7px] border-border-1 bg-card px-8 text-[12.5px] [&::-webkit-search-cancel-button]:hidden",
            compact && "h-10 rounded-lg text-[16px]",
          )}
        />
        {!compact && !search && (
          <Kbd aria-hidden="true" className="absolute right-2 h-[18px] min-w-[17px] border-[0.5px] bg-secondary/50 font-normal text-muted-foreground-2 peer-focus:hidden">
            /
          </Kbd>
        )}
        {search && (
          <Button
            size="icon-xs" variant="ghost" aria-label="Clear search"
            className="absolute right-1 text-muted-foreground-2"
            onClick={clearSearch}
          >
            <X className="size-3.5" />
          </Button>
        )}
      </div>
      <div
        key={search.trim() ? "results" : scope}
        className="scroll-fade-y -mx-1 flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto overscroll-contain px-1 pb-[max(1.5rem,env(safe-area-inset-bottom))]"
      >
        {!groups.length && (
          <div className="py-6 text-center text-caption text-muted-foreground-2">
            No matching settings
          </div>
        )}
        {groups.map((group, index) => (
          <div key={group.label} className="flex flex-col gap-1">
            {(index > 0 || search.trim()) && (
              <div className="px-2.5 text-[11px] font-medium text-muted-foreground-2">
                {group.label}
              </div>
            )}
            <div className={cn(
              "flex flex-col",
              compact
                ? "divide-y divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card"
                : "gap-0.5",
            )}>
              {group.pages.map((page) => {
                const Icon = PAGE_ICONS[page.slug] ?? SlidersHorizontal;
                const active = activePath === page.path;
                return (
                  <AppLink
                    key={page.slug}
                    to={page.path}
                    onClick={clearSearch}
                    aria-current={active ? "page" : undefined}
                    className={cn(
                      "flex min-w-0 items-center gap-2.5 transition-colors",
                      compact
                        ? "min-h-12 px-3 text-label text-foreground active:bg-secondary"
                        : "h-[30px] rounded-[6px] px-2.5 text-[13px] font-normal",
                      !compact && (active
                        ? "bg-secondary font-medium text-foreground"
                        : "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground"),
                    )}
                  >
                    <Icon className={cn("shrink-0", compact ? "size-4 text-muted-foreground-1" : "size-3.5")} />
                    <span className="min-w-0 flex-1 truncate">{page.title}</span>
                    {page.slug === "updates" && hasPendingUpdate && (
                      <span aria-label="Update available" className="size-1.5 shrink-0 rounded-full bg-success" />
                    )}
                    {compact && <ChevronRight className="size-4 shrink-0 text-muted-foreground-3" />}
                  </AppLink>
                );
              })}
            </div>
          </div>
        ))}

        {rows.length > 0 && (
          <div className="flex flex-col gap-0.5 border-t border-border-1 pt-3">
            <div className="px-2.5 text-[11px] font-medium text-muted-foreground-2">
              Matching options
            </div>
            {rows.map((hit) => (
              <AppLink
                key={`${hit.page.slug}-${hit.title}`}
                to={hit.path}
                onClick={clearSearch}
                className={cn(
                  "flex flex-col rounded-md px-2 py-1.5 transition-colors hover:bg-secondary",
                  compact && "min-h-12 justify-center active:bg-secondary",
                )}
              >
                <span className="truncate text-caption font-medium">{hit.title}</span>
                <span className="truncate text-micro text-muted-foreground-2">
                  {hit.scope === "account" ? "Account" : "Workspace"} · {hit.page.title}
                </span>
              </AppLink>
            ))}
          </div>
        )}
      </div>
    </nav>
  );
}
