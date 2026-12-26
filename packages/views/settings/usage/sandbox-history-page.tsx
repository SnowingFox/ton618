import * as React from "react";
import { Navigate } from "react-router-dom";
import { Ton618ApiError, useCloudConfig, useSandboxUsage } from "@ton618/core";
import { COPIES_NOTICE } from "@ton618/core/cloud/copies-notice";
import { Notice, NoticeAction, SettingsSection, cn } from "@ton618/ui";
import { SandboxDrawer } from "../../cloud/sandbox-drawer";
import { SandboxHistory } from "../../cloud/sandbox-history";
import { useNavigation } from "../../navigation";
import { SettingsPageHeader } from "../settings-page-header";
import { SandboxMemoryCard } from "./sandbox-memory-card";
import { SandboxUsageCards } from "./sandbox-usage-cards";
import { useCloudHere, useRangeSummary, useUsageRange } from "./use-usage-page";
import { USAGE_PATH, usageAddress } from "./usage-address";
import { describeRange, type UsageRangeState } from "./usage-model";
import { UsageRangeControl, rangeBounds } from "./usage-range-control";
import { localTimeZone } from "./usage-summary-model";

/** Behind the Sandboxes tab: what runs in detail, what the time went into, and every sandbox that ever ran. */
export function SandboxHistoryPage(): React.JSX.Element | null {
  const nav = useNavigation();
  const here = useCloudHere();
  const [range, setRange] = useUsageRange({ page: "history" });
  const copies = useCloudConfig().data?.copies;
  const opened = nav.searchParams.get("sandbox");
  const open = (id: string) => nav.push(usageAddress({ range, page: "history", sandbox: id }));
  if (here === false) return <Navigate to={USAGE_PATH} replace />;
  if (!here) return null;
  return (
    <div data-slot="sandbox-history-page" className="@container flex min-w-0 flex-col gap-6">
      <SettingsPageHeader title="History" />
      <SandboxMemoryCard onOpenSandbox={open} />
      <UsedInRange range={range} onRange={setRange} onOpenSandbox={open} />
      <SandboxHistory onOpen={open} />
      {copies && <p data-slot="cloud-copies-notice" className="px-0.5 text-micro text-pretty text-muted-foreground-2">{COPIES_NOTICE.en}</p>}
      {opened && <SandboxDrawer sandboxId={opened} onClose={() => nav.replace(usageAddress({ range, page: "history" }))} />}
    </div>
  );
}

function UsedInRange({ range, onRange, onOpenSandbox }: { range: UsageRangeState; onRange: (range: UsageRangeState) => void; onOpenSandbox: (id: string) => void }): React.JSX.Element | null {
  const bounds = React.useMemo(() => rangeBounds(range), [range]);
  const usage = useSandboxUsage({ ...bounds, tz: localTimeZone() });
  const period = useRangeSummary(range).data?.cloudPeriod;
  if (!usage.data && usage.error instanceof Ton618ApiError && usage.error.status === 404) return null; // an older server doesn't count it
  return (
    <SettingsSection title="Time used" action={<UsageRangeControl range={range} onRange={onRange} />}>
      {!usage.data && usage.isError ? (
        <Notice details={[{ label: "Message", value: usage.error.message }]} action={<NoticeAction onClick={() => void usage.refetch()}>Try again</NoticeAction>}>
          What the sandboxes used couldn't load.
        </Notice>
      ) : (
        <div className={cn("transition-opacity duration-200", usage.isPlaceholderData && "opacity-70")}>
          <SandboxUsageCards usage={usage.data} period={period} rangeLabel={describeRange(range)} onOpenSandbox={onOpenSandbox} />
        </div>
      )}
    </SettingsSection>
  );
}
