import * as React from "react";
import { ArrowRightLeft, ArrowUpRight, CornerDownRight, GitPullRequest, Minus, Plus, Split, X } from "lucide-react";
import { useDecideFlowProposal, useSendTurn, type Flow, type FlowProposal, type FlowStep } from "@ton618/core";
import { DotGridLoader, DurationRoll, cn, toast } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { useNow } from "../machines/use-live-ui";
import { isStepLive, stepColumn, stepElapsedMs, topoSteps, type StepColumn } from "./flow-model";
import { CollapsibleGroup, IssueStatusIcon } from "./issue-primitives";

const MONO = "font-mono text-[11px] leading-4 tabular-nums";

/* -------------------------------------------------------------------------- */
/* Reply box: answer the crew (steer while it runs) or tell the captain       */
/* -------------------------------------------------------------------------- */

export function StepReply({
  flow,
  step,
  captainId,
  autoFocus,
  onSent,
}: {
  flow: Flow;
  step: FlowStep;
  captainId: string;
  autoFocus?: boolean;
  onSent?: () => void;
}): React.JSX.Element {
  const sendTurn = useSendTurn();
  const [text, setText] = React.useState("");
  const toCrew = step.thread && !step.thread.archived ? step.thread : null;
  const send = () => {
    const body = text.trim();
    if (!body) return;
    sendTurn.mutate(
      { threadId: toCrew?.id ?? captainId, input: { message: toCrew ? body : `About ${flow.code} · ${step.key} (${step.title}): ${body}` } },
      {
        onSuccess: () => {
          setText("");
          toast.success(toCrew ? `Sent to ${toCrew.code ?? "crew"}` : "Sent to the captain");
          onSent?.();
        },
        onError: (err) => toast.error(err.message || "Send failed"),
      },
    );
  };
  return (
    <div className="flex items-end gap-2 rounded-lg border-[0.5px] border-border-2 bg-card px-2.5 py-1.5">
      <CornerDownRight className="mb-1 size-3 shrink-0 text-muted-foreground-3" />
      <textarea
        rows={1}
        autoFocus={autoFocus}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            send();
          }
        }}
        placeholder={
          toCrew
            ? step.status === "needs_you"
              ? `Answer ${toCrew.code ?? "the crew"}…`
              : `Message ${toCrew.code ?? "crew"} without interrupting…`
            : "Tell the captain about this step…"
        }
        className="min-h-6 min-w-0 flex-1 resize-none bg-transparent py-0.5 text-caption text-foreground outline-none placeholder:text-muted-foreground-3"
      />
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Waiting on you                                                             */
/* -------------------------------------------------------------------------- */

function waitingAction(step: FlowStep): string {
  if (step.thread?.status === "error") return "Retry";
  if (step.thread?.status?.startsWith("awaiting")) return "Answer";
  return "Reply";
}

