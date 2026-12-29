import * as React from "react";
import { RefreshCw } from "lucide-react";
import {
  useCloudConfig,
  useModels,
  useProbeQuotas,
  useQuotas,
  useUsage,
  useUsageSummary,
  useWorkspaceStore,
  type HarnessId,
} from "@ton618/core";
import {
  Button,
  HarnessLogo,
  ProviderLogo,
  SettingsCard,
  SettingsLookProvider,
  SettingsSection,
  SpinningLoader,
  ViewTabs,
  buttonVariants,
  cn,
  toast,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER, formatRelativeTimeAgo } from "../common/format";
import { describeSubscription, mergeSubscriptions } from "./models/model-catalog";
import { sandboxesPath } from "../cloud/cloud-model";
import { AppLink, useNavigation } from "../navigation";
import { QuotaWindows } from "./quota-windows";
import { SettingsPageHeader, StatusDot } from "./settings-page-header";
import { settingsRole, useSettingsWorkspace } from "./settings-workspace";
import { UsageCreditsNotice } from "../billing/credits-notice";
import { BudgetCard } from "./usage/budget-card";
import { SandboxesSection } from "./usage/sandboxes-section";
import {
  buildUsageQuery,
  describeRange,
  type UsageRangeState,
} from "./usage/usage-model";
import {
  BreakdownCard,
  DailyActivityCard,
  TokenMixCard,
  UsageStatGrid,
} from "./usage/usage-sections";
import { CloudTimeLeft, UsageSummarySections } from "./usage/usage-summary-sections";
import { UsageRangeControl, rangeBounds } from "./usage/usage-range-control";
import { localTimeZone } from "./usage/usage-summary-model";
import { UsageTurnsTable } from "./usage/usage-turns-table";

const TURN_LIMIT_STEPS = [200, 500] as const;

type UsageTab = "models" | "sandboxes";
const TABS: readonly { id: UsageTab; label: string }[] = [
  { id: "models", label: "Models" },
  { id: "sandboxes", label: "Sandboxes" },
];

export function UsageSettings(): React.JSX.Element {
  // What somebody has chosen or typed goes with them, also when the next person is in the same workspace.
  return <UsageTabs key={useWorkspaceStore((s) => s.scopeRevision)} />;
}

function UsageTabs(): React.JSX.Element {
  const nav = useNavigation();
  const { canAdmin } = settingsRole(useSettingsWorkspace());
  // `#sandboxes` and `?sandbox=` are in messages and bookmarks from before there were tabs.
  const tab: UsageTab = nav.hash === "#sandboxes" || nav.searchParams.has("sandbox") ? "sandboxes" : "models";
  // A tab that was opened stays, with its ranges and filters.
  const [opened, setOpened] = React.useState<readonly UsageTab[]>([tab]);
  if (!opened.includes(tab)) setOpened([...opened, tab]);
  const panel = (id: UsageTab, content: React.ReactNode) =>
    opened.includes(id) && (
      <div role="tabpanel" aria-label={TABS.find((t) => t.id === id)!.label} hidden={tab !== id} className="flex min-w-0 flex-col gap-6">
        {content}
      </div>
    );

  return (
    <div className="@container flex min-w-0 flex-col gap-6">
      {/* The title of every settings page; the cards below keep their own look. */}
      <SettingsLookProvider value="page">
        <SettingsPageHeader
          title="Usage"
          actions={canAdmin && <AppLink to="/settings/usage/people" className={buttonVariants({ size: "sm", variant: "ghost" })}>People</AppLink>}
        />
      </SettingsLookProvider>

      <ViewTabs
        label="Usage"
        items={TABS}
        value={tab}
        onValueChange={(id) => nav.replace(id === "sandboxes" ? sandboxesPath() : "/settings/usage")}
        className="-my-1.5"
      />

      <UsageCreditsNotice />

      {panel("models", <ModelsUsage />)}
      {panel("sandboxes", (
        <>
          <CloudTimeLeft />
          <SandboxesSection />
        </>
      ))}
    </div>
  );
}

