import * as React from "react";
import { RefreshCw } from "lucide-react";
import { useProbeQuotas, useQuotas, useUsage, type HarnessId } from "@ton618/core";
import { Button, HarnessLogo, Notice, NoticeAction, ProviderLogo, SettingsCard, SettingsSection, ViewTabs, cn, toast } from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER, formatRelativeTimeAgo } from "../../common/format";
import { describeSubscription, mergeSubscriptions } from "../models/model-catalog";
import { QuotaWindows } from "../quota-windows";
import { SettingsPageHeader, StatusDot } from "../settings-page-header";
import { SpendSection } from "./spend-section";
import { useModelNames, useUsageRange } from "./use-usage-page";
import { buildUsageQuery, describeRange } from "./usage-model";
import { UsageRangeControl } from "./usage-range-control";
import { BreakdownCard, DailyActivityCard, TokenMixCard } from "./usage-sections";
import { UsageTurnsTable } from "./usage-turns-table";

const TURN_LIMIT_STEPS = [200, 500] as const;

/** Behind the Models tab: every turn, and what the numbers there are made of. */
export function AllTurnsPage(): React.JSX.Element {
  const [range, setRange] = useUsageRange({ page: "turns" });
  const [harness, setHarness] = React.useState<"all" | HarnessId>("all");
  const [step, setStep] = React.useState(0);
  const limit = TURN_LIMIT_STEPS[step]!;
  const query = useUsage(React.useMemo(() => buildUsageQuery(range, harness, limit), [harness, limit, range]));
  const usage = query.data, turns = usage?.turns ?? [];
  const name = useModelNames();
  React.useEffect(() => setStep(0), [range, harness]);

  return (
    <div className="@container flex min-w-0 flex-col gap-3">
      <SettingsPageHeader title="All turns" actions={<div className="-my-1.5"><UsageRangeControl range={range} onRange={setRange} /></div>} />
      <ViewTabs
        label="Harness"
        value={harness}
        onValueChange={setHarness}
        className="-my-1.5"
        items={(["all", ...HARNESS_ORDER] as const).map((h) => ({
          id: h,
          label: h === "all" ? "All" : <><HarnessLogo harness={h} size={12} mono={harness !== h} />{HARNESS_META[h].shortLabel}</>,
        }))}
      />
      {!usage && query.isError ? (
        <Notice details={[{ label: "Message", value: query.error.message }]} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
          The turns couldn't load.
        </Notice>
      ) : (
        <div className={cn("flex flex-col gap-3 transition-opacity duration-200", query.isPlaceholderData && "opacity-70")}>
          <UsageTurnsTable
            turns={turns}
            loading={!usage}
            canLoadMore={turns.length >= limit && step < TURN_LIMIT_STEPS.length - 1}
            loadingMore={query.isFetching && step > 0}
            onLoadMore={() => setStep((s) => Math.min(TURN_LIMIT_STEPS.length - 1, s + 1))}
            modelName={name}
          />
          <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
            <div className="flex min-w-0 flex-col gap-3">
              <TokenMixCard totals={usage?.totals} />
              <BreakdownCard title="By harness" kind="harness" rows={usage?.byHarness ?? []} />
            </div>
            <BreakdownCard title="By model" kind="model" rows={usage?.byModel ?? []} labelFor={(row) => name(row.key, row.label)} />
          </div>
          <DailyActivityCard daily={usage?.daily ?? []} rangeState={range} rangeLabel={describeRange(range)} />
        </div>
      )}
      <div className="mt-3 flex flex-col gap-6">
        <SpendSection range={range} />
        <SubscriptionLimits />
      </div>
    </div>
  );
}

function SubscriptionLimits(): React.JSX.Element | null {
  const quotas = useQuotas().data;
  const probe = useProbeQuotas();
  const subscriptions = React.useMemo(() => mergeSubscriptions(quotas ?? []), [quotas]);
  return (
    <SettingsSection
      title="Subscription limits"
      action={
        <Button
          type="button"
          variant="ghost"
          size="xs"
          disabled={probe.isPending}
          onClick={() => probe.mutate(undefined, { onSuccess: () => toast.success("Refreshed limits"), onError: (err) => toast.error(err.message) })}
        >
          <RefreshCw className={cn("size-3", probe.isPending && "animate-spin")} />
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
              {sub.windows.length > 0 ? <QuotaWindows windows={sub.windows} className="max-w-[60%]" /> : <span className="text-caption text-muted-foreground-3">—</span>}
            </div>
          );
        })}
      </SettingsCard>
    </SettingsSection>
  );
}
