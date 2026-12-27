import * as React from "react";
import { History } from "lucide-react";
import { Ton618ApiError, useCloudConfig, useSandboxUsage, useUsageSummary } from "@ton618/core";
import { COPIES_NOTICE } from "@ton618/core/cloud/copies-notice";
import { Button, Notice, NoticeAction, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { SANDBOX_HISTORY, sandboxesPath } from "../../cloud/cloud-model";
import { SandboxDrawer } from "../../cloud/sandbox-drawer";
import { useNavigation } from "../../navigation";
import { SandboxMemoryCard } from "./sandbox-memory-card";
import { SandboxUsageCards } from "./sandbox-usage-cards";
import { describeRange, type UsageRangeState } from "./usage-model";
import { UsageRangeControl, rangeBounds } from "./usage-range-control";
import { localTimeZone } from "./usage-summary-model";

/**
 * Everything about Cloud sandboxes (TON-425): the person's own ones now, what they used in this
 * workspace in a range, and the history in a drawer. `?sandbox=` in the address opens the drawer.
 */
export function SandboxesSection({ pageLoading }: {
  /** The cards above still change their height. */
  pageLoading: boolean;
}): React.JSX.Element | null {
  const config = useCloudConfig().data;
  const enabled = config?.enabled === true;
  const nav = useNavigation();
  const opened = nav.searchParams.get("sandbox");
  const section = React.useRef<HTMLElement>(null);
  const wanted = nav.hash === "#sandboxes";
  React.useEffect(() => {
    if (enabled && wanted) section.current?.scrollIntoView({ block: "start" });
  }, [enabled, wanted, pageLoading]);

  const open = (id: string | null) => nav.push(sandboxesPath(id ?? SANDBOX_HISTORY));
  if (!enabled) return null;
  return (
    <section ref={section} id="sandboxes" aria-label="Sandboxes" className="flex min-w-0 scroll-mt-4 flex-col gap-4">
      <div className="-mb-1 flex items-center justify-between gap-3 px-0.5">
        <h2 className="text-label font-medium text-foreground">Sandboxes</h2>
        <Tooltip>
          <TooltipTrigger render={<Button variant="ghost" size="icon-xs" aria-label="History" onClick={() => open(null)} className="text-muted-foreground-2" />}>
            <History />
          </TooltipTrigger>
          <TooltipContent>History</TooltipContent>
        </Tooltip>
      </div>
      <SandboxMemoryCard onOpenSandbox={open} />
      <SandboxUsageRange onOpenSandbox={open} />
      {config.copies && <p data-slot="cloud-copies-notice" className="px-0.5 text-micro text-pretty text-muted-foreground-2">{COPIES_NOTICE.en}</p>}
      {opened && (
        <SandboxDrawer sandboxId={opened === SANDBOX_HISTORY ? null : opened} onOpen={open} onClose={() => nav.replace(nav.pathname)} />
      )}
    </section>
  );
}

function SandboxUsageRange({ onOpenSandbox }: { onOpenSandbox: (id: string) => void }): React.JSX.Element | null {
  const [range, setRange] = React.useState<UsageRangeState>({ range: "30d" });
  const bounds = React.useMemo(() => rangeBounds(range), [range]);
  const usage = useSandboxUsage({ ...bounds, tz: localTimeZone() });
  // The same answer as the cards at the top of the page.
  const period = useUsageSummary({ tz: localTimeZone(), source: "all" });
  if (!usage.data && usage.error instanceof Ton618ApiError && usage.error.status === 404) return null;
  const rangeLabel = describeRange(range);
  return (
    <>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3">
        <UsageRangeControl label="Sandboxes range" range={range} onRange={setRange} />
        <span className="text-micro text-muted-foreground-2">{rangeLabel}, in this workspace</span>
      </div>
      {!usage.data && usage.isError ? (
        <Notice details={[{ label: "Message", value: usage.error.message }]} action={<NoticeAction onClick={() => void usage.refetch()}>Try again</NoticeAction>}>
          What the sandboxes used couldn't load.
        </Notice>
      ) : (
        <div className={cn("flex flex-col gap-4 transition-opacity duration-200", usage.isPlaceholderData && "opacity-70")}>
          <SandboxUsageCards usage={usage.data} period={period.data} rangeLabel={rangeLabel} onOpenSandbox={onOpenSandbox} />
        </div>
      )}
    </>
  );
}
