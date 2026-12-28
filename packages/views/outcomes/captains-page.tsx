import * as React from "react";
import { ChevronRight, Plus, Target } from "lucide-react";
import {
  isOpenOutcome,
  useAuthMe,
  useOutcome,
  useOutcomes,
  useWorkspaceStore,
  type Outcome,
} from "@ton618/core";
import { Pressable, Button, Skeleton, ViewTabs, cn } from "@ton618/ui";
import { HeaderSearch } from "../common/scoped-list";
import { captainRoutePath, useNavigation } from "../navigation";
import { HeaderIconButton, TopBar } from "../shell/topbar";
import { openNewCaptainDialog } from "../captains/captain-dialog-store";
import { ConnectorsTab } from "../connectors-hub/connectors-tab";
import { CaptainsScopedList } from "./captains-scoped-list";
import { OutcomeCard, OutcomeCardSkeleton } from "./outcome-card";
import { OutcomeDetailSkeleton, OutcomeDetailView, OutcomeHeaderActions } from "./outcome-detail";
import { useOutcomeActionHandler } from "./outcome-actions";
import { NewOutcomeDialog } from "./new-outcome-dialog";
import { NewAutomationDialog } from "../automations/new-automation-dialog";
import { useOutcomeRange } from "./use-outcome-range";
import {
  OUTCOME_STAGES,
  outcomeStage,
  sortOutcomes,
  type OutcomeRange,
  type OutcomeStage,
} from "./outcome-model";

export type CaptainsTab = "captains" | "connectors" | "outcomes" | "automations";

const TABS: readonly { id: CaptainsTab; label: string; to: string }[] = [
  { id: "captains", label: "Captains", to: "/captains" },
  { id: "connectors", label: "Connectors", to: "/captains/connectors" },
  { id: "outcomes", label: "Outcomes", to: "/captains/outcomes" },
  { id: "automations", label: "Automations", to: "/captains/automations" },
];

/**
 * `/captains`: scoped list of regular captains, dedicated Connectors hub for managed connector
 * agents, outcomes board, and automations. Top bar: breadcrumb on the left, search + `+` on the right.
 */
export function CaptainsPage(props: {
  tab: CaptainsTab;
  /** `/captains/outcomes/:ref`: the detail view. */
  outcomeRef?: string;
  /** TON-168's automations list, mounted in the fourth tab. */
  automationsBoard?: React.ReactNode;
}): React.JSX.Element {
  // Reset page, search, drawers and open creation drafts whenever the signed-in reader or workspace changes.
  const scopeRevision = useWorkspaceStore((s) => s.scopeRevision);
  return <ReaderCaptainsPage key={scopeRevision} {...props} />;
}

