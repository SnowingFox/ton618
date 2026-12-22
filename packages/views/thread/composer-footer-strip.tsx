import * as React from "react";
import type {
  ExecutionTarget,
  Project,
  PullRequestInfo,
  Thread,
  ThreadFolder,
  TurnRecord,
} from "@ton618/core";
import { ContextUsageButton } from "../composer/context-usage-popover";
import { TargetFooterPopover } from "./target-footer-popover";
import type { ThreadUsageTotals } from "./thread-metrics";
import { ThreadUsagePopover, type SubagentUsageItem } from "./thread-usage-popover";

export interface ComposerFooterStripProps {
  threadId?: string;
  target?: ExecutionTarget;
  thread?: Thread;
  /** Where the thread works, as every other view of it has it (TON-367). */
  folder?: ThreadFolder;
  /** Known from the route before `thread` resolves so captain footer usage never shifts on load. */
  isCaptain?: boolean;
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
  onCompact?: () => void;
}

/**
 * Below-composer runtime/branch strip with live connection hints. Captains and workstreams anchor
 * their context-window ring beside their quiet token/cost usage summary here on the right
 * (TON-240, TON-318), keeping regular non-captain threads unchanged.
 */
export function ComposerFooterStrip({
  threadId,
  target,
  thread,
  folder,
  isCaptain,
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
  onCompact,
}: ComposerFooterStripProps): React.JSX.Element {
  const showCaptainUsage = Boolean(isCaptain ?? thread?.isCaptain);
  const resolvedThreadId = thread?.id ?? threadId;
  return (
    <div
      data-slot="composer-footer-strip"
      className="flex min-h-6 items-center justify-between gap-2 px-1 text-micro text-muted-foreground-2 sm:px-0.5"
    >
      <TargetFooterPopover
        target={target}
        thread={thread}
        folder={folder}
        project={project}
        branch={branch}
        branchPr={branchPr}
        loading={loading}
        isStreaming={isStreaming}
        sandboxStatus={sandboxStatus}
      />

      {(reconnecting || rateLimitMessage || showCaptainUsage) && (
        <div className="flex min-w-0 items-center gap-2">
          {reconnecting && <span className="truncate">Reconnecting…</span>}
          {rateLimitMessage && (
            <span className="truncate text-muted-foreground-1">{rateLimitMessage}</span>
          )}
          {showCaptainUsage && (
            <div
              data-slot="composer-footer-usage"
              className="flex shrink-0 items-center gap-0.5"
            >
              <ContextUsageButton
                threadId={resolvedThreadId}
                onCompact={onCompact}
                className="size-6 hover:bg-secondary/70 data-[popup-open]:bg-secondary/70"
              />
              <ThreadUsagePopover
                thread={thread}
                usage={usage}
                ownUsage={ownUsage}
                usageLoading={usageLoading}
                subagents={subagents}
                placement="footer"
              />
            </div>
          )}
        </div>
      )}
    </div>
  );
}
