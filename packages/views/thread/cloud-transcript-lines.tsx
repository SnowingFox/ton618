import * as React from "react";
import { keptInPulls, type CloudSandbox, type TurnRecord } from "@ton618/core";
import { DotGridLoader, Notice, TextShimmer, cn } from "@ton618/ui";
import { formatRetention } from "../cloud/cloud-model";
import { sentence } from "./cloud-problem";
import { SandboxNotPushedLine, SandboxWaitsLine, SandboxWorkLostLine, isPastDate, keptUntil, unsavedWork } from "./sandbox-not-pushed-line";

/**
 * Where a turn's sandbox is (TON-204): starting, paused after the turn, or ended. A turn that Cloud
 * stopped or never started has its own line (cloud-turn-notice.tsx).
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

/** The quiet line under the last turn once the thread's sandbox is idle. */
export function SandboxIdleLine({
  sandbox,
  retentionSeconds,
  startFailed = false,
  className,
}: {
  sandbox: CloudSandbox | null;
  /** The ended-by-retention wording uses the configured retention ("7 days"). */
  retentionSeconds?: number;
  /** The last turn never started: its line speaks about the sandbox. Only a warning about work still shows. */
  startFailed?: boolean;
  className?: string;
}): React.JSX.Element | null {
  if (!sandbox) return null;
  const unsaved = unsavedWork(sandbox);
  if (unsaved === "warn") return <SandboxNotPushedLine sandbox={sandbox} className={className} />;
  if (unsaved === "waits") return <SandboxWaitsLine sandbox={sandbox} className={className} />;
  if (sandbox.workLost) return <SandboxWorkLostLine savedAt={sandbox.savedAt} className={className} />;
  const text = startFailed ? null : idleText(sandbox, unsaved, retentionSeconds);
  // It is there after every pause, so it stays quieter than a line that asks for something.
  return text ? (
    <Notice data-slot="sandbox-idle-line" tone="neutral" className={cn("glass-rise-in py-[3px] text-muted-foreground-1", className)}>
      {text}
    </Notice>
  ) : null;
}

function idleText(sandbox: CloudSandbox, unsaved: ReturnType<typeof unsavedWork>, retentionSeconds?: number): string | null {
  // The date is a promise, no plan: nobody has to do anything about it.
  const until = isPastDate(sandbox.keepUntil) ? "" : keptUntil(sandbox.keepUntil);
  if (sandbox.unavailable && sandbox.display !== "ended" && sandbox.display !== "failed") {
    return sandbox.used
      ? `The sandbox's service doesn't answer. The work in it is kept${until && ` at least until ${until}`}.`
      : "The sandbox isn't available. Your next message starts a fresh one.";
  }
  if (sandbox.display === "paused") {
    if (unsaved === "quiet") return `${sentence(sandbox.error || "Some files aren't saved")} It stays in this sandbox at least until ${until}.`;
    return `The sandbox is paused and goes on with your next message.${
      unsaved === "unproven"
        ? " It stays until you end it, because maybe not everything in it is saved."
        : until && ` It is kept at least until ${until}.`
    }`;
  }
  if (sandbox.state === "running" && sandbox.pauseError && sandbox.used) {
    return `The sandbox can't be paused now. It runs on${until && ` and is kept at least until ${until}`}.`;
  }
  if (sandbox.state === "killed") {
    const after = sandbox.endReason === "retention" ? ` after ${formatRetention(retentionSeconds) || "its retention"} paused` : "";
    const kept = keptInPulls(sandbox.savedPulls);
    const copied = sandbox.copyUntil && !isPastDate(sandbox.copyUntil) ? ` A copy of its files is kept until ${keptUntil(sandbox.copyUntil)}.` : "";
    return `The sandbox ended${after}.${kept && ` Its commits are ${kept}.`}${copied} Your next message starts a fresh one from the snapshot.`;
  }
  return null;
}
