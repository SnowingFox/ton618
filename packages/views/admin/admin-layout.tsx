import * as React from "react";
import { Navigate, Route, Routes, useLocation } from "react-router-dom";
import {
  Activity,
  ArrowLeft,
  ChevronRight,
  Cloud,
  CreditCard,
  LayoutDashboard,
  Network,
  Play,
  RefreshCw,
  Server,
  ShieldCheck,
} from "lucide-react";
import {
  canOpenAdmin,
  isOperatorPrincipal,
  useMachinesConfig,
  usePlatform,
  useWhoAmI,
} from "@ton618/core";
import { PageTopBar, Skeleton, cn } from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { COMPACT_QUERY, useMediaQuery } from "../settings/responsive";
import { COMPACT_BAR, CompactBack } from "../settings/compact-bar";
import { SettingsErrorBoundary } from "../settings/settings-error-boundary";
import {
  ADMIN_GROUPS,
  findAdminPage,
  visibleAdminPages,
  type AdminPageEntry,
} from "./admin-registry";
import { AdminNotice } from "./admin-shared";
import { AdminBillingPage } from "./billing-page";
import { AdminCloudProvidersPage } from "./cloud-providers-page";
import { AdminGatewayPage } from "./gateway-page";
import { AdminMachineDetailPage } from "./machine-detail-page";
import { AdminMachinesPage } from "./machines-page";
import { AdminOverviewPage } from "./overview-page";
import { AdminPermissionsPage } from "./permissions-page";
import { AdminRunDetailPage } from "./run-detail-page";
import { AdminRunsPage } from "./runs-page";
import { AdminStabilityPage } from "./stability-page";
import { AdminUpdatesPage } from "./updates-page";

const PAGE_ICONS: Record<string, React.ComponentType<{ className?: string }>> = {
  overview: LayoutDashboard,
  machines: Server,
  runs: Play,
  stability: Activity,
  gateway: Network,
  cloud: Cloud,
  updates: RefreshCw,
  billing: CreditCard,
  permissions: ShieldCheck,
};

/** Admin area: its own left nav (the main sidebar is hidden, as in Settings). */
export function AdminLayout(): React.JSX.Element {
  const nav = useNavigation();
  const { search, hash } = useLocation();
  const platform = usePlatform();
  const compact = useMediaQuery(COMPACT_QUERY);
  const whoami = useWhoAmI();
  const isMacDesktop = platform.isDesktop && platform.os === "macos";
  const atIndex = /^\/admin\/?$/.test(nav.pathname);
  const activePage = findAdminPage(nav.pathname);

  const allowed = canOpenAdmin(whoami.data);
  const isOperator = isOperatorPrincipal(whoami.data);
  const machinesConfig = useMachinesConfig({ enabled: allowed && isOperator });
  const pages = React.useMemo(
    () =>
      visibleAdminPages({
        operator: isOperator,
        machines: Boolean(machinesConfig.data?.enabled),
      }),
    [isOperator, machinesConfig.data?.enabled],
  );

  const gate = whoami.isLoading ? null : allowed ? null : (
    <AdminNotice title="Admin access required">
      {whoami.isError
        ? `Couldn't check your role: ${whoami.error.message}`
        : "Only team workspace admins and server operators can open the admin area. For your own usage, open Settings → Usage & Quotas."}
    </AdminNotice>
  );

  const operatorGate = (element: React.JSX.Element) =>
    isOperator ? (
      element
    ) : (
      <AdminNotice title="Operator access required">
        Only the server operator can open this page.
      </AdminNotice>
    );

  const navList = (
    <AdminNavList pages={pages} activePath={compact ? undefined : nav.pathname} touch={compact} />
  );

  const routes = whoami.isLoading ? (
    <AdminPageSkeleton />
  ) : (
    (gate ?? (
      <SettingsErrorBoundary resetKey={nav.pathname}>
        <Routes>
          <Route index element={<Navigate to="overview" replace />} />
          <Route path="overview" element={<AdminOverviewPage />} />
          <Route path="machines" element={operatorGate(<AdminMachinesPage />)} />
          <Route path="machines/:machineId" element={operatorGate(<AdminMachineDetailPage />)} />
          <Route path="runs" element={<AdminRunsPage />} />
          <Route path="runs/:turnId" element={<AdminRunDetailPage />} />
          <Route path="stability" element={<AdminStabilityPage />} />
          <Route path="gateway" element={<AdminGatewayPage />} />
          <Route path="cloud" element={operatorGate(<AdminCloudProvidersPage />)} />
          <Route path="updates" element={operatorGate(<AdminUpdatesPage />)} />
          <Route path="billing" element={<AdminBillingPage />} />
          <Route path="permissions" element={<AdminPermissionsPage />} />
          {/* Absolute: a relative target is added to the unknown address, without end (TON-392). */}
          <Route path="*" element={<Navigate to={{ pathname: "/admin/overview", search, hash }} replace />} />
        </Routes>
      </SettingsErrorBoundary>
    ))
  );

  // Phones and narrow windows: list → page push navigation, like Settings.
  // Apply loading and eligibility gating before rendering any admin navigation.
  if (compact) {
    if (whoami.isLoading || !allowed) {
      return (
        <div data-slot="admin-layout" className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
          <PageTopBar className={COMPACT_BAR} leading={<CompactBack to="/new" label="Back to app" />} title="Admin" />
          <div className="@container min-h-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-contain px-4 py-5 pb-[max(2rem,env(safe-area-inset-bottom))]">
            <div className="mx-auto w-full max-w-6xl min-w-0">
              {whoami.isLoading ? <AdminPageSkeleton /> : gate}
            </div>
          </div>
        </div>
      );
    }
    if (atIndex) {
      return (
        <div data-slot="admin-layout" className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
          <PageTopBar className={COMPACT_BAR} leading={<CompactBack to="/new" label="Back to app" />} title="Admin" />
          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain pt-3 pb-[max(1.5rem,env(safe-area-inset-bottom))]">
            <div className="px-2">{navList}</div>
          </div>
        </div>
      );
    }
    return (
      <div data-slot="admin-layout" className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
        <PageTopBar className={COMPACT_BAR} leading={<CompactBack to="/admin" label="Admin" />} title={activePage?.title} />
        <div className="@container min-h-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-contain px-4 py-5 pb-[max(2rem,env(safe-area-inset-bottom))]">
          <div className="mx-auto w-full max-w-6xl min-w-0">{routes}</div>
        </div>
      </div>
    );
  }

  return (
    <div data-slot="admin-layout" className="flex min-h-0 flex-1 flex-row overflow-hidden">
      <aside className="flex w-[240px] shrink-0 flex-col border-r-[0.5px] border-border-1 select-none">
        <div className={cn("desktop-drag-region flex h-11 shrink-0 items-center px-3", isMacDesktop && "pl-[74px]")}>
          <AppLink
            to="/new"
            className="desktop-no-drag inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
          >
            <ArrowLeft className="size-3.5" />
            <span>Back to app</span>
          </AppLink>
        </div>
        <div className="flex h-8 items-center px-5 pb-3 text-label font-semibold tracking-[-0.01em] text-foreground">
          Admin
        </div>
        <div className="scroll-fade-y flex min-h-0 flex-1 flex-col overflow-y-auto px-2 pb-4">
          {whoami.isLoading ? (
            <div className="flex flex-col gap-2 px-2 py-1" aria-hidden="true">
              <Skeleton className="h-5 w-28" />
              <Skeleton className="h-5 w-24" />
              <Skeleton className="h-5 w-20" />
            </div>
          ) : allowed ? (
            navList
          ) : null}
        </div>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        <PageTopBar
          crumbs={[{ label: "Admin" }, ...(activePage ? [{ label: activePage.title }] : [])]}
          className="px-4"
        />
        <div className="@container min-h-0 flex-1 overflow-y-auto px-6 py-6 lg:px-10">
          <div className="mx-auto w-full max-w-6xl min-w-0 pb-12">{routes}</div>
        </div>
      </div>
    </div>
  );
}

