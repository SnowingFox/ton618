import * as React from "react";
import { Check, ListFilter } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger, Pressable } from "@ton618/ui";
import { ISSUE_PRIORITY_LABEL, ISSUE_PRIORITY_ORDER, ISSUE_STATUS_LABEL } from "../workspace-panel/issue-model";
import { ListToolbarButton } from "./issue-list-toolbar";
import { IssueStatusIcon, PriorityBars } from "../workspace-panel/issue-primitives";
import { activeFilterCount, EMPTY_FILTERS, GLOBAL_ISSUE_STATUS_ORDER, toggleIn, type GlobalIssueFilters } from "./issues-scope";

export function GlobalFilterPopover({
  filters,
  onChange,
  labelOptions,
}: {
  filters: GlobalIssueFilters;
  onChange: (next: GlobalIssueFilters) => void;
  labelOptions: readonly string[];
}): React.JSX.Element {
  const count = activeFilterCount(filters);
  const row =
    "flex w-full cursor-pointer items-center gap-2 rounded-md px-1.5 py-1 text-left text-caption text-foreground/90 transition-colors hover:bg-popover-hover";
  return (
    <Popover>
      <PopoverTrigger
        render={
          <ListToolbarButton
            aria-label={count > 0 ? `Filter (${count} active)` : "Filter"}
            title="Filter"
            active={count > 0}
            className="relative"
          />
        }
      >
        <ListFilter />
        {count > 0 && (
          <span className="absolute -top-0.5 -right-0.5 grid size-3 place-items-center rounded-full bg-foreground text-[8px] font-semibold text-background tabular-nums">
            {count}
          </span>
        )}
      </PopoverTrigger>
      <PopoverContent
        align="end"
        className="max-h-[min(28rem,var(--available-height))] w-60 gap-2 overflow-y-auto p-2"
      >
        <div className="flex items-center justify-between px-1">
          <span className="text-caption font-medium text-foreground">Filter</span>
          {count > 0 && (
            <Pressable
              type="button"
              onClick={() => onChange(EMPTY_FILTERS)}
              className="cursor-pointer text-micro text-muted-foreground-2 hover:text-foreground"
            >
              Clear
            </Pressable>
          )}
        </div>
        <div className="flex flex-col">
          <span className="px-1.5 pb-0.5 text-micro text-muted-foreground-3">Status</span>
          {GLOBAL_ISSUE_STATUS_ORDER.map((st) => (
            <Pressable
              key={st}
              type="button"
              onClick={() =>
                onChange({ ...filters, statuses: toggleIn(filters.statuses, st) })
              }
              className={row}
            >
              <IssueStatusIcon status={st} size={13} />
              <span className="flex-1">{ISSUE_STATUS_LABEL[st]}</span>
              {filters.statuses.has(st) && (
                <Check className="size-3 text-muted-foreground-1" />
              )}
            </Pressable>
          ))}
        </div>
        <div className="flex flex-col">
          <span className="px-1.5 pb-0.5 text-micro text-muted-foreground-3">Priority</span>
          {ISSUE_PRIORITY_ORDER.map((p) => (
            <Pressable
              key={p}
              type="button"
              onClick={() =>
                onChange({ ...filters, priorities: toggleIn(filters.priorities, p) })
              }
              className={row}
            >
              <PriorityBars priority={p} />
              <span className="flex-1">{ISSUE_PRIORITY_LABEL[p]}</span>
              {filters.priorities.has(p) && (
                <Check className="size-3 text-muted-foreground-1" />
              )}
            </Pressable>
          ))}
        </div>
        {labelOptions.length > 0 && (
          <div className="flex flex-col">
            <span className="px-1.5 pb-0.5 text-micro text-muted-foreground-3">Labels</span>
            {labelOptions.map((l) => (
              <Pressable
                key={l}
                type="button"
                onClick={() =>
                  onChange({ ...filters, labels: toggleIn(filters.labels, l) })
                }
                className={row}
              >
                <span className="size-2 shrink-0 rounded-full bg-muted-foreground-3" />
                <span className="min-w-0 flex-1 truncate">{l}</span>
                {filters.labels.has(l) && (
                  <Check className="size-3 text-muted-foreground-1" />
                )}
              </Pressable>
            ))}
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
