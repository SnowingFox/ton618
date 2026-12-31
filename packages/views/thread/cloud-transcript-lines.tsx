import * as React from "react";
import type { TurnRecord } from "@ton618/core";
import { DotGridLoader, TextShimmer } from "@ton618/ui";

/**
 * Where a turn's sandbox is while it starts (TON-204). A turn that Cloud stopped or never started has
 * its own line (cloud-turn-notice.tsx). Once a turn is over nothing stands here about its sandbox.
 */

const STAGE_COPY: Record<string, string> = {
  requesting: "Requesting sandbox",
  starting: "Starting sandbox",
  resuming: "Resuming sandbox",
  connecting: "Connecting to sandbox",
  unavailable: "Sandbox unavailable, starting a fresh one",
};

/** While the turn waits for its sandbox (sandbox_status until ready). */
export function SandboxStatusLine({
  status,
}: {
  status: NonNullable<TurnRecord["sandboxStatus"]>;
}): React.JSX.Element | null {
  if (status.stage === "failed" || status.stage === "ready") return null;
  const copy = STAGE_COPY[status.stage] ?? "Starting sandbox";
  const detail =
    status.message?.trim() ||
    (status.stage === "starting" && status.startedFrom === "snapshot"
      ? "from project snapshot"
      : status.stage === "starting" && status.startedFrom === "template"
        ? "setting up from scratch"
        : undefined);
  return (
    <div
      data-slot="sandbox-status-line"
      data-stage={status.stage}
      aria-live="polite"
      className="glass-rise-in flex min-h-6 min-w-0 items-center gap-2 text-[13px] leading-[18px] text-muted-foreground-1"
    >
      <DotGridLoader size={11} label={copy} className="shrink-0 text-muted-foreground-1" />
      <TextShimmer tone="secondary" className="shrink-0 font-medium">
        {copy}
      </TextShimmer>
      {detail && <span className="min-w-0 truncate text-muted-foreground-2">{detail}</span>}
    </div>
  );
}