function ReaderCaptainsPage({
  tab,
  outcomeRef,
  automationsBoard,
}: {
  tab: CaptainsTab;
  outcomeRef?: string;
  automationsBoard?: React.ReactNode;
}): React.JSX.Element {
  const nav = useNavigation();
  const [creating, setCreating] = React.useState(false);
  const [creatingAutomation, setCreatingAutomation] = React.useState(false);
  const [addingConnector, setAddingConnector] = React.useState(false);
  const [search, setSearch] = React.useState<string | null>(null);
  const detail = useOutcome(outcomeRef ?? null);
  const actions = useOutcomeActionHandler(detail.data?.outcome);

  React.useEffect(() => {
    setSearch(null);
  }, [tab]);

  const crumbs: Crumb[] = outcomeRef
    ? [
        { label: "Captains", onClick: () => nav.push("/captains") },
        { label: "Outcomes", onClick: () => nav.push("/captains/outcomes") },
        { label: detail.data?.outcome.title ?? outcomeRef },
      ]
    : [{ label: "Captains" }];

  return (
    <div data-slot="captains-page" className="flex h-full min-h-0 min-w-0 w-full flex-col bg-panel">
      <TopBar
        title={<Breadcrumb crumbs={crumbs} />}
        actions={
          outcomeRef ? (
            detail.data?.outcome.canManage ? (
              <OutcomeHeaderActions outcome={detail.data.outcome} onAction={actions.onAction} pending={actions.pending} />
            ) : null
          ) : tab === "outcomes" ? (
            <HeaderIconButton label="New outcome" onClick={() => setCreating(true)} data-slot="new-outcome">
              <Plus />
            </HeaderIconButton>
          ) : tab === "captains" ? (
            <>
              <HeaderSearch label="Search captains" value={search} onChange={setSearch} slashOpens />
              <HeaderIconButton label="New captain" onClick={openNewCaptainDialog} data-slot="new-captain">
                <Plus />
              </HeaderIconButton>
            </>
          ) : tab === "connectors" ? (
            <>
              <HeaderSearch label="Search connectors" value={search} onChange={setSearch} slashOpens />
              <HeaderIconButton label="Add connector" onClick={() => setAddingConnector(true)} data-slot="add-connector">
                <Plus />
              </HeaderIconButton>
            </>
          ) : automationsBoard ? (
            <HeaderIconButton label="New automation" onClick={() => setCreatingAutomation(true)} data-slot="new-automation">
              <Plus />
            </HeaderIconButton>
          ) : null
        }
      />
      <div className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-2 py-4 sm:px-6 sm:py-5">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-3">
          {!outcomeRef && (
            <div
              role="tablist"
              aria-label="Captains"
              data-slot="view-tabs"
              className="no-scrollbar scroll-fade-x flex min-w-0 items-center gap-1 overflow-x-auto py-0.5 [--scroll-fade-ramp:24px]"
            >
              {TABS.map((t) => {
                const selected = t.id === tab;
                return (
                  <Pressable
                    key={t.id}
                    role="tab"
                    aria-selected={selected}
                    data-tab={t.id}
                    onClick={() => nav.push(t.to)}
                    className={cn(
                      "inline-flex h-7 shrink-0 items-center rounded-[6px] px-2.5 text-label font-medium whitespace-nowrap transition-[color,background-color] duration-150",
                      selected
                        ? "bg-secondary text-foreground"
                        : "text-muted-foreground-1 hover:bg-secondary/55 hover:text-foreground",
                    )}
                  >
                    {t.label}
                  </Pressable>
                );
              })}
            </div>
          )}
          {tab === "captains" && <CaptainsScopedList search={search ?? ""} />}
          {tab === "connectors" && (
            <ConnectorsTab
              search={search ?? ""}
              addOpen={addingConnector}
              onAddOpenChange={setAddingConnector}
            />
          )}
          {tab === "outcomes" &&
            (outcomeRef ? (
              <OutcomeDetailRoute refId={outcomeRef} detail={detail} actions={actions} />
            ) : (
              <OutcomesBoard onCreate={() => setCreating(true)} />
            ))}
          {tab === "automations" &&
            (automationsBoard ?? (
              <div className="rounded-[var(--radius-card)] border-[0.5px] border-dashed border-border-3 bg-popover px-6 py-10 text-center text-label text-muted-foreground-2">
                Automations land here.
              </div>
            ))}
        </div>
      </div>
      <NewOutcomeDialog open={creating} onOpenChange={setCreating} />
      {automationsBoard && <NewAutomationDialog open={creatingAutomation} onOpenChange={setCreatingAutomation} />}
    </div>
  );
}

interface Crumb {
  label: React.ReactNode;
  onClick?: () => void;
}

/** 13px medium breadcrumb: muted parents › current. */
function Breadcrumb({ crumbs }: { crumbs: readonly Crumb[] }): React.JSX.Element {
  return (
    <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1 text-label font-medium">
      {crumbs.map((c, i) => {
        const last = i === crumbs.length - 1;
        return (
          <React.Fragment key={i}>
            {last ? (
              <span aria-current="page" className="min-w-0 truncate text-foreground">
                {c.label}
              </span>
            ) : (
              <button
                type="button"
                onClick={c.onClick}
                className="shrink-0 cursor-pointer rounded-[3px] text-muted-foreground-2 outline-none transition-colors duration-100 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
              >
                {c.label}
              </button>
            )}
            {!last && <ChevronRight aria-hidden className="size-(--icon-sm) shrink-0 text-muted-foreground-3" />}
          </React.Fragment>
        );
      })}
    </nav>
  );
}

