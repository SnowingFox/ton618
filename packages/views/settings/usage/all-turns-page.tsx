import * as React from "react";
import { useUsage, useWorkspaceStore, type HarnessId } from "@ton618/core";
import { HarnessLogo, Notice, NoticeAction, ViewTabs, cn } from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER } from "../../common/format";
import { SettingsPageHeader } from "../settings-page-header";
import { MemberFilter } from "./member-filter";
import { useModelNames, useUsageRange } from "./use-usage-page";
import { buildUsageQuery } from "./usage-model";
import { UsageRangeControl } from "./usage-range-control";
import { UsageTurnsTable } from "./usage-turns-table";

const TURN_LIMIT_STEPS = [200, 500] as const;

/** Behind the Models tab: every turn of the range. */
export function AllTurnsPage(): React.JSX.Element {
  // What somebody has chosen goes with them.
  return <AllTurns key={useWorkspaceStore((s) => s.scopeRevision)} />;
}

function AllTurns(): React.JSX.Element {
  const [range, setRange] = useUsageRange({ page: "turns" });
  const [harness, setHarness] = React.useState<"all" | HarnessId>("all");
  const [member, setMember] = React.useState("");
  const [step, setStep] = React.useState(0);
  const limit = TURN_LIMIT_STEPS[step]!;
  const query = useUsage(React.useMemo(() => ({ ...buildUsageQuery(range, harness, limit), member }), [harness, limit, member, range]));
  const turns = query.data?.turns ?? [];
  const name = useModelNames();
  React.useEffect(() => setStep(0), [range, harness, member]);

  return (
    <div className="@container flex min-w-0 flex-col gap-3">
      <SettingsPageHeader title="All turns" />
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3">
        <ViewTabs
          label="Harness"
          value={harness}
          onValueChange={setHarness}
          items={(["all", ...HARNESS_ORDER] as const).map((h) => ({
            id: h,
            label: h === "all" ? "All" : <><HarnessLogo harness={h} size={12} mono={harness !== h} />{HARNESS_META[h].shortLabel}</>,
          }))}
        />
        <div className="flex min-w-0 max-w-full flex-wrap items-center gap-x-1.5">
          <MemberFilter members={query.data?.byMember ?? []} range={range} value={member} onChange={setMember} />
          <UsageRangeControl range={range} onRange={setRange} />
        </div>
      </div>
      {!query.data && query.isError ? (
        <Notice details={[{ label: "Message", value: query.error.message }]} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
          The turns couldn't load.
        </Notice>
      ) : (
        <div className={cn("transition-opacity duration-200", query.isPlaceholderData && "opacity-70")}>
          <UsageTurnsTable
            turns={turns}
            loading={!query.data}
            canLoadMore={turns.length >= limit && step < TURN_LIMIT_STEPS.length - 1}
            loadingMore={query.isFetching && step > 0}
            onLoadMore={() => setStep((s) => Math.min(TURN_LIMIT_STEPS.length - 1, s + 1))}
            modelName={name}
          />
        </div>
      )}
    </div>
  );
}
