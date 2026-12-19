import * as React from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import {
  Activity,
  ArrowDownCircle,
  ArrowLeft,
  BarChart3,
  Blocks,
  CircleUser,
  ChevronRight,
  Cpu,
  CreditCard,
  GitBranch,
  KeyRound,
  Keyboard,
  Palette,
  Plug,
  Search,
  Server,
  SlidersHorizontal,
  Sparkles,
  Users,
} from "lucide-react";
import { usePlatform, useUpdaterStore } from "@ton618/core";
import { PageTopBar, cn, fieldFocusWithin, type PageCrumb } from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { AccountSettings } from "./account-settings";
import { AppearanceSettings } from "./appearance-settings";
import { ApiKeysSettings } from "./api-keys-settings";
import { BillingSettings } from "./billing-settings";
import { LarkIntegrationPage } from "./connectors/lark-integration-page";
import { GitSettings, MachinesSettings } from "./machines-settings";
import { DiagnosticsSettings } from "./diagnostics-settings";
import { GeneralSettings } from "./general-settings";
import { GitHubAppCallback } from "./github-settings";
import { HarnessesSettings } from "./harnesses-settings";
import { GitHubIntegrationPage } from "./integrations/github-integration-page";
import { GitHostsIntegrationPage } from "./integrations/git-hosts-page";
import { IntegrationsPage } from "./integrations/integrations-page";
import { McpSettings } from "./mcp-settings";
import { ModelsSettings } from "./models-settings";
import { COMPACT_QUERY, useMediaQuery } from "./responsive";
import { COMPACT_BAR, CompactBack } from "./compact-bar";
import { SettingsErrorBoundary } from "./settings-error-boundary";
import {
  SETTINGS_GROUPS,
  SETTINGS_PAGES,
  type SettingsPageEntry,
} from "./settings-registry";
import { ShortcutsSettings } from "./shortcuts-settings";
import { UpdatesSettings } from "./updates-settings";
import { UsageSettings } from "./usage-settings";
import { WorkspaceSettings } from "./workspace-settings";

