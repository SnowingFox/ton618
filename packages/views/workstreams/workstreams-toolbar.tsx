import * as React from "react";
import { Check, ListFilter, Plus, Search, SlidersHorizontal } from "lucide-react";
import type { WorkstreamCard } from "@ton618/core";
import { Button, Popover, PopoverContent, PopoverTrigger, Pressable, Switch } from "@ton618/ui";
import { ISSUE_STATUS_LABEL } from "../workspace-panel/issue-model";
import { IssueStatusIcon, PanelIconButton } from "../workspace-panel/issue-primitives";
import { openNewWorkstreamDialog } from "./workstream-dialog-store";
import { WorkstreamsLarkPopover } from "./workstreams-lark-popover";
import { NO_FILTERS, WORKSTREAM_STATUSES, type WorkstreamFilters } from "./workstreams-page-model";

interface ToolbarProps {
  all: readonly WorkstreamCard[];
  searchOpen: boolean;
  toggleSearch: () => void;
  filters: WorkstreamFilters;
  setFilters: (filters: WorkstreamFilters) => void;
  grouped: boolean;
  setGrouped: (value: boolean) => void;
  people: boolean;
  setPeople: (value: boolean) => void;
}

export function WorkstreamsToolbar({
  all, searchOpen, toggleSearch, filters, setFilters, grouped, setGrouped, people, setPeople,
}: ToolbarProps): React.JSX.Element {
  const active = filters.statuses.length > 0 || filters.bound;
  return (
    <div className="flex items-center gap-1 sm:gap-1.5">
      <PanelIconButton aria-label="Search workstreams" title="Search" active={searchOpen} onClick={toggleSearch}>
        <Search />
      </PanelIconButton>
      <Popover>
        <PopoverTrigger render={<PanelIconButton aria-label="Filter workstreams" title="Filter" active={active} />}>
          <ListFilter />
        </PopoverTrigger>
        <PopoverContent align="end" className="w-52 gap-1 p-2">
          <div className="flex h-6 items-center justify-between px-1.5 text-caption font-medium">
            Status
            {active && <Button variant="ghost" size="xs" onClick={() => setFilters(NO_FILTERS)}>Clear</Button>}
          </div>
          {WORKSTREAM_STATUSES.map((status) => {
            const checked = filters.statuses.includes(status);
            return (
              <Pressable
                key={status}
                aria-pressed={checked}
                className="flex h-7 cursor-pointer items-center gap-2 rounded-sm px-1.5 text-caption hover:bg-secondary"
                onClick={() => setFilters({ ...filters, statuses: checked
                  ? filters.statuses.filter((value) => value !== status)
                  : [...filters.statuses, status] })}
              >
                <IssueStatusIcon status={status} size={13} />
                {ISSUE_STATUS_LABEL[status]}
                {checked && <Check className="ml-auto size-3.5" />}
              </Pressable>
            );
          })}
          <label className="mt-1 flex cursor-pointer items-center justify-between border-t border-border-1 px-1.5 pt-2 text-caption">
            Bound to Lark
            <Switch size="sm" checked={filters.bound} onCheckedChange={(bound) => setFilters({ ...filters, bound })} />
          </label>
        </PopoverContent>
      </Popover>
      <Popover>
        <PopoverTrigger render={<PanelIconButton aria-label="Display options" title="Display options" />}>
          <SlidersHorizontal />
        </PopoverTrigger>
        <PopoverContent align="end" className="w-56 gap-2 p-2.5 text-caption">
          <span className="font-medium">Display</span>
          <label className="flex cursor-pointer items-center justify-between gap-2">
            Group by status
            <Switch size="sm" checked={grouped} onCheckedChange={setGrouped} />
          </label>
          <label className="flex cursor-pointer items-center justify-between gap-2">
            Show members
            <Switch size="sm" checked={people} onCheckedChange={setPeople} />
          </label>
        </PopoverContent>
      </Popover>
      <WorkstreamsLarkPopover workstreams={all} />
      <Button variant="ghost" size="sm" aria-label="New workstream" className="max-sm:size-7 max-sm:px-0" onClick={openNewWorkstreamDialog}>
        <Plus />
        <span className="hidden sm:inline">New workstream</span>
      </Button>
    </div>
  );
}
