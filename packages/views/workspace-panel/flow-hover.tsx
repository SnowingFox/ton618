import * as React from "react";
import { GitPullRequest } from "lucide-react";
import { useBotPRs, type Flow, type FlowStep, type PullRequestInfo, type ThreadStatus } from "@ton618/core";
import { DotGridLoader, DurationRoll, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { IssueStatusGlyph, ThreadEntityChip } from "../entities";
import { prChecksMeta, prStateMeta } from "../git/pr-badge";
import { useNow } from "../machines/use-live-ui";
import {
  FLOW_STATUS_LABEL,
  flowPRs,
  isStepFinished,
  isStepLive,
  stepElapsedMs,
  stepSuccessors,
  type FlowPRRef,
} from "./flow-model";

const MONO = "font-mono tabular-nums";

/** Live PR data for a captain's PRs, keyed by URL and `owner/repo#n` (lower case). */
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

/** `#73 Open · Passing`: one PR in a hover footer, with its live state and checks. */
function PRRef({ refPR, pr }: { refPR: FlowPRRef; pr?: PullRequestInfo }) {
  const state = pr ? prStateMeta(pr.state) : null;
  const checks = prChecksMeta(pr?.checksState);
  const Icon = state?.Icon ?? GitPullRequest;
  return (
    <a
      href={refPR.url}
      target="_blank"
      rel="noreferrer"
      title={pr?.title}
      className="inline-flex min-w-0 items-center gap-1 text-micro outline-none hover:underline"
    >
      <Icon aria-hidden="true" className={cn("size-3 shrink-0", state?.iconClass ?? "text-muted-foreground-2")} />
      <span className={cn(MONO, "text-[var(--text-link)]")}>#{refPR.number ?? "?"}</span>
      {state && <span className={state.iconClass}>{state.label}</span>}
      {checks && (
        <span className="inline-flex items-center gap-1 text-muted-foreground-2">
          <span className={cn("size-1.5 rounded-full", checks.dotClass)} />
          {checks.shortLabel}
        </span>
      )}
    </a>
  );
}

const STATUS_TEXT: Record<string, string> = {
  needs_you: "text-destructive",
  in_progress: "text-warning-fg",
  in_review: "text-success",
  done: "text-complete",
  cancelled: "text-muted-foreground-3",
  todo: "text-muted-foreground-1",
};

/* -------------------------------------------------------------------------- */
/* Step hover (the issue hover card's layout)                                 */
/* -------------------------------------------------------------------------- */

/**
 * One step, laid out like the issue hover: glyph · code · status on top, the title and the
 * crew's latest note, what it waits on; a flat footer with the crew thread, issue and PRs.
 */
export function StepHoverBody({
  flow,
  step,
  prIndex,
  onNavigateThread,
}: {
  flow: Flow;
  step: FlowStep;
  prIndex: Map<string, PullRequestInfo>;
  onNavigateThread?: (threadId: string) => void;
}): React.JSX.Element {
  const live = isStepLive(step);
  const now = useNow(1000, live);
  const ms = stepElapsedMs(step, now);
  const byKey = new Map(flow.steps.map((s) => [s.key, s]));
  const before = step.after.map((k) => byKey.get(k)).filter((s): s is FlowStep => !!s);
  const openBefore = before.filter((s) => !isStepFinished(s));
  const next = stepSuccessors(flow, step.key);
  const prs: FlowPRRef[] = (step.prs ?? []).map((p) => ({
    url: p.url,
    number: p.number,
    repo: p.repo,
    fullRepo: /github\.com\/([^/\s]+\/[^/\s]+)\/pull/i.exec(p.url)?.[1],
    steps: [step.key],
  }));
  const label = step.status === "todo" && step.waiting ? "Waiting" : FLOW_STATUS_LABEL[step.status];
  const hasFooter = Boolean(step.thread || step.issue || prs.length > 0);
  return (
    <>
      <div className="flex flex-col gap-2.5 px-4 py-3.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-caption">
            <IssueStatusGlyph status={step.status} size={14} />
            <span className={cn(MONO, "shrink-0 font-medium text-muted-foreground-1")}>{flow.code}</span>
            <span className={cn("truncate font-medium", STATUS_TEXT[step.status])}>{label}</span>
          </div>
          {(live || ms > 0) && (
            <span className="inline-flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
              {live && <DotGridLoader size={9} label="Running" className="text-foreground/55" />}
              <DurationRoll ms={ms} className="text-caption" />
            </span>
          )}
        </div>
        <div className="flex flex-col gap-1">
          <p className="text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground">{step.title}</p>
          {step.note && <p className="line-clamp-2 text-caption leading-relaxed text-muted-foreground-1">{step.note}</p>}
        </div>
        {(before.length > 0 || next.length > 0) && (
          <div className="flex flex-col gap-0.5 text-micro text-muted-foreground-2">
            {before.length > 0 && (
              <span className="truncate">
                <span className="text-muted-foreground-3">{openBefore.length > 0 ? "Waits for " : "After "}</span>
                {(openBefore.length > 0 ? openBefore : before).map((s) => s.title).join(" · ")}
              </span>
            )}
            {next.length > 0 && (
              <span className="truncate">
                <span className="text-muted-foreground-3">Then </span>
                {next.map((s) => s.title).join(" · ")}
              </span>
            )}
          </div>
        )}
      </div>
      {hasFooter && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-t-[0.5px] border-border-1/70 px-4 py-2.5 text-caption text-muted-foreground-1">
          {step.thread && (
            <ThreadEntityChip
              variant="reference"
              className="max-w-[180px]"
              onNavigateThread={onNavigateThread ? (id) => onNavigateThread(id) : undefined}
              thread={{ id: step.thread.id, code: step.thread.code, title: step.thread.title, status: step.thread.status as ThreadStatus }}
            />
          )}
          {step.issue && (
            <span className="inline-flex min-w-0 items-center gap-1">
              <IssueStatusGlyph status={step.issue.needsYou ? "needs_you" : step.issue.status} size={12} />
              <span className={cn(MONO, "text-micro text-muted-foreground-1")}>{step.issue.code}</span>
            </span>
          )}
          {prs.map((r) => (
            <PRRef key={r.url} refPR={r} pr={livePR(r, prIndex)} />
          ))}
        </div>
      )}
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Run hover (the whole request)                                              */
/* -------------------------------------------------------------------------- */

/** The whole request, laid out like the issue hover: status, the ask, progress, PRs. */
export function FlowHoverBody({ flow, prIndex }: { flow: Flow; prIndex: Map<string, PullRequestInfo> }): React.JSX.Element {
  const p = flow.progress;
  const done = p.done + (p.cancelled ?? 0);
  const pct = p.total > 0 ? Math.round((done / p.total) * 100) : 0;
  const prs = flowPRs(flow);
  const live = flow.steps.filter(isStepLive).length;
  const proposals = flow.proposals?.length ?? 0;
  const status = flow.state !== "active" ? (flow.state === "cancelled" ? "cancelled" : "done") : p.needsYou > 0 ? "needs_you" : p.inProgress > 0 ? "in_progress" : (p.inReview ?? 0) > 0 ? "in_review" : "todo";
  const parts = [
    p.needsYou > 0 ? `${p.needsYou} need${p.needsYou === 1 ? "s" : ""} you` : "",
    p.inProgress > 0 ? `${p.inProgress} in progress` : "",
    (p.inReview ?? 0) > 0 ? `${p.inReview} in review` : "",
  ].filter(Boolean);
  return (
    <>
      <div className="flex flex-col gap-2.5 px-4 py-3.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-caption">
            <IssueStatusGlyph status={status} size={14} />
            <span className={cn(MONO, "shrink-0 font-medium text-muted-foreground-1")}>{flow.code}</span>
            <span className={cn("truncate font-medium", STATUS_TEXT[status])}>{parts[0] ?? FLOW_STATUS_LABEL[status as FlowStep["status"]]}</span>
          </div>
          {live > 0 && (
            <span className="inline-flex shrink-0 items-center gap-1 text-caption text-muted-foreground-2 tabular-nums">
              <DotGridLoader size={9} label="Working" className="text-foreground/55" />
              {live} at work
            </span>
          )}
        </div>
        <div className="flex flex-col gap-1">
          <p className="text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground">{flow.title}</p>
          {flow.request.text && (
            <p className="line-clamp-2 text-caption leading-relaxed text-muted-foreground-1">
              “{flow.request.text}”
              <span className="text-muted-foreground-3">
                {" "}— {flow.request.integration && flow.request.threadTitle ? flow.request.threadTitle : "You"}
                {flow.request.at ? `, ${formatRelativeTime(flow.request.at)}` : ""}
              </span>
            </p>
          )}
        </div>
        <div className="flex items-center gap-2 pt-0.5">
          <span className="shrink-0 text-micro text-muted-foreground-2">Steps</span>
          <div className="h-1 flex-1 overflow-hidden rounded-full bg-secondary">
            <div className={cn("h-full rounded-full transition-[width] duration-150", pct === 100 ? "bg-success" : "bg-foreground/45")} style={{ width: `${pct}%` }} />
          </div>
          <span className="shrink-0 text-micro text-muted-foreground-2 tabular-nums">
            {done}/{p.total}
          </span>
        </div>
        {parts.length > 1 && <p className="text-micro text-muted-foreground-2">{parts.slice(1).join(" · ")}</p>}
      </div>
      {(prs.length > 0 || proposals > 0) && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-t-[0.5px] border-border-1/70 px-4 py-2.5 text-caption text-muted-foreground-1">
          {prs.slice(0, 4).map((r) => (
            <PRRef key={r.url} refPR={r} pr={livePR(r, prIndex)} />
          ))}
          {prs.length > 4 && <span className="text-micro text-muted-foreground-3 tabular-nums">+{prs.length - 4}</span>}
          {proposals > 0 && (
            <span className="text-micro text-muted-foreground-2 tabular-nums">
              {proposals} plan {proposals === 1 ? "change" : "changes"} waiting
            </span>
          )}
        </div>
      )}
    </>
  );
}