/* -------------------------------------------------------------------------- */
/* Outcomes board                                                              */
/* -------------------------------------------------------------------------- */

type StarterFilter = "all" | "mine" | "others";

export function OutcomesBoard({ onCreate }: { onCreate: () => void }): React.JSX.Element {
  const nav = useNavigation();
  const me = useAuthMe();
  const [stage, setStage] = React.useState<OutcomeStage | "all">("all");
  const [starter, setStarter] = React.useState<StarterFilter>("all");
  const [range, setRange] = useOutcomeRange();
  const activeQuery = useOutcomes({ status: "active" });
  const closedQuery = useOutcomes({ status: "closed" });
  const myId = me.data?.userId;
  const open = (code: string) => nav.push(`/captains/outcomes/${encodeURIComponent(code)}`);

  const all = React.useMemo(() => {
    const byId = new Map<string, Outcome>();
    for (const o of activeQuery.data ?? []) {
      if (o.status !== "dismissed" && o.status !== "proposed") byId.set(o.id, o);
    }
    for (const o of closedQuery.data ?? []) {
      if (o.status !== "dismissed" && o.status !== "proposed" && !byId.has(o.id)) byId.set(o.id, o);
    }
    return sortOutcomes([...byId.values()]);
  }, [activeQuery.data, closedQuery.data]);
  const isLoading = activeQuery.isLoading && closedQuery.isLoading;
  const counts = React.useMemo(() => {
    const c: Record<string, number> = { all: all.length };
    for (const o of all) {
      const s = outcomeStage(o.status);
      if (s) c[s] = (c[s] ?? 0) + 1;
    }
    return c;
  }, [all]);
  const shown = all.filter((o) => {
    if (stage !== "all" && outcomeStage(o.status) !== stage) return false;
    if (starter === "mine") return Boolean(myId) && o.createdById === myId;
    if (starter === "others") return !myId || o.createdById !== myId;
    return true;
  });
  const mine = myId ? shown.filter((o) => o.createdById === myId) : [];
  const others = myId ? shown.filter((o) => o.createdById !== myId) : shown;
  const grouped = starter === "all" && mine.length > 0 && others.length > 0;

  return (
    <div data-slot="outcomes-board" className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
        <ViewTabs
          label="Status"
          items={OUTCOME_STAGES.map((s) => ({ id: s.id, label: s.label, count: counts[s.id] ?? 0 }))}
          value={stage}
          onValueChange={setStage}
          className="max-w-full min-w-0 flex-1 py-0"
        />
        <div className="flex items-center gap-1.5">
          <Segmented
            label="Started by"
            value={starter}
            onChange={setStarter}
            choices={[
              { id: "all", label: "Everyone" },
              { id: "mine", label: "Mine" },
              { id: "others", label: "Others" },
            ]}
          />
          <Segmented
            label="Date range"
            slot="outcomes-range"
            value={range === "tracking" ? "30d" : range}
            onChange={(r) => setRange(r as OutcomeRange)}
            choices={[
              { id: "7d", label: "7D" },
              { id: "30d", label: "30D" },
              { id: "90d", label: "90D" },
              { id: "all", label: "All" },
            ]}
          />
        </div>
      </div>

      {isLoading ? (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          {Array.from({ length: 4 }, (_, i) => (
            <OutcomeCardSkeleton key={i} />
          ))}
        </div>
      ) : all.length === 0 ? (
        <OutcomesEmpty onCreate={onCreate} />
      ) : shown.length === 0 ? (
        <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 py-5 text-center text-label text-muted-foreground-2">
          Nothing here
        </div>
      ) : grouped ? (
        <>
          <BoardGroup label="Started by you" list={mine} range={range} onOpen={open} />
          <BoardGroup label="Started by others" list={others} range={range} onOpen={open} />
        </>
      ) : (
        <BoardGroup list={shown} range={range} onOpen={open} />
      )}
    </div>
  );
}

