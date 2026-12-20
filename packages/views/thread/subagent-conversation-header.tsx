import * as React from "react";
import { Cloud, Play, Square } from "lucide-react";
import type { BackgroundTask, PullRequestInfo } from "@ton618/core";
import {
  DurationRoll,
  ModelName,
  Pressable,
  SubagentStatsInline,
  SubagentStatusIndicator,
  TextRoll,
  cn,
  formatDuration,
  getSubagentStatusText,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { PullRequestBadge } from "../git/pr-badge";
import { SECONDARY_BUTTON_CLASS } from "./subagent-pane-overview";
import { describePaneTab } from "./subagent-view-model";
import {
  SUBAGENT_PANE_STATUS_LABELS,
  type computeSubagentStats,
  type describeSubagentPaneStatus,
} from "./transcript-model";

/** Widest live status label: sizes the header's status slot so nothing after it shifts. */
const PANE_STATUS_SIZER = SUBAGENT_PANE_STATUS_LABELS.reduce((widest, label) =>
  label.length > widest.length ? label : widest,
);

export interface SubagentConversationHeaderProps {
  name: string;
  task: BackgroundTask;
  status: SubagentTaskStatus;
  isCloud: boolean;
  readOnly: boolean;
  canStop: boolean;
  stopPending: boolean;
  onStop: () => void;
  canResume: boolean;
  resumePending: boolean;
  onResume: () => void;
  liveStatus?: ReturnType<typeof describeSubagentPaneStatus>;
  interrupted: boolean;
  elapsedMs?: number;
  stats: ReturnType<typeof computeSubagentStats>;
  harnessLabel?: string;
  resolvedModel?: string;
  subagentPRs: readonly PullRequestInfo[];
  stale: boolean;
}

export function SubagentConversationHeader({
  name,
  task,
  status,
  isCloud,
  readOnly,
  canStop,
  stopPending,
  onStop,
  canResume,
  resumePending,
  onResume,
  liveStatus,
  interrupted,
  elapsedMs,
  stats,
  harnessLabel,
  resolvedModel,
  subagentPRs,
  stale,
}: SubagentConversationHeaderProps): React.JSX.Element {
  return (
    <div
      data-slot="subagent-pane-header"
      className="relative z-10 flex shrink-0 flex-col gap-0.5 bg-panel px-4 pt-1.5 pb-2 text-[12px] text-muted-foreground-2"
    >
      <div className="flex min-w-0 items-center gap-1.5">
        <SubagentStatusIndicator status={status} />
        <span
          className="min-w-0 truncate font-medium text-foreground"
          title={describePaneTab(name, task)}
        >
          {name}
        </span>
        {isCloud && (
          <span
            data-slot="subagent-cloud-icon"
            title="Running on cloud"
            aria-label="Running on cloud"
            className="inline-flex shrink-0 items-center text-muted-foreground-3"
          >
            <Cloud aria-hidden="true" className="size-3" />
          </span>
        )}
        {task.subagentType || task.role ? (
          <span className="shrink-0 text-muted-foreground-3">
            · {task.subagentType ?? task.role}
          </span>
        ) : null}
        <span className="flex-1" />
        {canStop && !readOnly && (
          <Pressable
            type="button"
            onClick={onStop}
            disabled={stopPending}
            data-slot="subagent-stop"
            className={SECONDARY_BUTTON_CLASS}
          >
            <Square className="size-2.5 fill-current" />
            <span>{stopPending ? "Stopping…" : "Stop"}</span>
          </Pressable>
        )}
        {canResume && !readOnly && (
          <Pressable
            type="button"
            onClick={onResume}
            disabled={resumePending}
            data-slot="subagent-resume"
            className={SECONDARY_BUTTON_CLASS}
          >
            <Play className="size-2.5 fill-current" />
            <span>{resumePending ? "Resuming…" : "Resume"}</span>
          </Pressable>
        )}
      </div>
      <div className="flex h-[18px] min-w-0 items-center gap-1.5 pl-[18px] text-[11.5px] text-muted-foreground-3 tabular-nums">
        {liveStatus ? (
          // What kind of step it is on; the step itself is one row in the list below.
          // A fixed-width slot (widest verb) so a change never shifts what follows.
          <span
            data-slot="subagent-pane-status"
            title={
              liveStatus.quietMs !== undefined
                ? `No new activity for ${formatDuration(liveStatus.quietMs)}`
                : undefined
            }
            className="inline-grid shrink-0 font-medium text-muted-foreground-2"
          >
            <span
              aria-hidden="true"
              className="invisible col-start-1 row-start-1 whitespace-pre"
            >
              {PANE_STATUS_SIZER}
            </span>
            <TextRoll
              text={liveStatus.label}
              shimmer
              shimmerTone="tertiary"
              minHoldMs={1200}
              fadeRight={false}
              className="col-start-1 row-start-1 h-[18px] text-[11.5px] leading-[18px]"
            />
          </span>
        ) : (
          <span
            className={cn(
              "shrink-0",
              status === "error" && "text-destructive",
              interrupted && "text-foreground/80",
            )}
          >
            {interrupted ? "Interrupted" : getSubagentStatusText(status)}
          </span>
        )}
        {elapsedMs !== undefined && (
          <>
            <span aria-hidden="true">·</span>
            <DurationRoll ms={elapsedMs} />
          </>
        )}
        {/* shrink-0: a nowrap stats row allowed to shrink spills over the next item */}
        <SubagentStatsInline stats={stats} leadingSeparator className="shrink-0" />
        {harnessLabel && <span className="shrink-0">· {harnessLabel}</span>}
        {resolvedModel && (
          <>
            <span aria-hidden="true" className="shrink-0">
              ·
            </span>
            <ModelName
              name={resolvedModel}
              size={11}
              nameClassName="font-mono text-[11px]"
            />
          </>
        )}
        {subagentPRs.length > 0 && (
          <>
            <span aria-hidden="true">·</span>
            {subagentPRs.slice(0, 2).map((pr) => (
              <PullRequestBadge key={pr.url} pr={pr} />
            ))}
          </>
        )}
        {stale && (
          <span className="shrink-0 text-muted-foreground-3">
            · not in the live stream
          </span>
        )}
      </div>
    </div>
  );
}
