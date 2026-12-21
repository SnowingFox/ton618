import * as React from "react";
import { Check, ListFilter } from "lucide-react";
import type { IssuePriority, IssueStatus } from "@ton618/core";
import { Pressable, Popover, PopoverContent, PopoverTrigger } from "@ton618/ui";
import {
  ISSUE_PRIORITY_LABEL,
  ISSUE_PRIORITY_ORDER,
  ISSUE_STATUS_LABEL,
  ISSUE_STATUS_ORDER,
} from "./issue-model";
import { IssueStatusIcon, PanelIconButton, PriorityBars } from "./issue-primitives";

/** Status, priority and label filters of the panel Issues tab. */
export interface IssueFilters {
  statuses: Set<IssueStatus>;
  priorities: Set<IssuePriority>;
  labels: Set<string>;
}

export const EMPTY_FILTERS: IssueFilters = {
  statuses: new Set(),
  priorities: new Set(),
  labels: new Set(),
};

export function toggleIn<T>(set: Set<T>, value: T): Set<T> {
  const next = new Set(set);
  if (next.has(value)) next.delete(value);
  else next.add(value);
  return next;
}

export function filterCount(f: IssueFilters): number {
  return f.statuses.size + f.priorities.size + f.labels.size;
}

/** The Filter icon and its popover (status, priority, labels). */
export function FilterPopover({
  filters,
  onChange,
  labelOptions,
}: {
  filters: IssueFilters;
  onChange: (next: IssueFilters) => void;
  labelOptions: readonly string[];
}): React.JSX.Element {
  const count = filterCount(filters);
  const row =
    "flex w-full cursor-pointer items-center gap-2 rounded-md px-1.5 py-1 text-left text-caption text-foreground/90 transition-colors hover:bg-popover-hover";
  return (
    <Popover>
      <PopoverTrigger
        render={
          <PanelIconButton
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
      <PopoverContent align="end" className="max-h-[min(28rem,var(--available-height))] w-60 gap-2 overflow-y-auto p-2 flat-overlay">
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
          {ISSUE_STATUS_ORDER.map((st) => (
            <Pressable
              key={st}
              type="button"
              onClick={() => onChange({ ...filters, statuses: toggleIn(filters.statuses, st) })}
              className={row}
            >
              <IssueStatusIcon status={st} size={13} />
              <span className="flex-1">{ISSUE_STATUS_LABEL[st]}</span>
              {filters.statuses.has(st) && <Check className="size-3 text-muted-foreground-1" />}
            </Pressable>
          ))}
        </div>
        <div className="flex flex-col">
          <span className="px-1.5 pb-0.5 text-micro text-muted-foreground-3">Priority</span>
          {ISSUE_PRIORITY_ORDER.map((p) => (
            <Pressable
              key={p}
              type="button"
              onClick={() => onChange({ ...filters, priorities: toggleIn(filters.priorities, p) })}
              className={row}
            >
              <PriorityBars priority={p} />
              <span className="flex-1">{ISSUE_PRIORITY_LABEL[p]}</span>
              {filters.priorities.has(p) && <Check className="size-3 text-muted-foreground-1" />}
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
                onClick={() => onChange({ ...filters, labels: toggleIn(filters.labels, l) })}
                className={row}
              >
                <span className="size-2 shrink-0 rounded-full bg-muted-foreground-3" />
                <span className="min-w-0 flex-1 truncate">{l}</span>
                {filters.labels.has(l) && <Check className="size-3 text-muted-foreground-1" />}
              </Pressable>
            ))}
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
