import type * as React from "react";
import { Navigate } from "react-router-dom";
import { useBillingAccount } from "@ton618/core";
import { AuditLogSection } from "../admin/audit-log-section";
import { BilledUsageSection } from "../admin/billed-usage-section";
import { AdminGatewayPage } from "../admin/gateway-page";
import { UsageOverview } from "../admin/overview-page";
import { PermissionsPage } from "../admin/permissions-page";
import { AdminRunDetailPage } from "../admin/run-detail-page";
import { AdminLinksProvider } from "../admin/run-links";
import { AdminRunsPage } from "../admin/runs-page";
import { AdminStabilityPage } from "../admin/stability-page";
import { SettingsPage } from "./settings-page";
import { settingsRole, useSettingsWorkspace } from "./settings-workspace";

const LINKS = { runs: "/settings/diagnostics/executions" };

function Spending(): React.JSX.Element {
  return <BilledUsageSection account={useBillingAccount().data} title={null} />;
}

/**
 * What the owners and admins of an organization see about the whole of it (TON-622). Since /admin is only the platform
 * operator's (TON-620), these stand below the page of Settings that they belong to, and need no entry in the list.
 */
export const ORGANIZATION_REPORTS: readonly { path: string; page: React.ReactElement }[] = [
  { path: "usage/people", page: <UsageOverview title="People" workspaceOnly /> },
  { path: "billing/spending", page: <SettingsPage title="Spending"><Spending /></SettingsPage> },
  { path: "api/requests", page: <AdminGatewayPage title="Requests" /> },
  { path: "integrations/permissions", page: <PermissionsPage /> },
  { path: "organization/audit", page: <SettingsPage title="Audit log"><AuditLogSection title={null} /></SettingsPage> },
  { path: "diagnostics/executions", page: <AdminRunsPage /> },
  { path: "diagnostics/executions/:turnId", page: <AdminRunDetailPage /> },
  { path: "diagnostics/stability", page: <AdminStabilityPage /> },
];

/** Reports have wide tables. */
export function isOrganizationReport(path: string): boolean {
  return ORGANIZATION_REPORTS.some((report) => {
    const own = `/settings/${report.path.replace("/:turnId", "")}`;
    return path === own || path.startsWith(`${own}/`);
  });
}

/** A member goes back to the page above. */
export function OrganizationReport({ path, children }: { path: string; children: React.ReactNode }): React.JSX.Element {
  const selection = useSettingsWorkspace();
  if (!selection.me && selection.loading) return <></>;
  if (!settingsRole(selection).canAdmin) return <Navigate to={`/settings/${path.split("/")[0]}`} replace />;
  return <AdminLinksProvider value={LINKS}>{children}</AdminLinksProvider>;
}
