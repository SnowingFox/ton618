import * as React from "react";
import { ArrowUpRight, GitPullRequest, MessageSquare } from "lucide-react";
import { useBotPRs, type Flow, type FlowStep, type PullRequestInfo } from "@ton618/core";
import { DotGridLoader, DurationRoll, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { useNow } from "../machines/use-live-ui";
import { prChecksMeta, prStateMeta } from "../git/pr-badge";
import {
  FLOW_STATUS_LABEL,
  flowDoneLabel,
  flowElapsedMs,
  flowPRs,
  isStepFinished,
  isStepLive,
  stepElapsedMs,
  stepSuccessors,
  type FlowPRRef,
} from "./flow-model";
import { IssueStatusIcon } from "./issue-primitives";

const MONO = "font-mono text-[11px] leading-4 tabular-nums";

/** Live PR data for a captain's PRs, keyed `owner/repo#n` (lower case). */
export function useCaptainPRIndex(captainId: string): Map<string, PullRequestInfo> {
  const q = useBotPRs(captainId);
  return React.useMemo(() => {
    const m = new Map<string, PullRequestInfo>();
    for (const pr of q.data?.pullRequests ?? []) {
      if (pr.fullRepo && pr.number) m.set(`${pr.fullRepo.toLowerCase()}#${pr.number}`, pr);
      if (pr.url) m.set(pr.url, pr);
    }
    return m;
  }, [q.data]);
}

function livePR(ref: FlowPRRef, index: Map<string, PullRequestInfo>): PullRequestInfo | undefined {
  return index.get(ref.url) ?? (ref.fullRepo && ref.number ? index.get(`${ref.fullRepo.toLowerCase()}#${ref.number}`) : undefined);
}

/** One PR: state glyph, number, title, checks; links out. */
function PRLine({ refPR, pr }: { refPR: FlowPRRef; pr?: PullRequestInfo }) {
  const state = prStateMeta(pr?.state ?? "open");
  const checks = prChecksMeta(pr?.checksState);
  const Icon = pr ? state.Icon : GitPullRequest;
  return (
    <a
      href={refPR.url}
      target="_blank"
      rel="noreferrer"
      className="group/pr flex min-w-0 items-center gap-1.5 text-caption text-foreground/85 hover:text-foreground"
    >
      <Icon className={cn("size-3 shrink-0", pr ? state.iconClass : "text-muted-foreground-2")} />
      <span className={cn(MONO, "text-muted-foreground-2")}>#{refPR.number ?? "?"}</span>
      <span className="min-w-0 flex-1 truncate">{pr?.title ?? refPR.fullRepo ?? "Pull request"}</span>
      {pr && <span className={cn("shrink-0 text-micro", state.iconClass)}>{state.label}</span>}
      {checks && (
        <span className="inline-flex shrink-0 items-center gap-1 text-micro" title={checks.label}>
          <span className={cn("size-1.5 rounded-full", checks.dotClass)} />
          <span className={checks.textClass}>{checks.shortLabel}</span>
        </span>
      )}
      {pr && (pr.additions || pr.deletions) ? (
        <span className={cn(MONO, "shrink-0 text-muted-foreground-3")}>
          <span className="text-success">+{pr.additions ?? 0}</span> <span className="text-destructive">−{pr.deletions ?? 0}</span>
        </span>
      ) : null}
    </a>
  );
}

/* -------------------------------------------------------------------------- */
/* Request hover                                                              */
/* -------------------------------------------------------------------------- */

/** The whole request at a glance: ask, progress by status, PRs, plan changes, last activity. */
export function FlowHoverBody({
  flow,
  captainId,
  onOpenThread,
}: {
  flow: Flow;
  captainId: string;
  onOpenThread?: (id: string) => void;
}): React.JSX.Element {
  const prIndex = useCaptainPRIndex(captainId);
  const now = useNow(1000, flow.state === "active");
  const p = flow.progress;
  const prs = flowPRs(flow);
  const finished = p.done + (p.cancelled ?? 0);
  const proposals = flow.proposals?.length ?? 0;
  const live = flow.steps.filter(isStepLive).length;
  const parts: { status: FlowStep["status"]; n: number; label: string }[] = [
    { status: "needs_you", n: p.needsYou, label: "need you" },
    { status: "in_progress", n: p.inProgress, label: "in progress" },
    { status: "in_review", n: p.inReview ?? 0, label: "in review" },
    { status: "todo", n: p.todo, label: "to do" },
  ];
  return (
    <div className="flex flex-col gap-2.5 px-3.5 py-3">
      <div className="flex items-start justify-between gap-3">
        <span className="min-w-0 text-label font-medium text-foreground">{flow.title}</span>
        <span className={cn(MONO, "mt-px shrink-0 text-muted-foreground-3")}>{flow.code}</span>
      </div>
      {flow.request.text && (
        <p className="line-clamp-3 text-caption text-muted-foreground-1">
          “{flow.request.text}”
          <span className="text-muted-foreground-3">
            {" "}— {flow.request.integration && flow.request.threadTitle ? flow.request.threadTitle : "You"}
            {flow.request.at ? `, ${formatRelativeTime(flow.request.at)}` : ""}
          </span>
        </p>
      )}
      <div className="flex flex-col gap-1.5">
        <span className="flex h-1 overflow-hidden rounded-full bg-foreground/[0.07]" aria-label={`${finished} of ${p.total} steps finished`}>
          {flow.steps.length > 0 &&
            [...flow.steps]
              .sort((a, b) => order(a) - order(b))
              .map((s) => <span key={s.key} className={cn("h-full flex-1 border-r border-popover last:border-r-0", barTone(s))} />)}
        </span>
        <span className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-micro text-muted-foreground-2">
          <span className={cn(MONO, "text-muted-foreground-1")}>{flowDoneLabel(flow)} done</span>
          {parts
            .filter((x) => x.n > 0)
            .map((x) => (
              <span key={x.status} className={cn("inline-flex items-center gap-1 tabular-nums", x.status === "needs_you" && "text-destructive")}>
                <IssueStatusIcon status={x.status} size={10} />
                {x.n} {x.label}
              </span>
            ))}
        </span>
      </div>
      {prs.length > 0 && (
        <div className="flex flex-col gap-1">
          {prs.slice(0, 4).map((r) => (
            <PRLine key={r.url} refPR={r} pr={livePR(r, prIndex)} />
          ))}
          {prs.length > 4 && <span className="text-micro text-muted-foreground-3">+{prs.length - 4} more</span>}
        </div>
      )}
      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 border-t-[0.5px] border-border-1 pt-2 text-micro text-muted-foreground-2">
        {live > 0 && (
          <span className="inline-flex items-center gap-1 tabular-nums">
            <DotGridLoader size={8} label="Working" className="text-foreground/55" />
            {live} crew at work
          </span>
        )}
        {proposals > 0 && <span className="tabular-nums">{proposals} plan {proposals === 1 ? "change" : "changes"} waiting</span>}
        <span className="ml-auto inline-flex items-center gap-1">
          {flow.state === "active" ? "open" : flow.state}
          <DurationRoll ms={flowElapsedMs(flow, now)} className="text-micro" />
        </span>
      </div>
      {flow.request.threadId && onOpenThread && flow.request.integration && (
        <button
          type="button"
          onClick={() => onOpenThread(flow.request.threadId!)}
          className="inline-flex w-fit items-center gap-1 text-micro text-muted-foreground-2 hover:text-foreground"
        >
          Open {flow.request.threadTitle ?? "conversation"} <ArrowUpRight className="size-3" />
        </button>
      )}
    </div>
  );
}

function order(s: FlowStep): number {
  return { done: 0, cancelled: 1, in_review: 2, in_progress: 3, needs_you: 4, todo: 5 }[s.status] ?? 6;
}

function barTone(s: FlowStep): string {
  switch (s.status) {
    case "done":
      return "bg-complete/70";
    case "cancelled":
      return "bg-muted-foreground-3/40";
    case "in_review":
      return "bg-success/70";
    case "in_progress":
      return "bg-warning-fg/70";
    case "needs_you":
      return "bg-destructive/70";
    default:
      return "bg-transparent";
  }
}

/* -------------------------------------------------------------------------- */
/* Step hover                                                                 */
/* -------------------------------------------------------------------------- */

const THREAD_STATE: Record<string, string> = {
  running: "running",
  idle: "idle",
  awaiting_question: "asked you",
  awaiting_approval: "needs approval",
  awaiting_plan: "plan to review",
  error: "crashed",
  archived: "released",
};

/** One step in detail: note, crew thread, issue, PRs with live status, what it waits on. */
export function StepHoverBody({
  flow,
  step,
  prIndex,
}: {
  flow: Flow;
  step: FlowStep;
  prIndex: Map<string, PullRequestInfo>;
}): React.JSX.Element {
  const live = isStepLive(step);
  const now = useNow(1000, live);
  const ms = stepElapsedMs(step, now);
  const byKey = new Map(flow.steps.map((s) => [s.key, s]));
  const before = step.after.map((k) => byKey.get(k)?.title ?? k);
  const next = stepSuccessors(flow, step.key).map((s) => s.title);
  const prs: FlowPRRef[] = (step.prs ?? []).map((p) => ({
    url: p.url,
    number: p.number,
    repo: p.repo,
    fullRepo: /github\.com\/([^/\s]+\/[^/\s]+)\/pull/i.exec(p.url)?.[1],
    steps: [step.key],
  }));
  return (
    <div className="flex flex-col gap-2.5 px-3.5 py-3">
      <div className="flex items-start gap-2">
        <span className="mt-px">
          <IssueStatusIcon status={step.status} size={14} />
        </span>
        <span className="min-w-0 flex-1 text-label font-medium text-foreground">{step.title}</span>
        <span className={cn("mt-px shrink-0 text-micro", step.status === "needs_you" ? "text-destructive" : "text-muted-foreground-2")}>
          {step.waiting ? "Waiting" : FLOW_STATUS_LABEL[step.status]}
        </span>
      </div>
      {step.note && <p className="pl-[22px] text-caption text-foreground/85">{step.note}</p>}
      <div className="flex flex-col gap-1 pl-[22px]">
        {step.thread && (
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-foreground/85">
            <MessageSquare className="size-3 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />
            <span className={cn(MONO, "text-muted-foreground-2")}>{step.thread.code}</span>
            <span className="min-w-0 flex-1 truncate">{step.thread.title}</span>
            <span className={cn("inline-flex shrink-0 items-center gap-1 text-micro", step.thread.status === "error" || step.thread.status?.startsWith("awaiting") ? "text-destructive" : "text-muted-foreground-2")}>
              {live && <DotGridLoader size={8} label="Running" className="text-foreground/55" />}
              {THREAD_STATE[step.thread.status] ?? step.thread.status}
              {live && ms > 0 && <DurationRoll ms={ms} className="text-micro" />}
            </span>
          </span>
        )}
        {step.issue && (
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-foreground/85">
            <IssueStatusIcon status={step.issue.needsYou ? "needs_you" : step.issue.status} size={12} />
            <span className={cn(MONO, "text-muted-foreground-2")}>{step.issue.code}</span>
            <span className="min-w-0 flex-1 truncate">{step.issue.title}</span>
            {(step.issue.subIssueCount ?? 0) > 0 && (
              <span className={cn(MONO, "shrink-0 text-muted-foreground-3")}>
                {step.issue.subIssueDoneCount ?? 0}/{step.issue.subIssueCount}
              </span>
            )}
          </span>
        )}
        {prs.map((r) => (
          <PRLine key={r.url} refPR={r} pr={livePR(r, prIndex)} />
        ))}
        {!step.thread && !step.issue && prs.length === 0 && (
          <span className="text-caption text-muted-foreground-3">No crew on it yet{isStepFinished(step) ? "" : " — the captain assigns it"}.</span>
        )}
      </div>
      {(before.length > 0 || next.length > 0) && (
        <div className="flex flex-col gap-0.5 border-t-[0.5px] border-border-1 pt-2 pl-[22px] text-micro text-muted-foreground-2">
          {before.length > 0 && (
            <span className="truncate">
              <span className="text-muted-foreground-3">After </span>
              {before.join(" · ")}
            </span>
          )}
          {next.length > 0 && (
            <span className="truncate">
              <span className="text-muted-foreground-3">Then </span>
              {next.join(" · ")}
            </span>
          )}
        </div>
      )}
    </div>
  );
}