function AdminNavList({
  pages: allowedPages,
  activePath,
  touch,
}: {
  pages: readonly AdminPageEntry[];
  activePath?: string;
  touch: boolean;
}): React.JSX.Element {
  return (
    <div className={cn("flex flex-col", touch ? "gap-5" : "gap-4")}>
      {ADMIN_GROUPS.map((group) => {
        const pages = allowedPages.filter((page) => page.group === group.id);
        if (pages.length === 0) return null;
        return (
          <div key={group.id} className="flex flex-col gap-0.5">
            <div className="px-2 py-1 text-micro font-medium text-muted-foreground-2">{group.label}</div>
            <div
              className={cn(
                "flex flex-col gap-0.5",
                touch && "overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card",
              )}
            >
              {pages.map((page, index) => {
                const Icon = PAGE_ICONS[page.slug] ?? LayoutDashboard;
                const active =
                  activePath !== undefined && (activePath === page.path || activePath.startsWith(`${page.path}/`));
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
                    <ChevronRight className="size-4 shrink-0 text-muted-foreground-3" />
                  </AppLink>
                ) : (
                  <AppLink
                    key={page.slug}
                    to={page.path}
                    className={cn(
                      "flex h-[var(--h-menu-row)] items-center gap-2 rounded-md px-2 text-caption font-medium transition-colors",
                      active
                        ? "bg-secondary-hover text-foreground"
                        : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
                    )}
                  >
                    <Icon className="size-3.5 shrink-0" />
                    <span className="truncate">{page.title}</span>
                  </AppLink>
                );
              })}
            </div>
          </div>
        );
      })}
    </div>
  );
}

/** Placeholder while the role check runs: header + tiles, the overview's footprint. */
function AdminPageSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6" aria-hidden="true">
      <div className="flex flex-col gap-1">
        <Skeleton className="h-7 w-40" />
        <Skeleton className="h-4 w-72" />
      </div>
      <Skeleton className="h-40 w-full rounded-[var(--radius-card)]" />
      <Skeleton className="h-64 w-full rounded-[var(--radius-card)]" />
    </div>
  );
}
