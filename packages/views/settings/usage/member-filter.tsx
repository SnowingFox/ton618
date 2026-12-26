import type * as React from "react";
import { ChevronDown } from "lucide-react";
import { useCanChangeWorkspaceConfig, type UsageBreakdownRow } from "@ton618/core";
import { Button, DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from "@ton618/ui";
import { billedMembers } from "./billed-members";
import { useRangeSummary } from "./use-usage-page";
import { memberName } from "./usage-day";
import type { UsageRangeState } from "./usage-model";
import { formatMicrosCompact } from "./usage-summary-model";

const ALL = "all";

/** Whose turns the table shows. An admin also reads what each member spent of the credits, as far as there is something. */
export function MemberFilter({ members, range, value, onChange }: {
  members: readonly UsageBreakdownRow[];
  range: UsageRangeState;
  /** "" = everybody's. */
  value: string;
  onChange: (member: string) => void;
}): React.JSX.Element | null {
  const admin = useCanChangeWorkspaceConfig().canChange;
  const summary = useRangeSummary(range).data;
  const billed = new Map((admin ? billedMembers(summary) : []).map((m) => [m.key, m]));
  const shown = members.filter((m) => m.key).map((m) => ({ key: m.key, label: memberName(m) }));
  // Credits are the workspace's: they also name who spent some only in threads that the reader can't open.
  for (const m of billed.values()) if (m.key !== "unattributed" && !shown.some((s) => s.key === m.key)) shown.push({ key: m.key, label: m.label });
  if (shown.length < 2 && !value) return null;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger render={<Button variant="ghost" size="xs" aria-label="Filter by member" className="max-w-44 text-muted-foreground-1" />}>
        <span className="truncate">{value ? (shown.find((m) => m.key === value)?.label ?? "Member") : "All members"}</span> <ChevronDown className="size-3 shrink-0 text-muted-foreground-3" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="max-h-(--available-height) w-56 overflow-y-auto flat-overlay">
        <DropdownMenuRadioGroup value={value || ALL} onValueChange={(id: string) => onChange(id === ALL ? "" : id)}>
          <DropdownMenuRadioItem value={ALL}>All members</DropdownMenuRadioItem>
          {shown.map((m) => (
            <DropdownMenuRadioItem key={m.key} value={m.key}>
              <span className="min-w-0 flex-1 truncate">{m.label}</span>
              {billed.has(m.key) && <span className="shrink-0 text-muted-foreground-2 tabular-nums">{formatMicrosCompact(billed.get(m.key)!.micros)}</span>}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