function ModelsUsage(): React.JSX.Element {
  const [range, setRange] = React.useState<UsageRangeState>({ range: "30d" });
  const [harness, setHarness] = React.useState<"all" | HarnessId>("all");
  const [limitStep, setLimitStep] = React.useState(0);
  const limit = TURN_LIMIT_STEPS[limitStep]!;

  const query = React.useMemo(
    () => buildUsageQuery(range, harness, limit),
    [harness, limit, range],
  );
  const usageQuery = useUsage(query);
  const data = usageQuery.data;

  // The workspace's sandbox time comes with the usage summary (TON-204).
  const cloudOn = useCloudConfig().data?.enabled === true;
  const cloudBounds = React.useMemo(() => rangeBounds(range), [range]);
  const workspaceCloud = useUsageSummary({ ...cloudBounds, bucket: "day", tz: localTimeZone() }, { enabled: cloudOn });

  const modelsQuery = useModels({ staleTime: 5 * 60_000 });
  const modelNames = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const m of modelsQuery.data ?? []) {
      map.set(m.key, m.name);
      if (m.providerModelId) map.set(m.providerModelId, m.name);
    }
    return map;
  }, [modelsQuery.data]);
  const modelName = React.useCallback(
    (key: string) => modelNames.get(key) ?? key,
    [modelNames],
  );
  const modelLabel = React.useCallback(
    (row: { key: string; label: string }) => modelNames.get(row.key) ?? row.label,
    [modelNames],
  );

  const rangeLabel = describeRange(range);
  const turns = data?.turns ?? [];
  const canLoadMore =
    turns.length >= limit && limitStep < TURN_LIMIT_STEPS.length - 1;

  React.useEffect(() => {
    setLimitStep(0);
  }, [range, harness]);

  return (
    <>
      <UsageSummarySections />

      {/* Turns and sessions: per-harness analytics over turn usage */}
      <h2 className="-mb-3 px-0.5 text-label font-medium text-foreground">Turns and sessions</h2>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <UsageRangeControl label="Range" range={range} onRange={setRange} />

        <ViewTabs
          label="Harness"
          value={harness}
          onValueChange={setHarness}
          items={(["all", ...HARNESS_ORDER] as const).map((h) => ({
            id: h,
            label: (
              <>
                {h !== "all" && <HarnessLogo harness={h} size={12} mono={harness !== h} />}
                <span className="sm:hidden">{h === "all" ? "All" : HARNESS_META[h].shortLabel}</span>
                <span className="max-sm:hidden">{h === "all" ? "All harnesses" : HARNESS_META[h].label}</span>
              </>
            ),
          }))}
        />
      </div>

      <div className="-mt-3 flex h-4 min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
        <span>{rangeLabel}</span>
        {harness !== "all" && <span>· {HARNESS_META[harness].label}</span>}
        {usageQuery.isFetching && <SpinningLoader size={11} className="text-muted-foreground-2" />}
        {usageQuery.isError && (
          <span className="text-destructive">· {usageQuery.error.message}</span>
        )}
      </div>

      <div
        className={cn(
          "flex flex-col gap-4 transition-opacity duration-200",
          usageQuery.isPlaceholderData && "opacity-70",
        )}
      >
        <UsageStatGrid
          totals={data?.totals}
          loading={usageQuery.isLoading}
          cloud={
            cloudOn
              ? { usage: workspaceCloud.data?.cloud, loading: workspaceCloud.isLoading, failed: workspaceCloud.isError }
              : null
          }
        />

        <div className="grid grid-cols-1 gap-4 @2xl:grid-cols-2">
          <BudgetCard harness={harness} />
          <TokenMixCard totals={data?.totals} />
        </div>

        <DailyActivityCard
          daily={data?.daily ?? []}
          rangeState={range}
          rangeLabel={rangeLabel}
        />

        <div className="grid grid-cols-1 gap-4 @2xl:grid-cols-2">
          <BreakdownCard title="By harness" kind="harness" rows={data?.byHarness ?? []} />
          <BreakdownCard
            title="By model"
            kind="model"
            rows={data?.byModel ?? []}
            labelFor={modelLabel}
          />
        </div>

        <UsageTurnsTable
          turns={turns}
          canLoadMore={canLoadMore}
          loadingMore={usageQuery.isFetching && limitStep > 0}
          onLoadMore={() => setLimitStep((s) => Math.min(TURN_LIMIT_STEPS.length - 1, s + 1))}
          modelName={modelName}
        />
      </div>

      <LiveQuotasSection />
    </>
  );
}

function LiveQuotasSection(): React.JSX.Element {
  const quotasQuery = useQuotas();
  const probeQuotas = useProbeQuotas();
  const subscriptions = React.useMemo(
    () => mergeSubscriptions(quotasQuery.data ?? []),
    [quotasQuery.data],
  );

  return (
    <SettingsSection
      title="Subscription limits"
      description="Live rate windows reported by the CLIs and Magpie."
      action={
        <Button
          type="button"
          variant="ghost"
          size="xs"
          disabled={probeQuotas.isPending}
          onClick={() =>
            probeQuotas.mutate(undefined, {
              onSuccess: () => toast.success("Refreshed limits"),
              onError: (err) => toast.error(err.message),
            })
          }
        >
          <RefreshCw className={cn("size-3", probeQuotas.isPending && "animate-spin")} />
          Refresh
        </Button>
      }
    >
      <SettingsCard>
        {subscriptions.map((sub) => {
          const connected = sub.authState === "subscription" || sub.authState === "api_key";
          return (
            <div key={sub.key} className="flex items-center gap-3 px-4 py-2.5">
              <ProviderLogo provider={sub.logo} size={15} mono={!connected} className="shrink-0" />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="flex items-center gap-2 text-label text-foreground">
                  {sub.label}
                  <StatusDot tone={connected ? "ok" : "off"} />
                </span>
                <span className="truncate text-micro text-muted-foreground-2">
                  {describeSubscription(sub)}
                  {sub.updatedAt ? ` · ${formatRelativeTimeAgo(sub.updatedAt)}` : ""}
                </span>
              </div>
              {sub.windows.length > 0 ? (
                <QuotaWindows windows={sub.windows} className="max-w-[60%]" />
              ) : (
                <span className="text-caption text-muted-foreground-3">—</span>
              )}
            </div>
          );
        })}
      </SettingsCard>
    </SettingsSection>
  );
}