function WaitingRow({
  flow,
  step,
  captainId,
  open,
  onToggle,
  onOpenThread,
}: {
  flow: Flow;
  step: FlowStep;
  captainId: string;
  open: boolean;
  onToggle: () => void;
  onOpenThread?: (id: string) => void;
}) {
  const sendTurn = useSendTurn();
  const action = waitingAction(step);
  const retry = () =>
    sendTurn.mutate(
      { threadId: step.thread!.id, input: { message: "Please retry the last step." } },
      {
        onSuccess: () => toast.success(`Asked ${step.thread?.code ?? "crew"} to retry`),
        onError: (err) => toast.error(err.message || "Send failed"),
      },
    );
  return (
    <div data-waiting-step={step.key} className={cn("rounded-lg transition-colors", open && "bg-secondary/40")}>
      <div className="group/wait flex items-start gap-2.5 px-2 py-1.5">
        <span className="mt-[2px]">
          <IssueStatusIcon status="needs_you" size={14} />
        </span>
        <button type="button" onClick={onToggle} className="flex min-w-0 flex-1 flex-col gap-0.5 text-left outline-none">
          <span className="truncate text-label text-foreground">{step.title}</span>
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            {step.thread?.code && <span className={MONO}>{step.thread.code}</span>}
            {step.thread?.code && step.note && <span className="text-muted-foreground-3">·</span>}
            {step.note && <span className="truncate">{step.note}</span>}
          </span>
        </button>
        <button
          type="button"
          onClick={action === "Retry" && step.thread ? retry : onToggle}
          className="mt-px h-6 shrink-0 rounded-md border-[0.5px] border-border-2 bg-card px-2 text-caption text-foreground/90 transition-colors hover:bg-secondary hover:text-foreground"
        >
          {action}
        </button>
      </div>
      <CollapsibleGroup open={open}>
        <div className="flex flex-col gap-1.5 px-2 pb-2 pl-[30px]">
          <StepReply flow={flow} step={step} captainId={captainId} autoFocus={open} />
          {step.thread && onOpenThread && (
            <button
              type="button"
              onClick={() => onOpenThread(step.thread!.id)}
              className="inline-flex w-fit items-center gap-1 text-micro text-muted-foreground-2 hover:text-foreground"
            >
              Open {step.thread.code ?? "the thread"} <ArrowUpRight className="size-3" />
            </button>
          )}
        </div>
      </CollapsibleGroup>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Plan changes (crew propose, the captain applies)                           */
/* -------------------------------------------------------------------------- */

const KIND_ICON: Record<string, React.ComponentType<{ className?: string }>> = {
  split_step: Split,
  add_step: Plus,
  reorder: ArrowRightLeft,
  drop_step: Minus,
};

function ProposalRow({ flow, p }: { flow: Flow; p: FlowProposal }) {
  const decide = useDecideFlowProposal();
  const Icon = KIND_ICON[p.kind] ?? Plus;
  const act = (accept: boolean) =>
    decide.mutate({ id: flow.id, proposalId: p.id, accept }, { onError: (err) => toast.error(err.message || "Could not update the proposal") });
  return (
    <div className="flex items-start gap-2.5 rounded-lg border-[0.5px] border-dashed border-border-2 px-2.5 py-2">
      <span className="mt-[1px] inline-flex size-5 shrink-0 items-center justify-center rounded-md bg-secondary/70 text-muted-foreground-1">
        <Icon className="size-3" />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="text-label text-foreground">{p.summary}</span>
        <span className="line-clamp-2 text-caption text-muted-foreground-2">
          <span className={MONO}>{p.fromThreadCode || p.fromName || p.fromKind}</span> · {formatRelativeTime(p.createdAt)}
          {p.detail ? ` — ${p.detail}` : ""}
        </span>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <button
          type="button"
          disabled={decide.isPending}
          onClick={() => act(false)}
          className="h-6 rounded-md px-2 text-caption text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
        >
          Decline
        </button>
        <button
          type="button"
          disabled={decide.isPending}
          onClick={() => act(true)}
          className="h-6 rounded-md border-[0.5px] border-border-2 bg-card px-2 text-caption font-medium text-foreground transition-colors hover:bg-secondary"
        >
          Accept
        </button>
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Status board (this request only)                                           */
/* -------------------------------------------------------------------------- */

const BOARD: { col: Exclude<StepColumn, "needs_you">; label: string; glyph: FlowStep["status"] }[] = [
  { col: "up_next", label: "Up next", glyph: "todo" },
  { col: "working", label: "Working", glyph: "in_progress" },
  { col: "in_review", label: "In review", glyph: "in_review" },
  { col: "done", label: "Done", glyph: "done" },
];

function BoardCard({ step, now, selected, onSelect }: { step: FlowStep; now: number; selected: boolean; onSelect: () => void }) {
  const live = isStepLive(step);
  const ms = live ? stepElapsedMs(step, now) : 0;
  const codes = [step.issue?.code, step.thread?.code].filter(Boolean);
  const pr = step.prs?.[0];
  return (
    <button
      type="button"
      data-board-step={step.key}
      onClick={onSelect}
      className={cn(
        "ton-row-enter flex h-full w-full flex-col gap-1 rounded-lg border-[0.5px] bg-card px-2.5 py-2 text-left outline-none transition-[border-color,box-shadow] duration-150 hover:border-border-3 focus-visible:ring-2 focus-visible:ring-ring/25",
        selected ? "border-foreground/35" : "border-border-1",
        step.waiting && "bg-card/60",
      )}
    >
      <span className={cn("line-clamp-2 text-caption", step.waiting ? "text-muted-foreground-1" : "text-foreground")}>{step.title}</span>
      {step.note && !step.waiting && <span className="line-clamp-1 text-micro text-muted-foreground-2">{step.note}</span>}
      {(codes.length > 0 || pr || live) && (
        <span className={cn(MONO, "flex min-w-0 items-center gap-1.5 text-[10.5px] text-muted-foreground-3")}>
          {codes.join(" · ")}
          {pr?.number && (
            <span className="inline-flex items-center gap-0.5">
              <GitPullRequest className="size-2.5" />#{pr.number}
            </span>
          )}
          {live && ms > 0 && (
            <span className="ml-auto inline-flex items-center gap-1 text-muted-foreground-2">
              <DotGridLoader size={7} label="Running" className="text-foreground/50" />
              <DurationRoll ms={ms} className="text-[10.5px]" />
            </span>
          )}
        </span>
      )}
    </button>
  );
}

const DONE_SHOWN = 3;

function StatusBoard({
  flow,
  selected,
  onSelect,
  stacked,
  pairs = false,
}: {
  flow: Flow;
  selected?: string;
  onSelect: (key: string) => void;
  stacked: boolean;
  /** Stacked groups lay their cards out two to a row (a docked panel that is not too narrow). */
  pairs?: boolean;
}) {
  const ordered = React.useMemo(() => topoSteps(flow.steps), [flow.steps]);
  const now = useNow(1000, ordered.some(isStepLive));
  const [openCols, setOpenCols] = React.useState<Set<string>>(() => new Set(["working", "up_next", "in_review"]));
  const [allDone, setAllDone] = React.useState(false);
  const cols = BOARD.map((b) => ({ ...b, steps: ordered.filter((s) => stepColumn(s) === b.col) }));
  const body = (c: (typeof cols)[number]) => {
    if (c.steps.length === 0) return <span className="px-1 py-2 text-micro text-muted-foreground-3">—</span>;
    if (c.col === "done" && c.steps.length > DONE_SHOWN && !allDone) {
      return (
        <div className="flex flex-col gap-1 px-1 py-1">
          {c.steps.map((s) => (
            <button
              key={s.key}
              type="button"
              onClick={() => onSelect(s.key)}
              className="flex min-w-0 items-center gap-1.5 text-left text-micro text-muted-foreground-2 hover:text-foreground"
            >
              <IssueStatusIcon status={s.status} size={10} />
              <span className={cn("truncate", s.status === "cancelled" && "line-through decoration-muted-foreground-3")}>{s.title}</span>
            </button>
          ))}
          <button type="button" onClick={() => setAllDone(true)} className="w-fit text-micro text-muted-foreground-3 hover:text-foreground">
            Show as cards
          </button>
        </div>
      );
    }
    return (
      <div className={cn(stacked && pairs ? "grid grid-cols-2 gap-1.5" : "flex flex-col gap-1.5")}>
        {c.steps.map((s) => (
          <BoardCard key={s.key} step={s} now={now} selected={selected === s.key} onSelect={() => onSelect(s.key)} />
        ))}
      </div>
    );
  };
  if (stacked) {
    return (
      <div data-slot="flow-board" className="flex flex-col gap-0.5">
        {cols.filter((c) => c.steps.length > 0).map((c) => {
          const open = openCols.has(c.col) && c.steps.length > 0;
          return (
            <div key={c.col} className="flex flex-col">
              <button
                type="button"
                disabled={c.steps.length === 0}
                onClick={() =>
                  setOpenCols((prev) => {
                    const next = new Set(prev);
                    if (next.has(c.col)) next.delete(c.col);
                    else next.add(c.col);
                    return next;
                  })
                }
                aria-expanded={open}
                className="flex h-7 items-center gap-2 rounded-md px-2 text-caption font-medium text-foreground/85 transition-colors hover:bg-secondary/40 disabled:text-muted-foreground-3 disabled:hover:bg-transparent"
              >
                <IssueStatusIcon status={c.glyph} size={12} className={c.steps.length === 0 ? "opacity-45" : undefined} />
                {c.label}
                <span className="text-muted-foreground-3 tabular-nums">{c.steps.length}</span>
              </button>
              <CollapsibleGroup open={open}>
                <div className="pt-0.5 pb-2">{body(c)}</div>
              </CollapsibleGroup>
            </div>
          );
        })}
      </div>
    );
  }
  return (
    <div data-slot="flow-board" className="grid grid-cols-4 gap-2">
      {cols.map((c) => (
        <div key={c.col} className="flex min-w-0 flex-col gap-1.5 rounded-xl bg-secondary/35 p-1.5">
          <span className="flex h-6 items-center gap-1.5 px-1 text-caption text-foreground/85">
            <IssueStatusIcon status={c.glyph} size={12} className={c.steps.length === 0 ? "opacity-45" : undefined} />
            {c.label}
            <span className="text-muted-foreground-3 tabular-nums">{c.steps.length}</span>
          </span>
          {body(c)}
        </div>
      ))}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* All sections under the canvas                                              */
/* -------------------------------------------------------------------------- */

/**
 * Under the canvas, for the selected request only: what waits on the owner, the plan changes
 * crew proposed, and every step on a quiet status board.
 */
export function FlowSections({
  flow,
  captainId,
  captainName,
  selected,
  onSelect,
  onOpenThread,
  width,
  full = false,
}: {
  flow: Flow;
  captainId: string;
  captainName?: string;
  selected?: string;
  onSelect: (key: string | undefined) => void;
  onOpenThread?: (id: string) => void;
  width: number;
  /** Fullscreen: "Waiting on you" and plan changes always sit side by side. */
  full?: boolean;
}): React.JSX.Element {
  const ordered = React.useMemo(() => topoSteps(flow.steps), [flow.steps]);
  const waiting = ordered.filter((s) => s.status === "needs_you");
  const proposals = flow.proposals ?? [];
  const twoCol = width >= 640 && (full || (waiting.length > 0 && proposals.length > 0));
  const picked = flow.steps.find((s) => s.key === selected);
  return (
    <div className="flex flex-col gap-6">
      {(waiting.length > 0 || proposals.length > 0) && (
        <div className={cn("grid gap-6", twoCol ? "grid-cols-2" : "grid-cols-1")}>
          {waiting.length > 0 && (
            <section data-slot="flow-waiting" className="flex min-w-0 flex-col gap-1">
              <h3 className="flex items-center gap-2 px-2 text-caption font-medium text-foreground">
                Waiting on you
                <span className="font-normal text-destructive tabular-nums">{waiting.length}</span>
              </h3>
              <div className="flex flex-col">
                {waiting.map((s) => (
                  <WaitingRow
                    key={s.key}
                    flow={flow}
                    step={s}
                    captainId={captainId}
                    open={selected === s.key}
                    onToggle={() => onSelect(selected === s.key ? undefined : s.key)}
                    onOpenThread={onOpenThread}
                  />
                ))}
              </div>
            </section>
          )}
          {proposals.length > 0 && (
            <section data-slot="flow-proposals" className="flex min-w-0 flex-col gap-1.5">
              <h3 className="flex items-center gap-2 px-0.5 text-caption font-medium text-foreground">
                Plan changes
                <span className="font-normal text-muted-foreground-2 tabular-nums">{proposals.length}</span>
                <span className="ml-auto font-normal text-muted-foreground-3">{captainName ?? "The captain"} applies</span>
              </h3>
              {proposals.map((p) => (
                <ProposalRow key={p.id} flow={flow} p={p} />
              ))}
            </section>
          )}
        </div>
      )}
      <StatusBoard flow={flow} selected={selected} onSelect={(k) => onSelect(selected === k ? undefined : k)} stacked={width < 640} pairs={width >= 400} />
      {picked && picked.status !== "needs_you" && (
        <section data-slot="flow-step-reply" className="ton-row-enter flex flex-col gap-2 rounded-xl bg-secondary/35 px-3 py-2.5">
          <div className="flex items-center gap-2">
            <IssueStatusIcon status={picked.status} size={13} />
            <span className="min-w-0 flex-1 truncate text-caption font-medium text-foreground">{picked.title}</span>
            {picked.thread && onOpenThread && (
              <button
                type="button"
                onClick={() => onOpenThread(picked.thread!.id)}
                className="inline-flex shrink-0 items-center gap-1 text-micro text-muted-foreground-2 hover:text-foreground"
              >
                {picked.thread.code} <ArrowUpRight className="size-3" />
              </button>
            )}
            <button
              type="button"
              onClick={() => onSelect(undefined)}
              aria-label="Close"
              className="inline-flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground-3 hover:text-foreground"
            >
              <X className="size-3" />
            </button>
          </div>
          <StepReply key={picked.key} flow={flow} step={picked} captainId={captainId} />
        </section>
      )}
    </div>
  );
}
