import * as React from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { Calendar, Check, CircleDot, Cloud, FolderGit2, Plus } from "lucide-react";
import {
  useCloudConfig,
  useInfiniteCloudSandboxes,
  useProjects,
  type CloudSandbox,
  type CloudSize,
} from "@galaxia/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
  DurationRoll,
  FILTER_CHIP_TRIGGER_CLASS,
  FilterChip,
  FlipGroup,
  Skeleton,
  cn,
} from "@galaxia/ui";
import { ThreadEntityChip } from "../entities/entity-chips";
import { ThreadGlyph } from "../entities/thread-glyph";
import { useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { useThreadLayout } from "../thread/use-thread-layout";
import { useNow } from "../machines/use-live-ui";
import {
  CLOUD_DATE_RANGES,
  CLOUD_STATE_FILTERS,
  cloudRangeFrom,
  cloudRunMs,
  cloudServiceLabel,
  cloudSizeLabel,
  cloudStateMeta,
  historyQueryStates,
  type CloudStateTone,
  formatCloudCost,
  formatCloudRunTime,
  formatCloudStarted,
  isCloudSandboxTicking,
  parseCloudFilters,
  serializeCloudFilters,
  stateFilterLabel,
  type CloudHistoryFilters,
} from "./cloud-model";
import { CloudStateLabel, CopyableId } from "./cloud-state";
import { CloudSandboxSheet } from "./cloud-sandbox-detail";

/**
 * Cloud history (TON-204, design §8.3): every sandbox the caller's threads used, newest first.
 * Rows follow the Threads page row (neutral thread ref, muted meta); filters are chips with ×.
 * The detail opens beside the list (issue-detail layout), full screen on phones.
 */
export function CloudHistoryPage(): React.JSX.Element {
  const { sandboxId } = useParams<{ sandboxId?: string }>();
  const nav = useNavigation();
  const layout = useThreadLayout();
  const [searchParams, setSearchParams] = useSearchParams();
  const filters = React.useMemo(() => parseCloudFilters(searchParams), [searchParams]);
  // A stable lower bound per range choice (recomputed when the range changes, not every render).
  const [anchor] = React.useState(() => Date.now());
  const from = React.useMemo(() => cloudRangeFrom(filters.range, anchor), [filters.range, anchor]);

  const configQuery = useCloudConfig();
  const projectsQuery = useProjects();
  const listQuery = useInfiniteCloudSandboxes({
    state: historyQueryStates(filters.states),
    projectId: filters.projectId,
    from,
    limit: 50,
  });
  const sandboxes = React.useMemo(
    () => {
      const rows = (listQuery.data?.pages ?? []).flatMap((p) => p.sandboxes);
      return filters.states.length ? rows.filter((sb) => filters.states.includes(cloudStateMeta(sb).tone)) : rows;
    },
    [listQuery.data, filters.states],
  );
  const ticking = sandboxes.some(isCloudSandboxTicking);
  const now = useNow(1000, ticking || Boolean(sandboxId));
  const sizes = configQuery.data?.sizes ?? [];
  const projects = (projectsQuery.data ?? []).filter((p) => !p.archived);

  const setFilters = (next: CloudHistoryFilters) => {
    const params = new URLSearchParams(serializeCloudFilters(next));
    setSearchParams(params, { replace: true });
  };
  const query = searchParams.toString();
  const withQuery = (path: string) => (query ? `${path}?${query}` : path);
  const open = (sb: CloudSandbox) => nav.push(withQuery(`/devices/cloud/${encodeURIComponent(sb.id)}`));
  const close = () => nav.push(withQuery("/devices/cloud"));

  const pagesLoaded = listQuery.data?.pages.length ?? 0;
  const { hasNextPage, isFetchingNextPage, isError: listError, fetchNextPage } = listQuery;
  const empty = !listQuery.isLoading && sandboxes.length === 0;
  const MAX_EMPTY_PAGES = 5;
  const autoScanning = empty && Boolean(hasNextPage) && !listError && pagesLoaded < MAX_EMPTY_PAGES;

  // When a client-filtered state (Running / Idle / Sleeping) has no hits on the first page,
  // scan up to MAX_EMPTY_PAGES automatically so short viewports never stall on skeletons.
  React.useEffect(() => {
    if (autoScanning && !isFetchingNextPage) {
      void fetchNextPage();
    }
  }, [autoScanning, isFetchingNextPage, fetchNextPage]);

  // Infinite scroll: a sentinel below the last row loads the next page.
  const sentinelRef = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    const el = sentinelRef.current;
    if (!el || listError || !hasNextPage || empty || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting) && !isFetchingNextPage) {
        void fetchNextPage();
      }
    });
    io.observe(el);
    return () => io.disconnect();
  }, [empty, hasNextPage, isFetchingNextPage, listError, fetchNextPage]);

  const chips: ("state" | "range" | "project")[] = [];
  if (filters.states.length) chips.push("state");
  chips.push("range");
  if (filters.projectId) chips.push("project");

  const projectName = projects.find((p) => p.id === filters.projectId)?.name ?? "Project";
  const filtered = filters.states.length > 0 || Boolean(filters.projectId) || filters.range !== "all";

  return (
    <div data-slot="cloud-history-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar
        crumbs={[
          { label: "Devices", onClick: () => nav.push("/devices") },
          { label: "Cloud", onClick: sandboxId ? close : undefined },
        ]}
      />

      <div ref={layout.containerRef} className="relative flex min-h-0 flex-1">
        <div className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto px-3 py-4 sm:px-6 sm:py-5">
          <div className="mx-auto flex w-full max-w-5xl min-w-0 flex-col gap-3">
            {/* Filter chips, each with ×; "+ Filter" adds the rest. */}
            <FlipGroup
              signature={chips.join(",")}
              className="no-scrollbar -mx-1 flex min-h-7 items-center gap-1.5 overflow-x-auto px-1 py-0.5"
            >
              {filters.states.length > 0 && (
                <StateChip
                  states={filters.states}
                  onChange={(states) => setFilters({ ...filters, states })}
                />
              )}
              <FilterChip
                data-flip-key="chip:range"
                data-slot="cloud-filter-range"
                icon={<Calendar />}
                field="Started"
                op="in"
                value={CLOUD_DATE_RANGES.find((r) => r.id === filters.range)?.label ?? "Last 7 days"}
                onRemove={filters.range !== "all" ? () => setFilters({ ...filters, range: "all" }) : undefined}
                removeLabel="Remove date filter"
                renderValue={({ className, children }) => (
                  <DropdownMenu>
                    <DropdownMenuTrigger render={<button type="button" className={cn(className, FILTER_CHIP_TRIGGER_CLASS)} />}>
                      {children}
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="start" className="w-48 flat-overlay">
                      {CLOUD_DATE_RANGES.map((r) => (
                        <DropdownMenuItem key={r.id} onClick={() => setFilters({ ...filters, range: r.id })}>
                          <span className="flex-1">{r.label}</span>
                          <Check className={cn("size-3.5", r.id === filters.range ? "text-foreground" : "invisible")} />
                        </DropdownMenuItem>
                      ))}
                    </DropdownMenuContent>
                  </DropdownMenu>
                )}
              />
              {filters.projectId && (
                <FilterChip
                  data-flip-key="chip:project"
                  icon={<FolderGit2 />}
                  field="Project"
                  value={projectName}
                  onRemove={() => setFilters({ ...filters, projectId: undefined })}
                  removeLabel="Remove project filter"
                />
              )}
              <AddFilterMenu
                filters={filters}
                projects={projects.map((p) => ({ id: p.id, name: p.name }))}
                onChange={setFilters}
              />
            </FlipGroup>

            {/* The list: one hairline card of 40px rows. */}
            <div
              data-slot="cloud-history-list"
              className="@container/clist overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card"
            >
              <ListHeader />
              {listQuery.isLoading || autoScanning ? (
                Array.from({ length: 6 }, (_, i) => <CloudRowSkeleton key={i} />)
              ) : listQuery.isError && sandboxes.length === 0 ? (
                <div className="px-4 py-8 text-center text-caption text-muted-foreground-2">
                  Couldn't load Cloud history. {listQuery.error?.message}
                </div>
              ) : empty ? (
                <EmptyHistory
                  filtered={filtered}
                  enabled={configQuery.data?.enabled !== false}
                  hasMore={Boolean(hasNextPage)}
                  loadingMore={isFetchingNextPage}
                  onLoadMore={() => void fetchNextPage()}
                  onClear={() => setFilters({ states: [], range: "all" })}
                />
              ) : (
                <div className="flex flex-col divide-y-[0.5px] divide-border-1">
                  {sandboxes.map((sb) => (
                    <CloudSandboxRow
                      key={sb.id}
                      sandbox={sb}
                      sizes={sizes}
                      now={now}
                      selected={sb.id === sandboxId}
                      onOpen={() => open(sb)}
                    />
                  ))}
                  {listQuery.isFetchingNextPage && <CloudRowSkeleton />}
                </div>
              )}
              <div ref={sentinelRef} aria-hidden className="h-px" />
            </div>
          </div>
        </div>

        {sandboxId && (
          <CloudSandboxSheet
            key={sandboxId}
            sandboxId={sandboxId}
            presentation={layout.mode}
            now={now}
            onClose={close}
          />
        )}
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Rows
// ---------------------------------------------------------------------------

/**
 * Column template shared by the header and rows. Columns follow the list's own width (container
 * queries), so opening the detail pane beside it drops columns instead of squeezing them.
 */
const ROW_GRID =
  "grid grid-cols-[88px_minmax(0,1fr)_64px] items-center gap-2.5 @xl/clist:gap-3 @xl/clist:grid-cols-[104px_minmax(0,1fr)_96px_80px_64px] @4xl/clist:grid-cols-[104px_minmax(0,1fr)_112px_112px_88px_56px_64px_148px]";
/** Cells shown from the middle width (started, cost) and from the wide width (project, size, request id). */
const MID = "hidden @xl/clist:block";
const WIDE = "hidden @4xl/clist:block";

function ListHeader(): React.JSX.Element {
  return (
    <div
      aria-hidden
      className={cn(
        ROW_GRID,
        "h-8 border-b-[0.5px] border-border-1 px-3 text-micro text-muted-foreground-3",
      )}
    >
      <span>State</span>
      <span>Thread</span>
      <span className={WIDE}>Project</span>
      <span className={MID}>Started</span>
      <span className="text-right">Ran</span>
      <span className={WIDE}>Size</span>
      <span className={cn(MID, "text-right")}>Cost</span>
      <span className={WIDE}>Request ID</span>
    </div>
  );
}

export function CloudSandboxRow({
  sandbox,
  sizes,
  now,
  selected,
  onOpen,
}: {
  sandbox: CloudSandbox;
  sizes: readonly CloudSize[];
  now: number;
  selected?: boolean;
  onOpen: () => void;
}): React.JSX.Element {
  const ticking = isCloudSandboxTicking(sandbox);
  const runMs = cloudRunMs(sandbox, now);
  const meta = cloudStateMeta(sandbox);
  const thread = sandbox.thread;
  const isPrebuild = sandbox.kind === "prebuild";
  return (
    <div
      role="button"
      tabIndex={0}
      data-slot="cloud-sandbox-row"
      data-sandbox-id={sandbox.id}
      data-state={meta.tone}
      aria-current={selected ? "true" : undefined}
      onClick={onOpen}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onOpen();
        }
      }}
      title={`${cloudServiceLabel(sandbox)} · ${sandbox.requestId}`}
      className={cn(
        ROW_GRID,
        "group/crow h-10 cursor-pointer px-3 text-caption outline-none transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-active",
        selected && "bg-row-active",
      )}
    >
      <CloudStateLabel sandbox={sandbox} />

      <span className="flex min-w-0 items-center gap-1.5">
        {isPrebuild ? (
          <>
            <Cloud className="size-3 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />
            <span className="min-w-0 truncate text-foreground/90">Project snapshot build</span>
          </>
        ) : thread ? (
          <span onClick={(e) => e.stopPropagation()} className="flex min-w-0">
            <ThreadEntityChip
              variant="reference"
              thread={{ id: thread.id, code: thread.code, title: thread.title }}
              projectName={sandbox.projectName}
              className="max-w-full gap-1.5 px-0.5 text-caption"
            />
          </span>
        ) : (
          <>
            <ThreadGlyph size={12} />
            <span className="min-w-0 truncate text-muted-foreground-2">Thread deleted</span>
          </>
        )}
        {/* Phones: the project rides along under the title row. */}
      </span>

      <span className={cn(WIDE, "min-w-0 truncate text-muted-foreground-1")}>{sandbox.projectName || "—"}</span>
      <span className={cn(MID, "truncate text-muted-foreground-2 tabular-nums")}>
        {formatCloudStarted(sandbox.startedAt ?? sandbox.requestedAt, now)}
      </span>
      <span className="text-right text-muted-foreground-1 tabular-nums">
        {ticking ? <DurationRoll ms={runMs} align="end" /> : formatCloudRunTime(runMs)}
      </span>
      <span className={cn(WIDE, "truncate text-muted-foreground-2")}>{cloudSizeLabel(sandbox, sizes)}</span>
      <span className={cn(MID, "text-right text-muted-foreground-1 tabular-nums")}>
        {formatCloudCost(sandbox.costMicros)}
      </span>
      <span className={cn(WIDE, "min-w-0")}>
        {sandbox.requestId ? (
          <CopyableId value={sandbox.requestId} label="Request ID" className="max-w-full text-micro" />
        ) : (
          <span className="text-muted-foreground-3">—</span>
        )}
      </span>
    </div>
  );
}

function CloudRowSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden className={cn(ROW_GRID, "h-10 px-3")}>
      <span className="flex items-center gap-1.5">
        <Skeleton className="size-1.5 rounded-full" />
        <Skeleton className="h-3 w-14 rounded-[3px]" />
      </span>
      <span className="flex items-center gap-1.5">
        <Skeleton className="size-3 rounded-[3px]" />
        <Skeleton className="h-3 w-12 rounded-[3px]" />
        <Skeleton className="h-3 w-40 max-w-full rounded-[3px]" />
      </span>
      <Skeleton className={cn(WIDE, "h-3 w-16 rounded-[3px]")} />
      <Skeleton className={cn(MID, "h-3 w-12 rounded-[3px]")} />
      <Skeleton className="ml-auto h-3 w-12 rounded-[3px]" />
      <Skeleton className={cn(WIDE, "h-3 w-10 rounded-[3px]")} />
      <Skeleton className={cn(MID, "ml-auto h-3 w-9 rounded-[3px]")} />
      <Skeleton className={cn(WIDE, "h-3 w-24 rounded-[3px]")} />
    </div>
  );
}

function EmptyHistory({
  filtered,
  enabled,
  hasMore = false,
  loadingMore = false,
  onLoadMore,
  onClear,
}: {
  filtered: boolean;
  enabled: boolean;
  hasMore?: boolean;
  loadingMore?: boolean;
  onLoadMore?: () => void;
  onClear: () => void;
}): React.JSX.Element {
  return (
    <div data-slot="cloud-history-empty" className="flex flex-col items-center gap-2 px-6 py-12 text-center">
      <Cloud className="size-5 text-muted-foreground-3" strokeWidth={1.75} />
      <span className="text-caption text-muted-foreground-2">
        {!enabled
          ? "Cloud isn't set up on this server."
          : filtered
            ? "No sandboxes match these filters."
            : "No cloud sandboxes yet. Continue a thread in cloud to start one."}
      </span>
      <div className="flex items-center gap-3">
        {hasMore && onLoadMore && enabled && (
          <button
            type="button"
            disabled={loadingMore}
            onClick={onLoadMore}
            className="cursor-pointer rounded-sm text-caption font-medium text-muted-foreground-1 underline-offset-2 hover:text-foreground hover:underline disabled:opacity-50"
          >
            {loadingMore ? "Loading…" : "Load older sandboxes"}
          </button>
        )}
        {filtered && enabled && (
          <button
            type="button"
            onClick={onClear}
            className="cursor-pointer rounded-sm text-caption font-medium text-muted-foreground-1 underline-offset-2 hover:text-foreground hover:underline"
          >
            Clear filters
          </button>
        )}
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Filters
// ---------------------------------------------------------------------------

function StateChip({
  states,
  onChange,
}: {
  states: CloudStateTone[];
  onChange: (states: CloudStateTone[]) => void;
}): React.JSX.Element {
  const toggle = (id: CloudStateTone) =>
    onChange(states.includes(id) ? states.filter((s) => s !== id) : [...states, id]);
  return (
    <FilterChip
      data-flip-key="chip:state"
      data-slot="cloud-filter-state"
      icon={<CircleDot />}
      field="State"
      op={states.length > 1 ? "is any of" : "is"}
      value={stateFilterLabel(states)}
      onRemove={() => onChange([])}
      removeLabel="Remove state filter"
      renderValue={({ className, children }) => (
        <DropdownMenu>
          <DropdownMenuTrigger render={<button type="button" className={cn(className, FILTER_CHIP_TRIGGER_CLASS)} />}>
            {children}
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-44 flat-overlay">
            <StateItems states={states} onToggle={toggle} />
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    />
  );
}

function StateItems({
  states,
  onToggle,
}: {
  states: readonly CloudStateTone[];
  onToggle: (id: CloudStateTone) => void;
}): React.JSX.Element {
  return (
    <>
      {CLOUD_STATE_FILTERS.map((f) => (
        <DropdownMenuItem
          key={f.tone}
          closeOnClick={false}
          onClick={() => onToggle(f.tone)}
        >
          <span className="flex-1">{f.label}</span>
          <Check className={cn("size-3.5", states.includes(f.tone) ? "text-foreground" : "invisible")} />
        </DropdownMenuItem>
      ))}
    </>
  );
}

function AddFilterMenu({
  filters,
  projects,
  onChange,
}: {
  filters: CloudHistoryFilters;
  projects: { id: string; name: string }[];
  onChange: (next: CloudHistoryFilters) => void;
}): React.JSX.Element {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <button
            type="button"
            data-slot="cloud-add-filter"
            className="inline-flex h-(--h-control-xs) shrink-0 cursor-pointer items-center gap-1 rounded-[var(--radius-button)] px-1.5 text-caption text-muted-foreground-2 outline-none transition-colors duration-100 hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
          />
        }
      >
        <Plus className="size-3" />
        <span>Filter</span>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-52 flat-overlay">
        <DropdownMenuLabel>State</DropdownMenuLabel>
        <StateItems
          states={filters.states}
          onToggle={(id) =>
            onChange({
              ...filters,
              states: filters.states.includes(id) ? filters.states.filter((s) => s !== id) : [...filters.states, id],
            })
          }
        />
        {projects.length > 0 && (
          <>
            <DropdownMenuLabel>Project</DropdownMenuLabel>
            {projects.map((p) => (
              <DropdownMenuItem key={p.id} onClick={() => onChange({ ...filters, projectId: p.id })}>
                <span className="min-w-0 flex-1 truncate">{p.name}</span>
                <Check className={cn("size-3.5", filters.projectId === p.id ? "text-foreground" : "invisible")} />
              </DropdownMenuItem>
            ))}
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
