import type * as React from "react";
import { Navigate } from "react-router-dom";
import { useWorkspaceStore } from "@ton618/core";
import { SettingsCard, Skeleton, ViewTabs } from "@ton618/ui";
import { UsageCreditsNotice } from "../billing/credits-notice";
import { SANDBOX_HISTORY } from "../cloud/cloud-model";
import { useNavigation } from "../navigation";
import { SettingsPageHeader } from "./settings-page-header";
import { ModelsTab } from "./usage/models-tab";
import { SandboxesTab } from "./usage/sandboxes-tab";
import { useCloudHere, useUsageRange } from "./usage/use-usage-page";
import { usageAddress, usageTab, type UsageTab } from "./usage/usage-address";
import { UsageChart, UsageNumbers, UsageRowsLoading } from "./usage/usage-overview-parts";
import { UsageRangeControl } from "./usage/usage-range-control";

const TABS: readonly { id: UsageTab; label: string }[] = [
  { id: "models", label: "Models" },
  { id: "sandboxes", label: "Sandboxes" },
];

/** Settings > Usage: models and sandboxes, each with one row of numbers, one chart and one list. One range for both. */
export function UsageSettings(): React.JSX.Element {
  // What somebody has typed or opened goes with them, also when the next person is in the same workspace.
  return <UsageTabs key={useWorkspaceStore((s) => s.scopeRevision)} />;
}

function UsageTabs(): React.JSX.Element {
  const nav = useNavigation();
  const cloud = useCloudHere();
  const wanted = usageTab(nav);
  const tab = cloud === false ? "models" : wanted;
  const [range, setRange] = useUsageRange({ tab });
  if (nav.searchParams.get("sandbox") === SANDBOX_HISTORY) return <Navigate to={usageAddress({ range, page: "history" })} replace />;
  return (
    <div className="@container flex min-w-0 flex-col gap-3">
      <SettingsPageHeader title="Usage" />
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3">
        {/* Without Cloud there is nothing to choose. */}
        {cloud ? <ViewTabs label="Usage" items={TABS} value={tab} onValueChange={(id) => nav.replace(usageAddress({ range, tab: id }))} /> : <span className="flex h-(--h-control-sm) items-center">{cloud === undefined && <Skeleton className="h-4 w-32" />}</span>}
        <UsageRangeControl range={range} onRange={setRange} />
      </div>
      <UsageCreditsNotice />
      {tab === "models" ? <ModelsTab range={range} /> : cloud ? <SandboxesTab range={range} /> : <SandboxesLoading />}
    </div>
  );
}

function SandboxesLoading(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-3">
      <UsageNumbers numbers={["Running", "Time used", "Time left"].map((label) => ({ label, value: "", loading: true, details: null }))} />
      <UsageChart days={[]} label="Running time per day" describe={() => ""} details={() => null} loading empty="" />
      <SettingsCard><UsageRowsLoading /></SettingsCard>
    </div>
  );
}
