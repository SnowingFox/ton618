import type * as React from "react";
import { useAuthMe, useCanChangeWorkspaceConfig, type UsageSummary } from "@ton618/core";
import { AppLink } from "../../navigation";
import { DetailRows } from "./usage-overview-parts";
import { formatMicrosCompact } from "./usage-summary-model";

/** Who spent the workspace's credits, the most first. */
export function billedMembers(summary: UsageSummary | undefined): { key: string; label: string; micros: number }[] {
  return (summary?.splits.member ?? [])
    .map((m) => ({ key: m.key, label: m.label, micros: m.totals.billedMicros }))
    .filter((m) => m.micros > 0)
    .sort((a, b) => b.micros - a.micros || a.label.localeCompare(b.label));
}

const FIRST = 5;

/** For an admin, behind the cost: the members who spent the most. Nothing when it was only the reader. */
export function BilledMembers({ summary, all }: { summary: UsageSummary | undefined; all: string }): React.JSX.Element | null {
  const admin = useCanChangeWorkspaceConfig().canChange;
  const me = useAuthMe().data?.userId;
  const members = billedMembers(summary);
  if (!admin || members.length === 0 || (members.length === 1 && members[0]!.key === me)) return null;
  return (
    <>
      <DetailRows
        title="Billed, by member"
        most={FIRST}
        rows={members.map((m) => ({ key: m.key, label: m.label, values: [formatMicrosCompact(m.micros)] }))}
        rest={(from) => [formatMicrosCompact(members.slice(from).reduce((n, m) => n + m.micros, 0))]}
      />
      <AppLink to={all} className="w-fit text-caption text-muted-foreground-1 transition-colors hover:text-foreground">All</AppLink>
    </>
  );
}
