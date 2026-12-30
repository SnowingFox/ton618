import type * as React from "react";
import { Navigate, Route, Routes, useLocation } from "react-router-dom";
import { ArrowLeft, ChevronLeft } from "lucide-react";
import { useKnownBillingMode, usePlatform, useWorkspaceStore } from "@ton618/core";
import { SettingsLookProvider, cn } from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { ApiSettings } from "./api-keys-settings";
import { AppearanceSettings } from "./appearance-settings";
import { BillingSettings } from "./billing-settings";
import { DevicesSettings } from "./devices-settings";
import { DiagnosticsSettings } from "./diagnostics-settings";
import { GeneralSettings } from "./general-settings";
import { GitSettings } from "./git-settings";
import { GitHubAppCallback } from "./github-settings";
import { HarnessesSettings } from "./harnesses-settings";
import { InstructionsSettings } from "./instructions-settings";
import { AccountIntegrationsPage, IntegrationPagePlaceholder, IntegrationsPage } from "./integrations/integrations-page";
import { integrationAddresses, integrationPath, useShownIntegrations } from "./integrations/settings-integrations";
import { McpSettings } from "./mcp-settings";
import { MembersSettings } from "./members-settings";
import { ModelsSettings } from "./models-settings";
import { OrganizationSettings } from "./organization-settings";
import { ORGANIZATION_REPORTS, OrganizationReport, isOrganizationReport } from "./organization-reports";
import { ProfileSettings } from "./profile-settings";
import { COMPACT_QUERY, useMediaQuery } from "./responsive";
import { SettingsErrorBoundary } from "./settings-error-boundary";
import { SettingsNavigation } from "./settings-navigation";
import { activeSettingsPage, legacySettingsRedirect, settingsHeading, settingsScope } from "./settings-registry";
import { useSettingsWorkspace } from "./settings-workspace";
import { ShortcutsSettings } from "./shortcuts-settings";
import { UpdatesSettings } from "./updates-settings";
import { UsageSettings } from "./usage-settings";

export { activeSettingsPage } from "./settings-registry";

/**
 * The page side of Settings (TON-622). The list stands in the shell where the app's sidebar is
 * (`SettingsNavigation`); below `md` the list is the page at /settings, and every other page has a way back.
 */