function BoardGroup({
  label,
  list,
  range,
  onOpen,
}: {
  label?: string;
  list: readonly Outcome[];
  range: OutcomeRange;
  onOpen: (code: string) => void;
}): React.JSX.Element {
  return (
    <section className="flex flex-col gap-2">
      {label && <h3 className="px-0.5 text-label font-medium text-muted-foreground-2">{label}</h3>}
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        {list.map((o) => (
          <OutcomeCard key={o.id} outcome={o} range={range} onOpen={(x) => onOpen(x.code || x.id)} />
        ))}
      </div>
    </section>
  );
}

/** A compact hairline segmented control (28px, 4px radius, the selected cell on secondary). */
function Segmented<T extends string>({
  label,
  value,
  onChange,
  choices,
  slot,
}: {
  label: string;
  value: T;
  onChange: (v: T) => void;
  choices: readonly { id: T; label: string }[];
  slot?: string;
}): React.JSX.Element {
  return (
    <div
      role="radiogroup"
      aria-label={label}
      data-slot={slot}
      className="inline-flex h-(--h-control-sm) shrink-0 items-center rounded-[4px] border-[0.5px] border-border-2 bg-button p-0.5"
    >
      {choices.map((c) => (
        <Pressable
          key={c.id}
          type="button"
          role="radio"
          aria-checked={value === c.id}
          onClick={() => onChange(c.id)}
          className={cn(
            "inline-flex h-full cursor-pointer items-center rounded-[3px] px-1.5 text-micro font-medium tabular-nums outline-none transition-colors duration-100 focus-visible:ring-2 focus-visible:ring-ring/25",
            value === c.id ? "bg-secondary text-foreground" : "text-muted-foreground-2 hover:text-foreground",
          )}
        >
          {c.label}
        </Pressable>
      ))}
    </div>
  );
}

function OutcomesEmpty({ onCreate }: { onCreate: () => void }): React.JSX.Element {
  return (
    <div
      data-slot="outcomes-empty"
      className="flex flex-col items-center gap-3 rounded-[var(--radius-panel)] border-[0.5px] border-dashed border-border-3 bg-popover px-8 py-12 text-center"
    >
      <span className="grid size-9 place-items-center rounded-[var(--radius-card)] border-[0.5px] border-border-2 text-muted-foreground-2">
        <Target className="size-4" />
      </span>
      <div className="flex max-w-sm flex-col gap-1">
        <span className="text-label font-medium text-foreground">No outcomes yet</span>
        <span className="text-caption text-muted-foreground-2">
          Give a captain a number to move, like CI time or open bugs. It measures, plans and asks for a budget before it
          spends anything.
        </span>
      </div>
      <Button size="sm" variant="outline" onClick={onCreate}>
        <Plus />
        New outcome
      </Button>
    </div>
  );
}

function OutcomeDetailRoute({
  refId,
  detail,
  actions,
}: {
  refId: string;
  detail: ReturnType<typeof useOutcome>;
  actions: ReturnType<typeof useOutcomeActionHandler>;
}): React.JSX.Element {
  const nav = useNavigation();
  const [range, setRange] = useOutcomeRange();
  if (!detail.data) {
    if (detail.error) {
      return (
        <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 py-5 text-center text-label text-muted-foreground-2">
          Outcome {refId} not found
        </div>
      );
    }
    return (
      <div className="mx-auto w-full max-w-3xl pt-4">
        <OutcomeDetailSkeleton />
      </div>
    );
  }
  const captainId = detail.data.outcome.captainId;
  return (
    <div className="mx-auto w-full max-w-3xl pt-4">
      <OutcomeDetailView
        outcome={detail.data.outcome}
        readings={detail.data.readings}
        events={detail.data.events}
        onAction={actions.onAction}
        onUnlink={actions.onUnlink}
        pendingAction={actions.pending}
        showCaptain
        range={range}
        onRangeChange={setRange}
        onNavigateThread={(id) => nav.push(`/threads/${id}`)}
        onViewThreads={() => nav.push(captainRoutePath(captainId))}
        onOpenCaptain={() => nav.push(captainRoutePath(captainId))}
      />
      {actions.dialogs}
    </div>
  );
}