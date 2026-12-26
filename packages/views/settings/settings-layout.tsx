import type * as React from "react";
import { Navigate, Route, Routes, useLocation } from "react-router-dom";
import { ArrowLeft, ChevronLeft } from "lucide-react";
import { usePlatform } from "@ton618/core";
import { cn } from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { AccountSettings } from "./account-settings";
import { AppearanceSettings } from "./appearance-settings";
import { ApiKeysSettings } from "./api-keys-settings";
import { BillingSettings } from "./billing-settings";
import { GitSettings, MachinesSettings } from "./machines-settings";
import { DiagnosticsSettings } from "./diagnostics-settings";
import { GeneralSettings } from "./general-settings";
import { GitHubAppCallback } from "./github-settings";
import { HarnessesSettings } from "./harnesses-settings";
import { AccountIntegrationsPage, IntegrationPagePlaceholder, IntegrationsPage } from "./integrations/integrations-page";
import { integrationAddresses, integrationPath, useShownIntegrations } from "./integrations/settings-integrations";
import { McpSettings } from "./mcp-settings";
import { ModelsSettings } from "./models-settings";
import { COMPACT_QUERY, useMediaQuery } from "./responsive";
import { SettingsErrorBoundary } from "./settings-error-boundary";
import { ShortcutsSettings } from "./shortcuts-settings";
import { UpdatesSettings } from "./updates-settings";
import { UsageSettings } from "./usage-settings";
import { AllTurnsPage } from "./usage/all-turns-page";
import { SandboxHistoryPage } from "./usage/sandbox-history-page";
import { usageParent } from "./usage/usage-address";
import { SettingsNavigation } from "./settings-navigation";
import { activeSettingsPage, legacySettingsRedirect, settingsIndex, settingsScope } from "./settings-registry";
import { SettingsScopeSwitcher } from "./settings-scope-switcher";
import { useSettingsWorkspace } from "./settings-workspace";
import { WorkspaceSettings } from "./workspace-settings";

export { activeSettingsPage } from "./settings-registry";

export function SettingsLayout(): React.JSX.Element {
  const nav = useNavigation();
  const location = useLocation();
  const platform = usePlatform();
  const compact = useMediaQuery(COMPACT_QUERY);
  const path = nav.pathname.toLowerCase().replace(/\/+$/, "");
  const atIndex = path === "/settings";
  const integrations = useShownIntegrations();
  const scope = settingsScope(nav.pathname, nav.searchParams.get("scope"), integrations);
  const page = activeSettingsPage(nav.pathname, integrations);
  const workspace = useSettingsWorkspace();
  const redirect = legacySettingsRedirect(location, integrations);
  if (redirect) return <Navigate to={redirect} replace />;

  const nested = page && path !== page.path;
  const wideContent = page?.slug === "usage" || page?.slug === "billing";
  const showList = compact && atIndex;
  // The pages behind Usage lead back to their tab, with the same range.
  const parent = page?.slug === "usage" ? usageParent(path, nav.searchParams) : page?.path;
  const backTo = !compact || atIndex ? "/new" : nested ? parent! : settingsIndex(scope);
  const backLabel = backTo === "/new" ? "Back to app" : nested ? page.title : "All settings";

  // Remount forms, dialogs and one-time secrets on a context change, without
  // navigating away from the current URL. A one-shot OAuth callback must not replay.
  const paneKey = scope === "workspace" && path !== "/settings/github-app/callback"
    ? workspace.id
    : scope;
  const { search, hash } = location;
  const routes = (
    <SettingsErrorBoundary key={paneKey} resetKey={nav.pathname}>
      <Routes>
        <Route index element={<Navigate to={{ pathname: scope === "workspace" ? "workspace" : "general", search, hash }} replace />} />
        <Route path="general" element={<GeneralSettings />} />
        <Route path="account" element={<AccountSettings />} />
        <Route path="account/integrations" element={<AccountIntegrationsPage />} />
        <Route path="workspace" element={<WorkspaceSettings />} />
        <Route path="appearance" element={<AppearanceSettings />} />
        <Route path="shortcuts" element={<ShortcutsSettings />} />
        <Route path="models" element={<ModelsSettings />} />
        <Route path="harnesses" element={<HarnessesSettings />} />
        <Route path="mcp" element={<McpSettings />} />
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
        <Route path="machines" element={<MachinesSettings />} />
        <Route path="git" element={<GitSettings />} />
        <Route path="api-keys" element={<ApiKeysSettings />} />
        <Route path="github-app/callback" element={<GitHubAppCallback />} />
        <Route path="usage" element={<UsageSettings />} />
        <Route path="usage/turns" element={<AllTurnsPage />} />
        <Route path="usage/history" element={<SandboxHistoryPage />} />
        <Route path="billing" element={<BillingSettings />} />
        <Route path="diagnostics" element={<DiagnosticsSettings />} />
        <Route path="updates" element={<UpdatesSettings />} />
        {/* Absolute: a relative target is added to the unknown address, without end (TON-392). */}
        <Route path="*" element={<Navigate to={{ pathname: "/settings/general", search, hash }} replace />} />
      </Routes>
    </SettingsErrorBoundary>
  );

  return (
    <div data-slot="settings-layout" className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-panel">
      <header
        className={cn(
          "desktop-drag-region grid h-14 shrink-0 grid-cols-[auto_minmax(0,1fr)_auto] items-center border-b-[0.5px] border-border-1 px-2 md:grid-cols-[1fr_auto_1fr] md:px-3",
          platform.isDesktop && platform.os === "macos" && "pl-[74px] md:pl-3",
        )}
      >
        <AppLink
          to={backTo}
          aria-label={backLabel}
          className={cn(
            "desktop-no-drag inline-flex size-10 items-center justify-center gap-1.5 justify-self-start rounded-md text-[12.5px] text-muted-foreground-1 transition-colors hover:bg-row-hover hover:text-foreground md:h-8 md:w-fit md:px-2",
            platform.isDesktop && platform.os === "macos" && "md:ml-[64px]",
          )}
        >
          <ArrowLeft className="size-4 md:size-3.5" />
          <span className="max-md:hidden">{backLabel}</span>
        </AppLink>
        <div className="flex min-w-0 justify-center">
          <SettingsScopeSwitcher scope={scope} index={showList} workspace={workspace} />
        </div>
        <div className="w-10 md:hidden" />
      </header>

      <div className="flex min-h-0 flex-1">
        {(!compact || showList) && (
          <SettingsNavigation
            key={scope}
            scope={scope}
            activePath={compact ? undefined : page?.path}
            compact={compact}
          />
        )}
        {!showList && (
          <div
            key={nav.pathname}
            className="min-w-0 flex-1 overflow-y-auto overscroll-contain bg-chrome/65 px-4 py-5 pb-[max(2rem,env(safe-area-inset-bottom))] md:px-6 md:py-8 lg:px-10"
          >
            <div className={cn(
              "mx-auto min-w-0 pb-6 [&_[data-slot=settings-section]_h2]:text-muted-foreground-1",
              wideContent ? "max-w-4xl" : "max-w-[680px]",
            )}>
              {!compact && nested && (
                <AppLink
                  to={parent!}
                  className="mb-4 inline-flex items-center gap-1 text-caption text-muted-foreground-1 hover:text-foreground"
                >
                  <ChevronLeft className="size-3.5" /> {page.title}
                </AppLink>
              )}
              {routes}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
