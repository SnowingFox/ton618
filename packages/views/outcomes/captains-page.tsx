import * as React from "react";
import { ChevronRight, Plus, Target } from "lucide-react";
import {
  isOpenOutcome,
  useAuthMe,
  useFleetSummary,
  useOutcome,
  useOutcomes,
  type CaptainCard,
  type FleetThreadStatus,
  type Outcome,
} from "@ton618/core";
import { Pressable, Button, DotGridLoader, Skeleton, TextShimmer, ViewTabs, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { AppLink, captainRoutePath, useNavigation } from "../navigation";
import { HeaderIconButton, TopBar } from "../shell/topbar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { openNewCaptainDialog } from "../captains/captain-dialog-store";
import { FleetStatusGlyph, plainPreview } from "../captains/fleet-shared";
import { OutcomeCard, OutcomeCardSkeleton } from "./outcome-card";
import { OutcomeDetailSkeleton, OutcomeDetailView, OutcomeHeaderActions } from "./outcome-detail";
import { useOutcomeActionHandler } from "./outcome-actions";
import { NewOutcomeDialog } from "./new-outcome-dialog";
import { NewAutomationDialog } from "../automations/new-automation-dialog";
import { useOutcomeRange } from "./use-outcome-range";
import {
  OUTCOME_STAGES,
  formatMetricValue,
  outcomeStage,
  sortOutcomes,
  type OutcomeRange,
  type OutcomeStage,
} from "./outcome-model";

export type CaptainsTab = "captains" | "outcomes" | "automations";

const TABS: readonly { id: CaptainsTab; label: string; to: string }[] = [
  { id: "captains", label: "Captains", to: "/captains" },
  { id: "outcomes", label: "Outcomes", to: "/captains/outcomes" },
  { id: "automations", label: "Automations", to: "/captains/automations" },
];

/**
 * `/captains`: every captain at a glance (canvas cards), their outcomes as a board, and the
 * automations that wake them. The Automations tab mounts TON-168's board when it is there.
 * Top bar: a breadcrumb on the left, small flat actions on the right.
 */
export function CaptainsPage({
  tab,
  outcomeRef,
  automationsBoard,
}: {
  tab: CaptainsTab;
  /** `/captains/outcomes/:ref`: the detail view. */
  outcomeRef?: string;
  /** TON-168's automations list, mounted in the third tab. */
  automationsBoard?: React.ReactNode;
}): React.JSX.Element {
  const nav = useNavigation();
  const [creating, setCreating] = React.useState(false);
  const [creatingAutomation, setCreatingAutomation] = React.useState(false);
  const detail = useOutcome(outcomeRef ?? null);
  const actions = useOutcomeActionHandler(detail.data?.outcome);

  const crumbs: Crumb[] = outcomeRef
    ? [
        { label: "Captains", onClick: () => nav.push("/captains") },
        { label: "Outcomes", onClick: () => nav.push("/captains/outcomes") },
        { label: detail.data?.outcome.title ?? outcomeRef },
      ]
    : [{ label: "Captains" }];

  return (
    <div data-slot="captains-page" className="flex h-full min-h-0 flex-col">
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
            <HeaderIconButton label="New captain" onClick={openNewCaptainDialog}>
              <Plus />
            </HeaderIconButton>
          ) : automationsBoard ? (
            <HeaderIconButton label="New automation" onClick={() => setCreatingAutomation(true)} data-slot="new-automation">
              <Plus />
            </HeaderIconButton>
          ) : null
        }
      />
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-4 sm:px-6 sm:py-5">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-4">
          {!outcomeRef && (
            <ViewTabs
              label="Captains"
              items={TABS.map((t) => ({ id: t.id, label: t.label }))}
              value={tab}
              onValueChange={(t) => nav.push(TABS.find((x) => x.id === t)!.to)}
              className="py-0"
            />
          )}
          {tab === "captains" && <CaptainsCanvas />}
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

/* -------------------------------------------------------------------------- */
/* Captains canvas                                                             */
/* -------------------------------------------------------------------------- */

const CANVAS_CREW = 5;

export function CaptainsCanvas(): React.JSX.Element {
  const fleet = useFleetSummary();
  const outcomes = useOutcomes({ status: "open" });
  const captains = fleet.data?.captains ?? [];

  const crewByCaptain = React.useMemo(() => {
    const map = new Map<string, FleetThreadStatus[]>();
    for (const t of fleet.data?.threads ?? []) {
      if (!t.captainId) continue;
      const list = map.get(t.captainId) ?? [];
      list.push(t);
      map.set(t.captainId, list);
    }
    for (const list of map.values()) {
      list.sort((a, b) => {
        const rank = (t: FleetThreadStatus) => (t.needsAttention ? 0 : t.status === "running" ? 1 : 2);
        const r = rank(a) - rank(b);
        return r !== 0 ? r : Date.parse(b.lastActivityAt) - Date.parse(a.lastActivityAt);
      });
    }
    return map;
  }, [fleet.data]);

  const outcomesByCaptain = React.useMemo(() => {
    const map = new Map<string, Outcome[]>();
    for (const o of sortOutcomes(outcomes.data ?? [])) {
      if (!isOpenOutcome(o.status) || o.status === "proposed") continue;
      const list = map.get(o.captainId) ?? [];
      list.push(o);
      map.set(o.captainId, list);
    }
    return map;
  }, [outcomes.data]);

  if (fleet.isLoading) {
    return (
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        {Array.from({ length: 4 }, (_, i) => (
          <Skeleton key={i} className="h-[196px] rounded-[var(--radius-card)]" />
        ))}
      </div>
    );
  }
  if (captains.length === 0) {
    return (
      <Pressable
        type="button"
        onClick={openNewCaptainDialog}
        className="flex cursor-pointer flex-col items-center gap-2 rounded-[var(--radius-panel)] border-[0.5px] border-dashed border-border-3 bg-popover px-8 py-12 text-center transition-colors hover:bg-card-hover"
      >
        <span className="text-label font-medium text-foreground">Create a captain</span>
        <span className="text-caption text-muted-foreground-2">It keeps its own memory and hands work to crew.</span>
      </Pressable>
    );
  }
  return (
    <div data-slot="captains-canvas" className="grid grid-cols-1 gap-3 md:grid-cols-2">
      {captains.map((c) => (
        <CaptainCanvasCard
          key={c.id}
          captain={c}
          crew={crewByCaptain.get(c.id) ?? []}
          outcomes={outcomesByCaptain.get(c.id) ?? []}
        />
      ))}
    </div>
  );
}

function CaptainCanvasCard({
  captain,
  crew,
  outcomes,
}: {
  captain: CaptainCard;
  crew: readonly FleetThreadStatus[];
  outcomes: readonly Outcome[];
}): React.JSX.Element {
  const working = captain.status === "running";
  const shown = crew.slice(0, CANVAS_CREW);
  const more = crew.length - shown.length;
  return (
    <div
      data-slot="captain-canvas-card"
      className="flex min-w-0 flex-col rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card"
    >
      <AppLink
        to={captainRoutePath(captain)}
        className="flex min-w-0 items-start gap-3 rounded-t-[var(--radius-card)] px-4 pt-3.5 pb-3 transition-colors hover:bg-card-hover"
      >
        <span className="relative shrink-0">
          <CaptainAvatar avatar={captain.captainAvatar} name={captain.title} seed={captain.id} size={32} />
          {captain.needsYou && (
            <span className="absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-foreground ring-2 ring-card" />
          )}
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="min-w-0 truncate text-label font-medium text-foreground">{captain.title || "Captain"}</span>
            {working && <DotGridLoader size={9} label="Working" className="text-foreground/70" />}
            <span className="ml-auto shrink-0 text-micro text-muted-foreground-3 tabular-nums">
              {formatRelativeTime(captain.lastActivityAt)}
            </span>
          </span>
          <span className="line-clamp-1 text-caption text-muted-foreground-1">
            {plainPreview(captain.preview) || captain.captainDescription || "Nothing yet"}
          </span>
        </span>
      </AppLink>

      {outcomes.length > 0 && (
        <div className="mx-3 mb-2 flex flex-col gap-1">
          {outcomes.map((outcome) => (
            <AppLink
              key={outcome.id}
              to={`/captains/outcomes/${encodeURIComponent(outcome.code || outcome.id)}`}
              data-slot="captain-canvas-outcome"
              className="flex min-w-0 items-center gap-2 rounded-md bg-secondary/55 px-2.5 py-1.5 text-caption transition-colors hover:bg-secondary"
            >
              <Target className="size-3.5 shrink-0 text-muted-foreground-2" />
              <span className="min-w-0 truncate text-muted-foreground-1">{outcome.metric}</span>
              <span className="ml-auto shrink-0 font-medium text-foreground tabular-nums">
                {formatMetricValue(outcome.current, outcome.unit)}
              </span>
              {outcome.target != null && (
                <span className="shrink-0 text-muted-foreground-3 tabular-nums">
                  → {formatMetricValue(outcome.target, outcome.unit)}
                </span>
              )}
            </AppLink>
          ))}
        </div>
      )}

      <div className="flex flex-col border-t-[0.5px] border-border-1 py-1">
        {shown.length === 0 ? (
          <span className="px-4 py-2 text-caption text-muted-foreground-3">No crew yet</span>
        ) : (
          shown.map((t) => (
            <AppLink
              key={t.threadId}
              to={`/threads/${t.threadId}`}
              className="flex min-w-0 items-center gap-2 px-4 py-1.5 transition-colors hover:bg-card-hover"
            >
              <FleetStatusGlyph status={t.status} size={10} />
              {t.code && <span className="shrink-0 font-mono text-micro text-muted-foreground-3">{t.code}</span>}
              {t.status === "running" ? (
                <TextShimmer tone="primary" className="min-w-0 truncate text-caption">
                  {t.title || "Untitled thread"}
                </TextShimmer>
              ) : (
                <span className="min-w-0 truncate text-caption text-foreground/90">{t.title || "Untitled thread"}</span>
              )}
              <span
                className={cn(
                  "ml-auto shrink-0 text-micro tabular-nums",
                  t.needsAttention ? "font-medium text-foreground" : "text-muted-foreground-3",
                )}
              >
                {t.needsAttention ? "Needs you" : t.status === "running" ? "Working" : formatRelativeTime(t.lastActivityAt)}
              </span>
            </AppLink>
          ))
        )}
        {more > 0 && (
          <AppLink
            to={captainRoutePath(captain)}
            className="px-4 py-1.5 text-caption text-muted-foreground-2 hover:text-foreground"
          >
            {more} more
          </AppLink>
        )}
      </div>
    </div>
  );
}

