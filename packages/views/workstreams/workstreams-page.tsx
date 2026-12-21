import * as React from "react";
import { Plus, Search, Workflow, X } from "lucide-react";
import { useAuthMe, useWorkstreams, type IssueStatus, type WorkstreamCard } from "@ton618/core";
import { Button, Input, Skeleton, ViewTabs } from "@ton618/ui";
import { TopBar } from "../shell/topbar";
import { ISSUE_STATUS_LABEL } from "../workspace-panel/issue-model";
import { CollapsibleGroup, IssueStatusIcon, PanelIconButton, SectionHeader } from "../workspace-panel/issue-primitives";
import { openNewWorkstreamDialog } from "./workstream-dialog-store";
import { WorkstreamListRow } from "./workstreams-list-row";
import { WorkstreamsToolbar } from "./workstreams-toolbar";
import { isWorkstreamMember, NO_FILTERS, workstreamsPageModel, type WorkstreamScope } from "./workstreams-page-model";

export function WorkstreamsPage(): React.JSX.Element {
  const query = useWorkstreams();
  const me = useAuthMe();
  const viewer = me.data?.userId;
  const [scope, setScope] = React.useState<WorkstreamScope>("for_you");
  const [search, setSearch] = React.useState("");
  const [searchOpen, setSearchOpen] = React.useState(false);
  const [filters, setFilters] = React.useState(NO_FILTERS);
  const [grouped, setGrouped] = React.useState(true);
  const [people, setPeople] = React.useState(true);
  const [collapsed, setCollapsed] = React.useState<readonly IssueStatus[]>(["cancelled"]);
  const { all, tabs, rows, groups } = React.useMemo(
    () => workstreamsPageModel(query.data ?? [], viewer, scope, search, filters),
    [query.data, viewer, scope, search, filters],
  );
  const loading = query.isPending || me.isPending;
  const toggleSearch = () => {
    if (searchOpen) setSearch("");
    setSearchOpen(!searchOpen);
  };
  const renderRows = (items: readonly WorkstreamCard[]) => items.map((row) => (
    <WorkstreamListRow
      key={row.id}
      row={row}
      people={people}
      editable={me.data?.kind === "local_owner" || isWorkstreamMember(row, viewer)}
    />
  ));

  return (
    <div data-slot="workstreams-page" className="flex h-full min-h-0 min-w-0 flex-col bg-panel">
      <TopBar
        title={
          <span className="flex items-center gap-2">
            <Workflow className="size-4 shrink-0 text-muted-foreground-1" />
            <span>Workstreams</span>
            {loading ? (
              <Skeleton data-slot="workstreams-count-skeleton" className="h-3.5 w-6 rounded-[3px]" />
            ) : (
              <span className="text-caption font-normal text-muted-foreground-2 tabular-nums">{all.length}</span>
            )}
          </span>
        }
        actions={
          <WorkstreamsToolbar
            all={all} filters={filters} setFilters={setFilters}
            searchOpen={searchOpen} toggleSearch={toggleSearch}
            people={people} setPeople={setPeople}
            grouped={grouped} setGrouped={setGrouped}
          />
        }
      />
      <div className="flex shrink-0 items-center border-b-[0.5px] border-border-1 px-3 py-0.5 sm:px-4">
        <ViewTabs<WorkstreamScope>
          label="Workstream scope"
          value={scope}
          onValueChange={setScope}
          className="flex-1 max-sm:gap-1 max-sm:[&_[role=tab]]:gap-1 max-sm:[&_[role=tab]]:px-1.5"
          items={tabs.map(({ id, label, count }) => ({
            id,
            label: (
              <>
                {id === "assigned" || id === "created" ? (
                  <>
                    <span className="sm:hidden">{id === "assigned" ? "Mine" : "Created"}</span>
                    <span className="hidden sm:inline">{label}</span>
                  </>
                ) : label}
                <span className="min-w-[1ch] text-muted-foreground-3 tabular-nums">{loading ? "–" : count}</span>
              </>
            ),
          }))}
        />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 py-3 sm:px-4">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-2.5">
          {searchOpen && (
            <div className="relative">
              <Search className="absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground-2" />
              <Input
                autoFocus
                aria-label="Search workstreams"
                placeholder="Search by title, issue code, member or group…"
                className="h-8 pr-8 pl-8 text-caption"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                onKeyDown={(event) => { if (event.key === "Escape") toggleSearch(); }}
              />
              <PanelIconButton aria-label="Close search" className="absolute top-1 right-1" onClick={toggleSearch}>
                <X />
              </PanelIconButton>
            </div>
          )}
          {loading ? (
            <LoadingWorkstreams />
          ) : query.isError || me.isError ? (
            <div role="alert" className="flex items-center justify-center gap-2 py-10 text-caption text-muted-foreground-2">
              Could not load workstreams.
              <Button variant="outline" size="xs" onClick={() => { void query.refetch(); void me.refetch(); }}>Retry</Button>
            </div>
          ) : rows.length === 0 ? (
            <div className="flex flex-col items-center gap-3 py-12 text-center text-caption text-muted-foreground-2">
              <Workflow className="size-5 text-muted-foreground-3" />
              {all.length === 0 ? (
                <>
                  Create a workstream to track a task on your own or with your team.
                  <Button variant="outline" size="sm" onClick={openNewWorkstreamDialog}><Plus />New workstream</Button>
                </>
              ) : (
                <>
                  No workstreams match this view.
                  <Button variant="outline" size="sm" onClick={() => {
                    setScope("all"); setFilters(NO_FILTERS); setSearch(""); setSearchOpen(false);
                  }}>Show all workstreams</Button>
                </>
              )}
            </div>
          ) : grouped ? groups.map((group) => {
            const { status } = group;
            const open = !collapsed.includes(status);
            return (
              <section key={status} data-status={status} className="flex flex-col gap-0.5">
                <SectionHeader
                  data-section={status}
                  icon={<IssueStatusIcon status={status} size={13} />}
                  label={ISSUE_STATUS_LABEL[status]}
                  count={group.rows.length}
                  open={open}
                  onToggle={() => setCollapsed(open ? [...collapsed, status] : collapsed.filter((s) => s !== status))}
                />
                <CollapsibleGroup open={open}>
                  <div className="flex flex-col pt-0.5">{renderRows(group.rows)}</div>
                </CollapsibleGroup>
              </section>
            );
          }) : <div className="flex flex-col">{renderRows(rows)}</div>}
        </div>
      </div>
    </div>
  );
}

function LoadingWorkstreams() {
  return (
    <section aria-label="Loading workstreams" data-slot="workstreams-loading-panel" className="flex flex-col gap-2.5">
      {[0, 1].map((group) => (
        <div key={group} className="flex flex-col" aria-hidden="true">
          <div className="mb-1 flex h-8 items-center rounded-lg bg-secondary/65 px-2.5">
            <Skeleton className="h-3 w-24 rounded-[3px]" />
          </div>
          {[0, 1, 2].map((row) => (
            <div key={row} data-slot="workstreams-row-skeleton" className="flex h-10 items-center gap-2 px-2 sm:h-8">
              <Skeleton className="size-3.5 rounded-full" />
              <Skeleton className="h-3 w-12 rounded-sm" />
              <Skeleton className="size-4 rounded-sm" />
              <Skeleton className="h-3 w-1/3 rounded-sm" />
              <Skeleton className="ml-auto h-3 w-14 rounded-sm" />
            </div>
          ))}
        </div>
      ))}
    </section>
  );
}
