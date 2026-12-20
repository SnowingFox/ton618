import * as React from "react";
import {
  isWorkstream,
  type ExecutionTarget,
  type Project,
  type PullRequestInfo,
  type Thread,
  type TurnRecord,
} from "@ton618/core";
import { TargetFooterPopover } from "./target-footer-popover";
import type { ThreadUsageTotals } from "./thread-metrics";
import { ThreadUsagePopover, type SubagentUsageItem } from "./thread-usage-popover";

export interface ComposerFooterStripProps {
  target?: ExecutionTarget;
  thread?: Thread;
  project?: Project;
  branch?: string;
  branchPr?: PullRequestInfo;
  loading: boolean;
  isStreaming: boolean;
  sandboxStatus?: TurnRecord["sandboxStatus"];
  reconnecting: boolean;
  rateLimitMessage?: string;
  usage: ThreadUsageTotals;
  ownUsage: ThreadUsageTotals;
  usageLoading: boolean;
  subagents: readonly SubagentUsageItem[];
}

/**
 * Below-composer runtime/branch strip with live connection hints. Workstreams also anchor their
 * quiet token/cost usage summary here on the right (TON-240), keeping personal threads unchanged.
 */
export function ComposerFooterStrip({
  target,
  thread,
  project,
  branch,
  branchPr,
  loading,
  isStreaming,
  sandboxStatus,
  reconnecting,
  rateLimitMessage,
  usage,
  ownUsage,
  usageLoading,
  subagents,
}: ComposerFooterStripProps): React.JSX.Element {
  const workstream = isWorkstream(thread);
  return (
    <div
      data-slot="composer-footer-strip"
      className="flex min-h-6 items-center justify-between gap-2 px-1 text-micro text-muted-foreground-2 sm:px-0.5"
    >
      <TargetFooterPopover
        target={target}
        thread={thread}
        project={project}
        branch={branch}
        branchPr={branchPr}
        loading={loading}
        isStreaming={isStreaming}
        sandboxStatus={sandboxStatus}
      />

      {(reconnecting || rateLimitMessage || workstream) && (
        <div className="flex min-w-0 items-center gap-2">
          {reconnecting && <span className="truncate">Reconnecting…</span>}
          {rateLimitMessage && (
            <span className="truncate text-muted-foreground-1">{rateLimitMessage}</span>
          )}
          {workstream && (
            <ThreadUsagePopover
              thread={thread}
              usage={usage}
              ownUsage={ownUsage}
              usageLoading={usageLoading}
              subagents={subagents}
              placement="footer"
            />
          )}
        </div>
      )}
    </div>
  );
}