export function SettingsLayout(): React.JSX.Element {
  const nav = useNavigation();
  const location = useLocation();
  const platform = usePlatform();
  const compact = useMediaQuery(COMPACT_QUERY);
  const path = nav.pathname.toLowerCase().replace(/\/+$/, "");
  const integrations = useShownIntegrations();
  const scope = settingsScope(nav.pathname, integrations);
  const page = activeSettingsPage(nav.pathname, integrations);
  const workspace = useSettingsWorkspace();
  const reader = useWorkspaceStore((s) => s.scopeRevision);
  const billing = useKnownBillingMode();
  const redirect = legacySettingsRedirect(location, integrations);
  if (redirect) return <Navigate to={redirect} replace />;
  // Nothing to show there on a server without limits (TON-630).
  if (page?.slug === "billing" && billing === "none") return <Navigate to="/settings/usage" replace />;
  if (compact && path === "/settings") return <SettingsNavigation touch />;

  const nested = page && path !== page.path;
  // Remount forms, dialogs and one-time secrets when the organization or the person changes, without
  // navigating away from the current URL. A one-shot OAuth callback must not replay.
  const paneKey = path === "/settings/github-app/callback" ? scope : `${reader}:${scope === "workspace" ? workspace.id : scope}`;
  const { search, hash } = location;
  const report = isOrganizationReport(path);
  const usage = page?.slug === "usage" && !report;

  return (
    <div data-slot="settings-layout" className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      {compact ? (
        <div className={cn("flex h-11 shrink-0 items-center px-2", platform.isDesktop && platform.os === "macos" && "pl-[74px]")}>
          <AppLink
            to={nested ? page.path : "/settings"}
            className="flex h-11 min-w-0 items-center gap-2 rounded-[6px] px-2 text-body font-medium text-muted-foreground-1 outline-none active:bg-row-active focus-visible:ring-2 focus-visible:ring-ring/25 focus-visible:ring-inset"
          >
            <ArrowLeft className="size-4 shrink-0" strokeWidth={1.75} />
            <span className="truncate">{nested ? settingsHeading(page) : "Settings"}</span>
          </AppLink>
        </div>
      ) : (
        // The window is dragged by it; it is not over the page, where it would take the clicks.
        platform.isDesktop && <div className="desktop-drag-region h-6 shrink-0" />
      )}
      <div
        key={nav.pathname}
        data-slot="settings-scroll"
        className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-contain [scrollbar-gutter:stable_both-edges]"
      >
        <div
          className={cn(
            "@container ton-pane-in mx-auto w-full min-w-0 px-4 pt-2 pb-[max(2.5rem,env(safe-area-inset-bottom))] md:px-6",
            platform.isDesktop ? "md:pt-10" : "md:pt-16",
            // The cards of Usage keep the width they were made for, and tables need it.
            usage || report ? "max-w-[944px]" : "max-w-3xl",
          )}
        >
          {!compact && nested && (
            <AppLink
              to={page.path}
              className="mb-3 -ml-1 inline-flex h-7 items-center gap-1 rounded-[6px] px-1 text-label font-medium text-muted-foreground-1 transition-colors duration-100 hover:text-foreground"
            >
              <ChevronLeft className="size-3.5" strokeWidth={1.75} /> {settingsHeading(page)}
            </AppLink>
          )}
          <SettingsLookProvider value={usage ? "compact" : "page"}>
            <SettingsErrorBoundary key={paneKey} resetKey={nav.pathname}>
              <Routes>
                <Route index element={<Navigate to={{ pathname: "/settings/general", search, hash }} replace />} />
                <Route path="general" element={<GeneralSettings />} />
                <Route path="appearance" element={<AppearanceSettings />} />
                <Route path="profile" element={<ProfileSettings />} />
                <Route path="shortcuts" element={<ShortcutsSettings />} />
                <Route path="models" element={<ModelsSettings />} />
                <Route path="harnesses" element={<HarnessesSettings />} />
                <Route path="instructions" element={<InstructionsSettings />} />
                <Route path="mcp" element={<McpSettings />} />
                <Route path="account/integrations" element={<AccountIntegrationsPage />} />
                <Route path="api" element={<ApiSettings />} />
                <Route path="devices" element={<DevicesSettings />} />
                <Route path="git" element={<GitSettings />} />
                <Route path="organization" element={<OrganizationSettings />} />
                <Route path="members" element={<MembersSettings />} />
                <Route path="integrations" element={<IntegrationsPage />} />
                {integrations.all().map((entry) =>
                  integrations.unsure(entry) ? (
                    integrationAddresses(entry, integrations).map((address) => (
                      <Route key={address} path={address.slice("/settings/".length)} element={<IntegrationPagePlaceholder />} />
                    ))
                  ) : (
                    <Route key={entry.id} path={integrationPath(entry).slice("/settings/".length)} element={<entry.Page />} />
                  ),
                )}
                {ORGANIZATION_REPORTS.map(({ path: at, page: element }) => (
                  <Route key={at} path={at} element={<OrganizationReport path={at}>{element}</OrganizationReport>} />
                ))}
                <Route path="github-app/callback" element={<GitHubAppCallback />} />
                <Route path="billing" element={<BillingSettings />} />
                <Route path="usage" element={<UsageSettings />} />
                <Route path="diagnostics" element={<DiagnosticsSettings />} />
                <Route path="updates" element={<UpdatesSettings />} />
                {/* Absolute: a relative target is added to the unknown address, without end (TON-392). */}
                <Route path="*" element={<Navigate to={{ pathname: "/settings/general", search, hash }} replace />} />
              </Routes>
            </SettingsErrorBoundary>
          </SettingsLookProvider>
        </div>
      </div>
    </div>
  );
}