const PAGE_ICONS: Record<string, React.ComponentType<{ className?: string }>> = {
  general: SlidersHorizontal,
  account: CircleUser,
  workspace: Users,
  integrations: Blocks,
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

function matchesQuery(entry: SettingsPageEntry, q: string): boolean {
  if (!q) return true;
  if (entry.title.toLowerCase().includes(q)) return true;
  if (entry.description.toLowerCase().includes(q)) return true;
  if (entry.groupLabel.toLowerCase().includes(q)) return true;
  return entry.rows.some(
    (r) =>
      r.title.toLowerCase().includes(q) ||
      r.keywords.some((kw) => kw.toLowerCase().includes(q)),
  );
}

/** The page whose path is the longest prefix of pathname (sub-pages light up their parent). */
export function activeSettingsPage(pathname: string): SettingsPageEntry | undefined {
  let best: SettingsPageEntry | undefined;
  for (const page of SETTINGS_PAGES) {
    if (pathname === page.path || pathname.startsWith(`${page.path}/`)) {
      if (!best || page.path.length > best.path.length) best = page;
    }
  }
  return best;
}

/** Pages that live under another page (their parent is the active registry entry). */
const SETTINGS_SUB_PAGES: Readonly<Record<string, string>> = {
  "/settings/integrations/github": "GitHub",
  "/settings/integrations/git-hosts": "GitLab & Self-Hosted Git",
  "/settings/integrations/lark": "Lark / Feishu",
};

export function settingsSubPageTitle(pathname: string): string | undefined {
  return SETTINGS_SUB_PAGES[pathname.replace(/\/+$/, "")];
}

export function SettingsLayout(): React.JSX.Element {
  const nav = useNavigation();
  const platform = usePlatform();
  const [search, setSearch] = React.useState("");

  const q = search.trim().toLowerCase();

  const matchingGroups = React.useMemo(() => {
    return SETTINGS_GROUPS.map((group) => ({
      ...group,
      pages: SETTINGS_PAGES.filter(
        (page) => page.group === group.id && matchesQuery(page, q),
      ),
    })).filter((g) => g.pages.length > 0);
  }, [q]);

  const matchingRows = React.useMemo(() => {
    if (!q) return [];
    const hits: { page: SettingsPageEntry; rowTitle: string }[] = [];
    for (const page of SETTINGS_PAGES) {
      for (const row of page.rows) {
        if (
          row.title.toLowerCase().includes(q) ||
          row.keywords.some((kw) => kw.toLowerCase().includes(q))
        ) {
          hits.push({ page, rowTitle: row.title });
        }
      }
    }
    return hits.slice(0, 8);
  }, [q]);

  const isMacDesktop = platform.isDesktop && platform.os === "macos";
  const wideContent =
    nav.pathname.startsWith("/settings/usage") ||
    nav.pathname.startsWith("/settings/billing");
  const compact = useMediaQuery(COMPACT_QUERY);
  const atIndex = /^\/settings\/?$/.test(nav.pathname);
  const activePage = activeSettingsPage(nav.pathname);
  const subPage = settingsSubPageTitle(nav.pathname);
  const activeTitle = subPage ?? activePage?.title;
  const crumbs: PageCrumb[] = [
    { label: "Settings" },
    ...(activePage
      ? [
          subPage
            ? { label: activePage.title, href: activePage.path, onClick: () => nav.push(activePage.path) }
            : { label: activePage.title },
        ]
      : []),
    ...(subPage ? [{ label: subPage }] : []),
  ];

  const searchField = (
    <div
      className={cn(
        fieldFocusWithin,
        "flex items-center gap-2 rounded-md border-[0.5px] border-input bg-field-bg px-2.5",
        compact ? "h-10 rounded-lg px-3" : "h-[var(--h-control-base)]",
      )}
    >
      <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
      <input
        type="search"
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        placeholder="Search settings"
        className={cn(
          "w-full bg-transparent text-foreground placeholder:text-muted-foreground-2 outline-none [&::-webkit-search-cancel-button]:hidden",
          compact ? "text-[16px]" : "text-caption",
        )}
      />
    </div>
  );

  const navList = (
    <SettingsNavList
      groups={matchingGroups}
      rows={q ? matchingRows : []}
      activePath={compact ? undefined : activePage?.path}
      touch={compact}
      onPickRow={() => setSearch("")}
    />
  );

  const routes = (
    <SettingsErrorBoundary resetKey={nav.pathname}>
    <Routes>
      <Route index element={<Navigate to="general" replace />} />
      <Route path="general" element={<GeneralSettings />} />
      <Route path="account" element={<AccountSettings />} />
      <Route path="workspace" element={<WorkspaceSettings />} />
      <Route path="appearance" element={<AppearanceSettings />} />
      <Route path="shortcuts" element={<ShortcutsSettings />} />
      <Route path="models" element={<ModelsSettings />} />
      <Route path="harnesses" element={<HarnessesSettings />} />
      <Route path="mcp" element={<McpSettings />} />
      <Route path="integrations" element={<IntegrationsPage />} />
      <Route path="integrations/github" element={<GitHubIntegrationPage />} />
      <Route path="integrations/git-hosts" element={<GitHostsIntegrationPage />} />
      <Route path="integrations/lark" element={<LarkIntegrationPage />} />
      <Route path="connectors" element={<Navigate to="/settings/integrations/lark" replace />} />
      <Route path="machines" element={<MachinesSettings />} />
      <Route path="devboxes" element={<Navigate to="/settings/machines" replace />} />
      <Route path="git" element={<GitSettings />} />
      <Route path="api-keys" element={<ApiKeysSettings />} />
      <Route path="github" element={<GitHubSettingsRedirect />} />
      <Route path="github-app/callback" element={<GitHubAppCallback />} />
      <Route path="github-app" element={<Navigate to="/settings/integrations/github" replace />} />
      <Route path="usage" element={<UsageSettings />} />
      <Route path="billing" element={<BillingSettings />} />
      <Route path="diagnostics" element={<DiagnosticsSettings />} />
      <Route path="updates" element={<UpdatesSettings />} />
      <Route path="*" element={<Navigate to="general" replace />} />
    </Routes>
    </SettingsErrorBoundary>
  );

  // Phones and narrow windows: list → page push navigation, each page full screen.
  if (compact) {
    if (atIndex) {
      return (
        <div data-slot="settings-layout" className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
          <PageTopBar
            className={COMPACT_BAR}
            leading={<CompactBack to="/new" label="Back to app" />}
            title="Settings"
          />
          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain pt-3 pb-[max(1.5rem,env(safe-area-inset-bottom))]">
            <div className="px-4 pb-4">{searchField}</div>
            <div className="px-2">{navList}</div>
          </div>
        </div>
      );
    }

    return (
      <div data-slot="settings-layout" className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
        <PageTopBar
          className={COMPACT_BAR}
          leading={<CompactBack to="/settings" label="Settings" />}
          title={activeTitle}
        />
        <div className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-contain px-4 py-5 pb-[max(2rem,env(safe-area-inset-bottom))]">
          <div className="mx-auto w-full max-w-2xl min-w-0">{routes}</div>
        </div>
      </div>
    );
  }

  return (
    <div
      data-slot="settings-layout"
      className="flex min-h-0 flex-1 flex-row overflow-hidden"
    >
      {/* Searchable 4-Group Settings Sidebar */}
      <aside className="flex w-[240px] shrink-0 flex-col border-r-[0.5px] border-border-1 select-none">
        {/* Back header (h-11, traffic-light safe on macOS desktop) */}
        <div
          className={cn(
            "desktop-drag-region flex h-11 shrink-0 items-center px-2",
            isMacDesktop && "pl-[74px]",
          )}
        >
          <AppLink
            to="/new"
            className="desktop-no-drag inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-row-hover hover:text-foreground"
          >
            <ArrowLeft className="size-3.5" />
            <span>Back to app</span>
          </AppLink>
        </div>

        {/* Live Search Settings Input */}
        <div className="px-2 pb-2.5">{searchField}</div>

        {/* 4-Group Navigation + Matching Row Hits */}
        <div className="scroll-fade-y flex min-h-0 flex-1 flex-col overflow-y-auto px-2 pb-4">
          {navList}
        </div>
      </aside>

      {/* Active Settings Panel Content */}
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        <PageTopBar crumbs={crumbs} className="px-4" />
        <div className="min-h-0 flex-1 overflow-y-auto px-6 py-6 lg:px-10">
          <div
            className={cn(
              "mx-auto w-full min-w-0 pb-12",
              wideContent ? "max-w-4xl" : "max-w-2xl",
            )}
          >
            {routes}
          </div>
        </div>
      </div>
    </div>
  );
}

/**
 * Old /settings/github links (and a self-hosted app's setup URL, ?installed=1) land on the
 * GitHub integration page with their query.
 */
function GitHubSettingsRedirect(): React.JSX.Element {
  const nav = useNavigation();
  const qs = nav.searchParams.toString();
  return <Navigate to={`/settings/integrations/github${qs ? `?${qs}` : ""}`} replace />;
}

function SettingsNavList({
  groups,
  rows,
  activePath,
  touch,
  onPickRow,
}: {
  groups: readonly { id: string; label: string; pages: SettingsPageEntry[] }[];
  rows: readonly { page: SettingsPageEntry; rowTitle: string }[];
  activePath?: string;
  touch: boolean;
  onPickRow: () => void;
}): React.JSX.Element {
  const updateState = useUpdaterStore((s) => s.status.state);
  const hasPendingUpdate =
    updateState === "downloaded" || updateState === "available";
  return (
    <div className={cn("flex flex-col", touch ? "gap-5" : "gap-4")}>
      {groups.length === 0 ? (
        <div className="px-2 py-6 text-center text-caption text-muted-foreground-2">
          No matching settings
        </div>
      ) : (
        groups.map((group) => (
          <div key={group.id} className="flex flex-col gap-0.5">
            <div className="px-2 py-1 text-micro font-medium text-muted-foreground-2">
              {group.label}
            </div>
            <div className={cn("flex flex-col gap-0.5", touch && "overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card")}>
              {group.pages.map((page, index) => {
                const Icon = PAGE_ICONS[page.slug] ?? SlidersHorizontal;
                const active = activePath === page.path;
                return touch ? (
                  <AppLink
                    key={page.slug}
                    to={page.path}
                    className={cn(
                      "flex min-h-12 items-center gap-3 px-3 text-label text-foreground active:bg-secondary",
                      index > 0 && "border-t border-border-1",
                    )}
                  >
                    <Icon className="size-4 shrink-0 text-muted-foreground-1" />
                    <span className="min-w-0 flex-1 truncate">{page.title}</span>
                    {page.slug === "updates" && hasPendingUpdate && (
                      <span
                        aria-label="Update available"
                        className="size-2 shrink-0 rounded-full bg-success"
                      />
                    )}
                    <ChevronRight className="size-4 shrink-0 text-muted-foreground-3" />
                  </AppLink>
                ) : (
                  <AppLink
                    key={page.slug}
                    to={page.path}
                    className={cn(
                      "flex h-[var(--h-menu-row)] items-center gap-2 rounded-md px-2 text-caption font-medium transition-colors",
                      active
                        ? "bg-row-active text-foreground"
                        : "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground",
                    )}
                  >
                    <Icon className="size-3.5 shrink-0" />
                    <span className="truncate">{page.title}</span>
                    {page.slug === "updates" && hasPendingUpdate && (
                      <span
                        aria-label="Update available"
                        className="ml-auto size-1.5 shrink-0 rounded-full bg-success"
                      />
                    )}
                  </AppLink>
                );
              })}
            </div>
          </div>
        ))
      )}

      {rows.length > 0 && (
        <div className="flex flex-col gap-0.5 border-t border-border-1 pt-3">
          <div className="px-2 py-1 text-micro font-medium text-muted-foreground-2">
            Matching options
          </div>
          {rows.map((hit) => (
            <AppLink
              key={`${hit.page.slug}-${hit.rowTitle}`}
              to={hit.page.path}
              onClick={onPickRow}
              className={cn(
                "flex flex-col rounded-md px-2 py-1.5 text-left transition-colors hover:bg-secondary",
                touch && "min-h-12 justify-center active:bg-secondary",
              )}
            >
              <span className="truncate text-caption font-medium text-foreground">
                {hit.rowTitle}
              </span>
              <span className="truncate text-micro text-muted-foreground-2">
                {hit.page.groupLabel} · {hit.page.title}
              </span>
            </AppLink>
          ))}
        </div>
      )}
    </div>
  );
}
